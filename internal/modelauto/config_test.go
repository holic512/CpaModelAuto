package modelauto

import "testing"

func TestConfigValidationAndVisionResolution(t *testing.T) {
	cfg, err := ParseConfig([]byte(`
enabled: true
classifier_model: classifier
simple_model: cheap
standard_model: normal
complex_model: expensive
simple_supports_vision: false
standard_supports_vision: true
complex_supports_vision: true
classifier_error_fallback: standard
training_enabled: false
`))
	if err != nil {
		t.Fatalf("ParseConfig() error = %v", err)
	}
	if !cfg.Ready() {
		t.Fatal("Ready() = false, want true")
	}
	if tier, ok := cfg.ResolveTier(TierSimple, true); !ok || tier != TierStandard {
		t.Fatalf("ResolveTier(simple, vision) = %q, %v; want standard, true", tier, ok)
	}
	if tier, ok := cfg.ResolveTier(TierComplex, false); !ok || tier != TierComplex {
		t.Fatalf("ResolveTier(complex, text) = %q, %v; want complex, true", tier, ok)
	}
}

func TestConfigRejectsRecursiveAutoModels(t *testing.T) {
	_, err := ParseConfig([]byte(`
classifier_model: auto(high)
simple_model: cheap
standard_model: normal
complex_model: expensive
training_enabled: false
`))
	if err == nil {
		t.Fatal("ParseConfig() error = nil, want recursive auto rejection")
	}
}

func TestAutoModelSuffix(t *testing.T) {
	if !IsAutoModel(" AUTO(high) ") {
		t.Fatal("IsAutoModel(auto(high)) = false")
	}
	if got := ApplyAutoSuffix("worker", "auto(high)"); got != "worker(high)" {
		t.Fatalf("ApplyAutoSuffix() = %q, want worker(high)", got)
	}
}
