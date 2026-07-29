/*
@file config.go
@project CpaModelAuto
@module Router configuration
@description Defines plugin defaults, validation, model tier lookup, vision eligibility, and auto model suffix handling.
@logic Normalize YAML values, reject recursive auto targets, expose readiness, and resolve an eligible worker tier without changing configured model ownership.
@dependencies gopkg.in/yaml.v3
@index_tags config, validation, tiers, vision, auto-model
@author holic512
*/
package modelauto

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

type Tier string

const (
	TierSimple   Tier = "simple"
	TierStandard Tier = "standard"
	TierComplex  Tier = "complex"
)

var orderedTiers = []Tier{TierSimple, TierStandard, TierComplex}

type Config struct {
	Enabled                 bool     `yaml:"enabled"`
	ClassifierModel         string   `yaml:"classifier_model"`
	SimpleModel             string   `yaml:"simple_model"`
	StandardModel           string   `yaml:"standard_model"`
	ComplexModel            string   `yaml:"complex_model"`
	SimpleSupportsVision    bool     `yaml:"simple_supports_vision"`
	StandardSupportsVision  bool     `yaml:"standard_supports_vision"`
	ComplexSupportsVision   bool     `yaml:"complex_supports_vision"`
	SimpleMaxChars          int      `yaml:"simple_max_chars"`
	ComplexMinChars         int      `yaml:"complex_min_chars"`
	ClassifierMaxChars      int      `yaml:"classifier_max_chars"`
	ClassifierMinConfidence float64  `yaml:"classifier_min_confidence"`
	ForceSimpleKeywords     []string `yaml:"force_simple_keywords"`
	ForceComplexKeywords    []string `yaml:"force_complex_keywords"`
	ClassifierErrorFallback Tier     `yaml:"classifier_error_fallback"`
	TrainingEnabled         bool     `yaml:"training_enabled"`
	TrainingDir             string   `yaml:"training_dir"`
	TrainingIncludeImages   bool     `yaml:"training_include_images"`
	TrainingMaxBodyBytes    int      `yaml:"training_max_body_bytes"`
	EmitDecisionHeaders     bool     `yaml:"emit_decision_headers"`
}

func DefaultConfig() Config {
	return Config{
		Enabled:                 true,
		SimpleMaxChars:          120,
		ComplexMinChars:         1000,
		ClassifierMaxChars:      6000,
		ClassifierMinConfidence: 0.65,
		ClassifierErrorFallback: TierStandard,
		TrainingEnabled:         true,
		TrainingDir:             "data/model-auto-router",
		TrainingIncludeImages:   true,
		TrainingMaxBodyBytes:    16 * 1024 * 1024,
	}
}

func ParseConfig(raw []byte) (Config, error) {
	cfg := DefaultConfig()
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			return Config{}, fmt.Errorf("parse plugin config: %w", err)
		}
	}
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) normalize() {
	if c == nil {
		return
	}
	c.ClassifierModel = strings.TrimSpace(c.ClassifierModel)
	c.SimpleModel = strings.TrimSpace(c.SimpleModel)
	c.StandardModel = strings.TrimSpace(c.StandardModel)
	c.ComplexModel = strings.TrimSpace(c.ComplexModel)
	c.TrainingDir = strings.TrimSpace(c.TrainingDir)
	c.ForceSimpleKeywords = normalizeKeywords(c.ForceSimpleKeywords)
	c.ForceComplexKeywords = normalizeKeywords(c.ForceComplexKeywords)
	c.ClassifierErrorFallback = Tier(strings.ToLower(strings.TrimSpace(string(c.ClassifierErrorFallback))))
}

func normalizeKeywords(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, value)
	}
	return out
}

func (c Config) Validate() error {
	if c.SimpleMaxChars < 0 {
		return fmt.Errorf("simple_max_chars must be non-negative")
	}
	if c.ComplexMinChars <= c.SimpleMaxChars {
		return fmt.Errorf("complex_min_chars must be greater than simple_max_chars")
	}
	if c.ClassifierMaxChars <= 0 {
		return fmt.Errorf("classifier_max_chars must be positive")
	}
	if c.ClassifierMinConfidence < 0 || c.ClassifierMinConfidence > 1 {
		return fmt.Errorf("classifier_min_confidence must be between 0 and 1")
	}
	if !ValidTier(c.ClassifierErrorFallback) {
		return fmt.Errorf("classifier_error_fallback must be simple, standard, or complex")
	}
	if c.TrainingEnabled {
		if c.TrainingDir == "" {
			return fmt.Errorf("training_dir is required when training_enabled is true")
		}
		if c.TrainingMaxBodyBytes <= 0 {
			return fmt.Errorf("training_max_body_bytes must be positive")
		}
	}
	for name, model := range map[string]string{
		"classifier_model": c.ClassifierModel,
		"simple_model":     c.SimpleModel,
		"standard_model":   c.StandardModel,
		"complex_model":    c.ComplexModel,
	} {
		if model != "" && IsAutoModel(model) {
			return fmt.Errorf("%s must not reference auto", name)
		}
	}
	return nil
}

func (c Config) Ready() bool {
	return c.Enabled && c.ClassifierModel != "" && c.SimpleModel != "" && c.StandardModel != "" && c.ComplexModel != ""
}

func ValidTier(tier Tier) bool {
	switch tier {
	case TierSimple, TierStandard, TierComplex:
		return true
	default:
		return false
	}
}

func (c Config) Model(tier Tier) string {
	switch tier {
	case TierSimple:
		return c.SimpleModel
	case TierStandard:
		return c.StandardModel
	case TierComplex:
		return c.ComplexModel
	default:
		return ""
	}
}

func (c Config) SupportsVision(tier Tier) bool {
	switch tier {
	case TierSimple:
		return c.SimpleSupportsVision
	case TierStandard:
		return c.StandardSupportsVision
	case TierComplex:
		return c.ComplexSupportsVision
	default:
		return false
	}
}

func (c Config) HasVisionModel() bool {
	for _, tier := range orderedTiers {
		if c.Model(tier) != "" && c.SupportsVision(tier) {
			return true
		}
	}
	return false
}

func (c Config) ResolveTier(requested Tier, needsVision bool) (Tier, bool) {
	requestedIndex := tierIndex(requested)
	if requestedIndex < 0 {
		requestedIndex = tierIndex(TierStandard)
	}
	for distance := 0; distance < len(orderedTiers); distance++ {
		upper := requestedIndex + distance
		if upper < len(orderedTiers) {
			tier := orderedTiers[upper]
			if c.tierEligible(tier, needsVision) {
				return tier, true
			}
		}
		lower := requestedIndex - distance
		if distance > 0 && lower >= 0 {
			tier := orderedTiers[lower]
			if c.tierEligible(tier, needsVision) {
				return tier, true
			}
		}
	}
	return "", false
}

func (c Config) tierEligible(tier Tier, needsVision bool) bool {
	if c.Model(tier) == "" {
		return false
	}
	return !needsVision || c.SupportsVision(tier)
}

func tierIndex(tier Tier) int {
	for i, candidate := range orderedTiers {
		if candidate == tier {
			return i
		}
	}
	return -1
}

func IsAutoModel(model string) bool {
	trimmed := strings.TrimSpace(model)
	lower := strings.ToLower(trimmed)
	return lower == "auto" || (strings.HasPrefix(lower, "auto(") && strings.HasSuffix(lower, ")"))
}

func ApplyAutoSuffix(model, requested string) string {
	requested = strings.TrimSpace(requested)
	if len(requested) <= len("auto") || !strings.EqualFold(requested[:len("auto")], "auto") {
		return model
	}
	suffix := strings.TrimSpace(requested[len("auto"):])
	if suffix == "" {
		return model
	}
	return strings.TrimSpace(model) + suffix
}
