/*
@file writer.go
@project CpaModelAuto
@module Daily JSONL event writer
@description Appends completed routing events to permission-restricted daily files with a process-wide mutex and a configurable per-record size cap.
@logic First preserve the complete event; only when the serialized record exceeds the cap, mark it truncated and reduce large request, response, classifier, and stream fields before one atomic append.
@dependencies os, encoding/json
@index_tags training, jsonl, append, rotation, truncation
@author holic512
*/
package training

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type Writer struct {
	mu sync.Mutex
}

func (w *Writer) Write(directory string, maxBytes int, event *Event) error {
	if w == nil || event == nil {
		return nil
	}
	if maxBytes <= 0 {
		return fmt.Errorf("training max bytes must be positive")
	}
	line, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal training event: %w", err)
	}
	if len(line) > maxBytes {
		prepareEventForLimit(event, maxBytes)
		line, err = json.Marshal(event)
		if err != nil {
			return fmt.Errorf("marshal truncated training event: %w", err)
		}
	}
	if len(line) > maxBytes {
		return fmt.Errorf("training event exceeds configured limit after truncation")
	}
	line = append(line, '\n')

	w.mu.Lock()
	defer w.mu.Unlock()
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create training directory: %w", err)
	}
	name := "events-" + event.CreatedAt.Local().Format("2006-01-02") + ".jsonl"
	path := filepath.Join(directory, name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open training file: %w", err)
	}
	defer func() { _ = file.Close() }()
	if _, err = file.Write(line); err != nil {
		return fmt.Errorf("append training event: %w", err)
	}
	if err = file.Sync(); err != nil {
		return fmt.Errorf("sync training event: %w", err)
	}
	return nil
}

func prepareEventForLimit(event *Event, maxBytes int) {
	event.RecordTruncated = true
	requestBudget := maxBytes * 55 / 100
	classifierBudget := maxBytes * 7 / 100
	responseBudget := maxBytes * 20 / 100
	streamBudget := maxBytes * 8 / 100
	event.RawRequest = limitedRawJSON(event.RawRequest, requestBudget)
	event.Decision.ClassifierRequest = limitedRawJSON(event.Decision.ClassifierRequest, classifierBudget)
	event.Decision.ClassifierResponse = limitedRawJSON(event.Decision.ClassifierResponse, classifierBudget)
	event.Execution.RawResponse = limitedRawJSON(event.Execution.RawResponse, responseBudget)
	if len(event.Execution.StreamChunks) > 0 {
		remaining := streamBudget
		chunks := make([]string, 0, len(event.Execution.StreamChunks))
		for _, chunk := range event.Execution.StreamChunks {
			if remaining <= 0 {
				event.Execution.BodyTruncated = true
				break
			}
			if len(chunk) > remaining {
				chunk = chunk[:remaining]
				event.Execution.BodyTruncated = true
			}
			chunks = append(chunks, chunk)
			remaining -= len(chunk)
		}
		event.Execution.StreamChunks = chunks
	}
}

func limitedRawJSON(raw json.RawMessage, limit int) json.RawMessage {
	if len(raw) == 0 || limit <= 0 {
		return nil
	}
	if len(raw) <= limit && json.Valid(raw) {
		return bytes.Clone(raw)
	}
	prefix := raw
	if len(prefix) > limit {
		prefix = prefix[:limit]
	}
	wrapped, _ := json.Marshal(map[string]any{
		"_truncated":      true,
		"_original_bytes": len(raw),
		"_prefix":         string(prefix),
	})
	return wrapped
}

func RawJSON(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	if json.Valid(raw) {
		return bytes.Clone(raw)
	}
	wrapped, _ := json.Marshal(string(raw))
	return wrapped
}
