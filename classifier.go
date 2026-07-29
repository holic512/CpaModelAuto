/*
@file classifier.go
@project CpaModelAuto
@module Difficulty classifier callback
@description Builds and executes the bounded classifier request through CPA, parses Chat or Responses output, and produces a confidence-aware routing decision.
@logic Send a strict JSON-only prompt through host.model.execute, accept fenced JSON and future tier-only classifier output, and convert any call, format, or confidence failure into the configured fallback tier.
@dependencies internal/modelauto, CPA host.model.execute callback
@index_tags classifier, host-callback, chat-completions, responses, fallback
@author holic512
*/
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"cpa-model-auto/internal/modelauto"
	"cpa-model-auto/internal/training"
)

const classifierSystemPrompt = `Classify the complete request into exactly one difficulty tier.

simple: short, direct, low-risk work requiring little context or reasoning.
standard: ordinary analysis, writing, coding, tool use, or multi-step work.
complex: difficult reasoning, architecture, debugging, research, long-context synthesis, or high-risk multi-step work.

Judge the whole request, including system/developer instructions, history, tools, code, and image presence. Return JSON only:
{"tier":"simple|standard|complex","confidence":0.0,"reason":"short reason"}`

type classifierArtifacts struct {
	Request   json.RawMessage
	Response  json.RawMessage
	LatencyMS int64
}

func classifyRequest(cfg modelauto.Config, callbackID, protocol string, raw []byte, features modelauto.Features) (modelauto.Decision, classifierArtifacts) {
	started := time.Now()
	artifacts := classifierArtifacts{}
	input, err := modelauto.BuildClassifierInput(protocol, raw, features, cfg.ClassifierMaxChars)
	if err != nil {
		artifacts.LatencyMS = time.Since(started).Milliseconds()
		artifacts.Response = errorJSON(err)
		return classifierFallback(cfg, "classifier_input_error"), artifacts
	}
	body, err := json.Marshal(map[string]any{
		"model":  cfg.ClassifierModel,
		"stream": false,
		"messages": []map[string]string{
			{"role": "system", "content": classifierSystemPrompt},
			{"role": "user", "content": input},
		},
	})
	if err != nil {
		artifacts.LatencyMS = time.Since(started).Milliseconds()
		artifacts.Response = errorJSON(err)
		return classifierFallback(cfg, "classifier_request_error"), artifacts
	}
	artifacts.Request = append(json.RawMessage(nil), body...)
	result, err := invokeHost(methodHostModelExecute, hostModelExecutionRequest{
		EntryProtocol:  "openai",
		ExitProtocol:   "openai",
		Model:          cfg.ClassifierModel,
		Stream:         false,
		Body:           body,
		Headers:        nil,
		Query:          nil,
		HostCallbackID: callbackID,
	})
	artifacts.LatencyMS = time.Since(started).Milliseconds()
	if err != nil {
		artifacts.Response = errorJSON(err)
		return classifierFallback(cfg, "classifier_call_failed"), artifacts
	}
	var response hostModelExecutionResponse
	if err = json.Unmarshal(result, &response); err != nil {
		artifacts.Response = append(json.RawMessage(nil), result...)
		return classifierFallback(cfg, "classifier_response_envelope_invalid"), artifacts
	}
	artifacts.Response = training.RawJSON(response.Body)
	if response.StatusCode == 0 {
		response.StatusCode = 200
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return classifierFallback(cfg, "classifier_http_error"), artifacts
	}
	classification, confidencePresent, err := parseClassifierResponse(response.Body)
	if err != nil {
		return classifierFallback(cfg, "classifier_output_invalid"), artifacts
	}
	if !confidencePresent {
		classification.Confidence = cfg.ClassifierMinConfidence
		if classification.Reason == "" {
			classification.Reason = "tier_only_classifier_output"
		}
	}
	return modelauto.NormalizeClassification(cfg, classification), artifacts
}

func classifierFallback(cfg modelauto.Config, reason string) modelauto.Decision {
	return modelauto.Decision{
		Source:     "fallback",
		Tier:       cfg.ClassifierErrorFallback,
		Confidence: 0,
		Reason:     reason,
	}
}

func parseClassifierResponse(raw []byte) (modelauto.Classification, bool, error) {
	text, err := classifierText(raw)
	if err != nil {
		return modelauto.Classification{}, false, err
	}
	object, err := firstJSONObject(text)
	if err != nil {
		return modelauto.Classification{}, false, err
	}
	var wire struct {
		Tier       modelauto.Tier `json:"tier"`
		Confidence *float64       `json:"confidence"`
		Reason     string         `json:"reason"`
	}
	if err = json.Unmarshal(object, &wire); err != nil {
		return modelauto.Classification{}, false, fmt.Errorf("decode classifier JSON: %w", err)
	}
	classification := modelauto.Classification{Tier: wire.Tier, Reason: wire.Reason}
	if wire.Confidence != nil {
		classification.Confidence = *wire.Confidence
	}
	return classification, wire.Confidence != nil, nil
}

func classifierText(raw []byte) (string, error) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return "", fmt.Errorf("decode classifier model response: %w", err)
	}
	if choices, ok := root["choices"].([]any); ok && len(choices) > 0 {
		if choice, okChoice := choices[0].(map[string]any); okChoice {
			if message, okMessage := choice["message"].(map[string]any); okMessage {
				if text := collectTextContent(message["content"]); text != "" {
					return text, nil
				}
			}
			if text, okText := choice["text"].(string); okText && strings.TrimSpace(text) != "" {
				return text, nil
			}
		}
	}
	if text, ok := root["output_text"].(string); ok && strings.TrimSpace(text) != "" {
		return text, nil
	}
	if output, ok := root["output"]; ok {
		if text := collectTextContent(output); text != "" {
			return text, nil
		}
	}
	return "", fmt.Errorf("classifier response has no assistant text")
}

func collectTextContent(value any) string {
	segments := make([]string, 0)
	var collect func(any)
	collect = func(item any) {
		switch typed := item.(type) {
		case string:
			if strings.TrimSpace(typed) != "" {
				segments = append(segments, typed)
			}
		case []any:
			for _, child := range typed {
				collect(child)
			}
		case map[string]any:
			for _, key := range []string{"text", "output_text", "content"} {
				if child, ok := typed[key]; ok {
					collect(child)
				}
			}
		}
	}
	collect(value)
	return strings.TrimSpace(strings.Join(segments, "\n"))
}

func firstJSONObject(text string) ([]byte, error) {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```JSON")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	for offset := 0; offset < len(text); offset++ {
		if text[offset] != '{' {
			continue
		}
		decoder := json.NewDecoder(strings.NewReader(text[offset:]))
		var candidate json.RawMessage
		if err := decoder.Decode(&candidate); err != nil || len(candidate) == 0 || candidate[0] != '{' {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(candidate, &fields); err == nil && len(fields["tier"]) > 0 {
			return bytes.Clone(candidate), nil
		}
	}
	return nil, fmt.Errorf("classifier text does not contain a JSON object")
}

func errorJSON(err error) json.RawMessage {
	if err == nil {
		return nil
	}
	raw, _ := json.Marshal(map[string]string{"error": err.Error()})
	return raw
}
