package training

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportFiltersDeduplicatesAndRejectsBrokenLines(t *testing.T) {
	input := t.TempDir()
	output := filepath.Join(t.TempDir(), "export")
	path := filepath.Join(input, "events-2026-07-29.jsonl")
	success := NewEvent("success", "openai", time.Now())
	success.RawRequest = json.RawMessage(`{"messages":[{"role":"system","content":"policy"},{"role":"user","content":"hello"}]}`)
	success.Decision = Decision{Source: "classifier", Tier: "standard", Confidence: 0.92, SelectedModel: "normal"}
	success.Execution = Execution{Success: true, StatusCode: 200}
	success.TrainingLabel = TrainingLabel{Tier: "standard", Source: "router_pseudo_label"}
	duplicate := success
	duplicate.RequestID = "duplicate"
	failure := success
	failure.RequestID = "failure"
	failure.RawRequest = json.RawMessage(`{"messages":[{"role":"user","content":"failed"}]}`)
	failure.Execution.Success = false

	var lines []string
	for _, event := range []Event{success, duplicate, failure} {
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatalf("Marshal() error = %v", err)
		}
		lines = append(lines, string(raw))
	}
	lines = append(lines, `{"broken":`)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	stats, err := Export(ExportOptions{InputDirectory: input, OutputDirectory: output, ClassifierOnly: true, MinConfidence: 0.9})
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	if stats.Scanned != 4 || stats.Duplicate != 1 || stats.Rejected != 2 || stats.Train+stats.Eval != 1 {
		t.Fatalf("Export() stats = %#v", stats)
	}
	train, _ := os.ReadFile(filepath.Join(output, "router-train.jsonl"))
	eval, _ := os.ReadFile(filepath.Join(output, "router-eval.jsonl"))
	sample := strings.TrimSpace(string(append(train, eval...)))
	if !strings.Contains(sample, `\"tier\":\"standard\"`) || !strings.Contains(sample, `system`) {
		t.Fatalf("export sample = %s", sample)
	}
	rejected, _ := os.ReadFile(filepath.Join(output, "rejected.jsonl"))
	if !strings.Contains(string(rejected), "execution_failed") || !strings.Contains(string(rejected), "invalid_json") {
		t.Fatalf("rejected records = %s", rejected)
	}
}
