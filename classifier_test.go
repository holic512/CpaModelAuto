package main

import (
	"encoding/json"
	"testing"

	"cpa-model-auto/internal/modelauto"
)

func TestParseClassifierChatFencedJSON(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"choices": []any{map[string]any{
			"message": map[string]any{
				"role":    "assistant",
				"content": "```json\n{\"tier\":\"complex\",\"confidence\":0.91,\"reason\":\"architecture\"}\n```",
			},
		}},
	})
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	classification, present, err := parseClassifierResponse(raw)
	if err != nil {
		t.Fatalf("parseClassifierResponse() error = %v", err)
	}
	if !present || classification.Tier != modelauto.TierComplex || classification.Confidence != 0.91 {
		t.Fatalf("classification = %#v, present=%v", classification, present)
	}
}

func TestParseClassifierResponsesTierOnly(t *testing.T) {
	raw := []byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"{\"tier\":\"simple\"}"}]}]}`)
	classification, present, err := parseClassifierResponse(raw)
	if err != nil {
		t.Fatalf("parseClassifierResponse() error = %v", err)
	}
	if present || classification.Tier != modelauto.TierSimple {
		t.Fatalf("classification = %#v, present=%v; want tier-only simple", classification, present)
	}
}
