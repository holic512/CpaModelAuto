package modelauto

import "testing"

func TestFastDecisionPrecedence(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ForceSimpleKeywords = []string{"cheap"}
	cfg.ForceComplexKeywords = []string{"architecture"}

	tests := []struct {
		name     string
		features Features
		tier     Tier
		decided  bool
	}{
		{name: "complex keyword", features: Features{Text: "architecture", CharacterCount: 12}, tier: TierComplex, decided: true},
		{name: "complex length", features: Features{Text: "long", CharacterCount: 1000}, tier: TierComplex, decided: true},
		{name: "simple keyword", features: Features{Text: "cheap", CharacterCount: 300}, tier: TierSimple, decided: true},
		{name: "short simple", features: Features{Text: "hello", CharacterCount: 5}, tier: TierSimple, decided: true},
		{name: "tool needs classifier", features: Features{Text: "hello", CharacterCount: 5, ToolCount: 1}, decided: false},
		{name: "image needs classifier", features: Features{Text: "hello", CharacterCount: 5, ImageCount: 1}, decided: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			decision, decided := FastDecision(cfg, test.features)
			if decided != test.decided || (decided && decision.Tier != test.tier) {
				t.Fatalf("FastDecision() = %#v, %v; want tier=%q decided=%v", decision, decided, test.tier, test.decided)
			}
		})
	}
}

func TestNormalizeClassificationFallback(t *testing.T) {
	cfg := DefaultConfig()
	decision := NormalizeClassification(cfg, Classification{Tier: TierComplex, Confidence: 0.4})
	if decision.Source != "fallback" || decision.Tier != TierStandard {
		t.Fatalf("NormalizeClassification() = %#v, want standard fallback", decision)
	}
}
