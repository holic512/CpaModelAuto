package training

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriterPreservesCompleteEventBelowLimit(t *testing.T) {
	directory := t.TempDir()
	rawRequest := json.RawMessage(`{"input":"` + strings.Repeat("x", 1700) + `"}`)
	event := NewEvent("request-1", "openai", time.Date(2026, 7, 29, 12, 0, 0, 0, time.Local))
	event.RawRequest = rawRequest
	event.Decision = Decision{Source: "rule", Tier: "simple", Confidence: 1, SelectedModel: "cheap"}
	event.Execution = Execution{Success: true, StatusCode: 200, RawResponse: json.RawMessage(`{"ok":true}`)}
	event.TrainingLabel = TrainingLabel{Tier: "simple", Source: "router_pseudo_label"}
	writer := &Writer{}
	if err := writer.Write(directory, 4096, &event); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	loaded := readSingleEvent(t, directory)
	if loaded.RecordTruncated || string(loaded.RawRequest) != string(rawRequest) {
		t.Fatalf("stored event truncated unexpectedly: %#v", loaded)
	}
}

func TestWriterTruncatesOversizedEvent(t *testing.T) {
	directory := t.TempDir()
	event := NewEvent("request-2", "openai", time.Now())
	event.RawRequest = json.RawMessage(`{"input":"` + strings.Repeat("x", 10000) + `"}`)
	event.Decision = Decision{Source: "classifier", Tier: "complex", Confidence: 0.9, SelectedModel: "expensive"}
	event.Execution = Execution{Success: true, StatusCode: 200, RawResponse: json.RawMessage(`{"output":"` + strings.Repeat("y", 10000) + `"}`)}
	event.TrainingLabel = TrainingLabel{Tier: "complex", Source: "router_pseudo_label"}
	writer := &Writer{}
	if err := writer.Write(directory, 4096, &event); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	loaded := readSingleEvent(t, directory)
	if !loaded.RecordTruncated {
		t.Fatal("RecordTruncated = false, want true")
	}
}

func readSingleEvent(t *testing.T, directory string) Event {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(directory, "events-*.jsonl"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("event files = %#v, %v", paths, err)
	}
	file, err := os.Open(paths[0])
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 8*1024*1024)
	if !scanner.Scan() {
		t.Fatalf("missing event line: %v", scanner.Err())
	}
	var event Event
	if err = json.Unmarshal(scanner.Bytes(), &event); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	return event
}
