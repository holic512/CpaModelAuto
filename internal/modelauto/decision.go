/*
@file decision.go
@project CpaModelAuto
@module Difficulty decision policy
@description Implements deterministic length and keyword fast paths plus classifier confidence normalization.
@logic Prefer forced complex rules, use the short simple path only without tools or images, and fall back to the configured tier for invalid or uncertain classifier output.
@dependencies Config, Features
@index_tags routing, rules, classifier, confidence, fallback
@author holic512
*/
package modelauto

import "strings"

type Classification struct {
	Tier       Tier    `json:"tier"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
}

type Decision struct {
	Source     string  `json:"source"`
	Tier       Tier    `json:"tier"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason,omitempty"`
}

func FastDecision(cfg Config, features Features) (Decision, bool) {
	if HasKeyword(features.Text, cfg.ForceComplexKeywords) {
		return Decision{Source: "rule", Tier: TierComplex, Confidence: 1, Reason: "force_complex_keyword"}, true
	}
	if features.CharacterCount >= cfg.ComplexMinChars {
		return Decision{Source: "rule", Tier: TierComplex, Confidence: 1, Reason: "complex_length_threshold"}, true
	}
	if HasKeyword(features.Text, cfg.ForceSimpleKeywords) {
		return Decision{Source: "rule", Tier: TierSimple, Confidence: 1, Reason: "force_simple_keyword"}, true
	}
	if features.ImageCount == 0 && features.ToolCount == 0 && features.CharacterCount <= cfg.SimpleMaxChars {
		return Decision{Source: "rule", Tier: TierSimple, Confidence: 1, Reason: "simple_length_threshold"}, true
	}
	return Decision{}, false
}

func NormalizeClassification(cfg Config, classification Classification) Decision {
	classification.Tier = Tier(strings.ToLower(strings.TrimSpace(string(classification.Tier))))
	classification.Reason = strings.TrimSpace(classification.Reason)
	if !ValidTier(classification.Tier) || classification.Confidence < cfg.ClassifierMinConfidence || classification.Confidence > 1 {
		return Decision{
			Source:     "fallback",
			Tier:       cfg.ClassifierErrorFallback,
			Confidence: classification.Confidence,
			Reason:     "classifier_low_confidence_or_invalid",
		}
	}
	return Decision{
		Source:     "classifier",
		Tier:       classification.Tier,
		Confidence: classification.Confidence,
		Reason:     classification.Reason,
	}
}
