/*
@file export.go
@project CpaModelAuto
@module Router training dataset export
@description Converts daily routing events into deduplicated OpenAI Messages-format train/eval files plus explicit rejection records.
@logic Filter unusable pseudo-labels, canonicalize and hash complete requests, deduplicate globally, and use the hash for a stable 90/10 split that prevents cross-set duplicates.
@dependencies crypto/sha256, encoding/json, filesystem JSONL inputs
@index_tags training-export, dedupe, train-eval, messages-format, rejected
@author holic512
*/
package training

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const trainingSystemPrompt = "Classify the complete request as simple, standard, or complex. Return JSON only: {\"tier\":\"simple|standard|complex\"}."

type ExportOptions struct {
	InputDirectory  string
	OutputDirectory string
	MinConfidence   float64
	ClassifierOnly  bool
}

type ExportStats struct {
	Scanned   int `json:"scanned"`
	Train     int `json:"train"`
	Eval      int `json:"eval"`
	Rejected  int `json:"rejected"`
	Duplicate int `json:"duplicate"`
}

type trainingSample struct {
	Messages []trainingMessage `json:"messages"`
	Metadata sampleMetadata    `json:"metadata"`
}

type trainingMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type sampleMetadata struct {
	RequestID      string  `json:"request_id"`
	DecisionSource string  `json:"decision_source"`
	Confidence     float64 `json:"confidence"`
	SelectedModel  string  `json:"selected_model"`
	Success        bool    `json:"success"`
}

type rejectedRecord struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Reason    string `json:"reason"`
	RequestID string `json:"request_id,omitempty"`
	Raw       string `json:"raw,omitempty"`
}

func Export(options ExportOptions) (ExportStats, error) {
	if strings.TrimSpace(options.InputDirectory) == "" {
		return ExportStats{}, fmt.Errorf("input directory is required")
	}
	if strings.TrimSpace(options.OutputDirectory) == "" {
		return ExportStats{}, fmt.Errorf("output directory is required")
	}
	if options.MinConfidence < 0 || options.MinConfidence > 1 {
		return ExportStats{}, fmt.Errorf("min confidence must be between 0 and 1")
	}
	paths, err := eventFiles(options.InputDirectory)
	if err != nil {
		return ExportStats{}, err
	}
	if err = os.MkdirAll(options.OutputDirectory, 0o700); err != nil {
		return ExportStats{}, fmt.Errorf("create export directory: %w", err)
	}
	trainFile, evalFile, rejectedFile, err := openExportFiles(options.OutputDirectory)
	if err != nil {
		return ExportStats{}, err
	}
	defer func() {
		_ = trainFile.Close()
		_ = evalFile.Close()
		_ = rejectedFile.Close()
	}()

	stats := ExportStats{}
	seen := make(map[string]struct{})
	for _, path := range paths {
		if err = exportFile(path, options, seen, trainFile, evalFile, rejectedFile, &stats); err != nil {
			return stats, err
		}
	}
	return stats, nil
}

func eventFiles(root string) ([]string, error) {
	paths := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		name := entry.Name()
		if strings.HasPrefix(name, "events-") && strings.HasSuffix(name, ".jsonl") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan event files: %w", err)
	}
	sort.Strings(paths)
	return paths, nil
}

func openExportFiles(directory string) (*os.File, *os.File, *os.File, error) {
	open := func(name string) (*os.File, error) {
		return os.OpenFile(filepath.Join(directory, name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	}
	trainFile, err := open("router-train.jsonl")
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open train export: %w", err)
	}
	evalFile, err := open("router-eval.jsonl")
	if err != nil {
		_ = trainFile.Close()
		return nil, nil, nil, fmt.Errorf("open eval export: %w", err)
	}
	rejectedFile, err := open("rejected.jsonl")
	if err != nil {
		_ = trainFile.Close()
		_ = evalFile.Close()
		return nil, nil, nil, fmt.Errorf("open rejected export: %w", err)
	}
	return trainFile, evalFile, rejectedFile, nil
}

func exportFile(path string, options ExportOptions, seen map[string]struct{}, trainFile, evalFile, rejectedFile *os.File, stats *ExportStats) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open event file %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	buffer := make([]byte, 64*1024)
	scanner.Buffer(buffer, 64*1024*1024)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		stats.Scanned++
		rawLine := bytes.Clone(scanner.Bytes())
		var event Event
		if errDecode := json.Unmarshal(rawLine, &event); errDecode != nil {
			stats.Rejected++
			if errWrite := writeJSONLine(rejectedFile, rejectedRecord{File: path, Line: lineNumber, Reason: "invalid_json", Raw: string(rawLine)}); errWrite != nil {
				return errWrite
			}
			continue
		}
		reason := rejectReason(event, options)
		if reason != "" {
			stats.Rejected++
			if errWrite := writeJSONLine(rejectedFile, rejectedRecord{File: path, Line: lineNumber, Reason: reason, RequestID: event.RequestID}); errWrite != nil {
				return errWrite
			}
			continue
		}
		canonical, errCanonical := canonicalRequest(event.RawRequest)
		if errCanonical != nil {
			stats.Rejected++
			if errWrite := writeJSONLine(rejectedFile, rejectedRecord{File: path, Line: lineNumber, Reason: "invalid_raw_request", RequestID: event.RequestID}); errWrite != nil {
				return errWrite
			}
			continue
		}
		hash := sha256.Sum256(canonical)
		hashKey := hex.EncodeToString(hash[:])
		if _, exists := seen[hashKey]; exists {
			stats.Duplicate++
			continue
		}
		seen[hashKey] = struct{}{}
		sample := trainingSample{
			Messages: []trainingMessage{
				{Role: "system", Content: trainingSystemPrompt},
				{Role: "user", Content: string(canonical)},
				{Role: "assistant", Content: fmt.Sprintf(`{"tier":%q}`, event.TrainingLabel.Tier)},
			},
			Metadata: sampleMetadata{
				RequestID:      event.RequestID,
				DecisionSource: event.Decision.Source,
				Confidence:     event.Decision.Confidence,
				SelectedModel:  event.Decision.SelectedModel,
				Success:        event.Execution.Success,
			},
		}
		if hash[0]%10 == 0 {
			if errWrite := writeJSONLine(evalFile, sample); errWrite != nil {
				return errWrite
			}
			stats.Eval++
		} else {
			if errWrite := writeJSONLine(trainFile, sample); errWrite != nil {
				return errWrite
			}
			stats.Train++
		}
	}
	if errScan := scanner.Err(); errScan != nil {
		return fmt.Errorf("scan event file %s: %w", path, errScan)
	}
	return nil
}

func rejectReason(event Event, options ExportOptions) string {
	if !event.Execution.Success {
		return "execution_failed"
	}
	if event.RecordTruncated || event.Execution.BodyTruncated {
		return "record_truncated"
	}
	if strings.TrimSpace(event.TrainingLabel.Tier) == "" {
		return "missing_label"
	}
	switch event.TrainingLabel.Tier {
	case "simple", "standard", "complex":
	default:
		return "invalid_label"
	}
	if options.ClassifierOnly && event.Decision.Source != "classifier" {
		return "not_classifier_label"
	}
	if event.Decision.Confidence < options.MinConfidence {
		return "confidence_below_threshold"
	}
	return ""
}

func canonicalRequest(raw json.RawMessage) ([]byte, error) {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil, fmt.Errorf("raw request is not valid JSON")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, err
	}
	return compact.Bytes(), nil
}

func writeJSONLine(file *os.File, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal export record: %w", err)
	}
	raw = append(raw, '\n')
	if _, err = file.Write(raw); err != nil {
		return fmt.Errorf("write export record: %w", err)
	}
	return nil
}
