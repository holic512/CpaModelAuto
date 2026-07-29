package modelauto

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnalyzeChatRequestIncludesPromptsToolsAndImages(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"model": "auto",
		"messages": []any{
			map[string]any{"role": "system", "content": "system policy"},
			map[string]any{"role": "developer", "content": "developer policy"},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": "debug this code ```go\npanic(1)\n```"},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}},
			}},
		},
		"tools": []any{map[string]any{"type": "function", "function": map[string]any{"name": "lookup", "description": "search docs"}}},
	})
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	features, err := AnalyzeRequest(raw, nil, []string{"debug"})
	if err != nil {
		t.Fatalf("AnalyzeRequest() error = %v", err)
	}
	if features.MessageCount != 3 || features.ToolCount != 1 || features.ImageCount != 1 {
		t.Fatalf("features = %#v, want 3 messages, 1 tool, 1 image", features)
	}
	if features.CodeBlockCount != 1 || !strings.Contains(features.Text, "system policy") || !strings.Contains(features.Text, "developer policy") {
		t.Fatalf("text/code features = %#v", features)
	}
	if len(features.MatchedKeywords) != 1 || features.MatchedKeywords[0] != "debug" {
		t.Fatalf("matched keywords = %#v, want debug", features.MatchedKeywords)
	}
}

func TestAnalyzeResponsesAndClassifierImageScrubbing(t *testing.T) {
	raw := []byte(`{
  "model":"auto",
  "instructions":"be exact",
  "previous_response_id":"resp_123",
  "input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"analyze this"},{"type":"input_image","image_url":"data:image/png;base64,SECRET_IMAGE"}]}],
  "tools":[{"type":"web_search_preview"}]
}`)
	features, err := AnalyzeRequest(raw, nil, nil)
	if err != nil {
		t.Fatalf("AnalyzeRequest() error = %v", err)
	}
	if features.MessageCount != 1 || features.ToolCount != 1 || features.ImageCount != 1 {
		t.Fatalf("features = %#v, want Responses counts", features)
	}
	input, err := BuildClassifierInput("openai-response", raw, features, 80)
	if err != nil {
		t.Fatalf("BuildClassifierInput() error = %v", err)
	}
	if strings.Contains(input, "SECRET_IMAGE") {
		t.Fatalf("classifier input leaked image body: %s", input)
	}
	var payload map[string]any
	if err = json.Unmarshal([]byte(input), &payload); err != nil {
		t.Fatalf("classifier input is invalid JSON: %v", err)
	}
}

func TestTrainingRequestCanRemoveImages(t *testing.T) {
	raw := []byte(`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.test/private.png"}}]}]}`)
	kept, err := TrainingRequest(raw, true)
	if err != nil || string(kept) != string(raw) {
		t.Fatalf("TrainingRequest(include=true) = %s, %v", kept, err)
	}
	removed, err := TrainingRequest(raw, false)
	if err != nil {
		t.Fatalf("TrainingRequest(include=false) error = %v", err)
	}
	if strings.Contains(string(removed), "private.png") || !strings.Contains(string(removed), "omitted") {
		t.Fatalf("TrainingRequest(include=false) = %s", removed)
	}
}
