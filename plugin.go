/*
@file plugin.go
@project CpaModelAuto
@module Plugin registration and lifecycle
@description Owns hot-reloadable configuration, capability metadata, auto model registration, and model-router decisions.
@logic Parse CPA configuration atomically, expose auto only when ready, and route matching OpenAI requests to this plugin executor.
@dependencies internal/modelauto, CLIProxyAPI RPC schema v2
@index_tags registration, config, model-provider, model-router
@author holic512
*/
package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"

	"cpa-model-auto/internal/modelauto"
)

var configValue atomic.Value

func init() {
	configValue.Store(modelauto.DefaultConfig())
}

func handleMethod(method string, request []byte) ([]byte, error) {
	switch method {
	case methodPluginRegister, methodPluginReconfigure:
		if err := configure(request); err != nil {
			return nil, err
		}
		return okEnvelope(registration())
	case methodModelStatic:
		return okEnvelope(staticModels())
	case methodModelForAuth:
		return okEnvelope(modelResponse{Provider: pluginID, Models: []modelInfo{}})
	case methodModelRoute:
		return routeModel(request)
	case methodExecutorIdentifier:
		return okEnvelope(map[string]string{"identifier": pluginID})
	case methodExecutorExecute:
		return executeNonStream(request)
	case methodExecutorExecuteStream:
		return executeStream(request)
	case methodExecutorCountTokens:
		return countTokens(request)
	case methodExecutorHTTPRequest:
		return errorEnvelope("not_implemented", "model-auto-router does not own direct HTTP routes", 501), nil
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method, 0), nil
	}
}

func configure(raw []byte) error {
	var request lifecycleRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &request); err != nil {
			return fmt.Errorf("decode lifecycle request: %w", err)
		}
	}
	cfg, err := modelauto.ParseConfig(request.ConfigYAML)
	if err != nil {
		return err
	}
	configValue.Store(cfg)
	return nil
}

func currentConfig() modelauto.Config {
	if raw := configValue.Load(); raw != nil {
		if cfg, ok := raw.(modelauto.Config); ok {
			return cfg
		}
	}
	return modelauto.DefaultConfig()
}

func registration() pluginRegistration {
	return pluginRegistration{
		SchemaVersion: schemaVersion,
		Metadata: pluginMetadata{
			Name:             pluginID,
			Version:          pluginVersion,
			Author:           "holic512",
			GitHubRepository: "https://github.com/router-for-me/CLIProxyAPI",
			ConfigFields: []configField{
				{Name: "classifier_model", Type: "string", Description: "Model used only for ambiguous difficulty classification."},
				{Name: "simple_model", Type: "string", Description: "Processing model for simple requests."},
				{Name: "standard_model", Type: "string", Description: "Processing model for normal requests and classifier fallback."},
				{Name: "complex_model", Type: "string", Description: "Processing model for complex requests."},
				{Name: "simple_supports_vision", Type: "boolean", Description: "Whether simple_model accepts image input."},
				{Name: "standard_supports_vision", Type: "boolean", Description: "Whether standard_model accepts image input."},
				{Name: "complex_supports_vision", Type: "boolean", Description: "Whether complex_model accepts image input."},
				{Name: "simple_max_chars", Type: "integer", Description: "Maximum text characters for the rule-based simple fast path."},
				{Name: "complex_min_chars", Type: "integer", Description: "Minimum text characters for the rule-based complex fast path."},
				{Name: "classifier_max_chars", Type: "integer", Description: "Maximum serialized request characters sent to the classifier."},
				{Name: "classifier_min_confidence", Type: "number", Description: "Minimum accepted classifier confidence from 0 to 1."},
				{Name: "force_simple_keywords", Type: "array", Description: "Case-insensitive literal keywords that force the simple tier."},
				{Name: "force_complex_keywords", Type: "array", Description: "Case-insensitive literal keywords that force the complex tier."},
				{Name: "classifier_error_fallback", Type: "enum", EnumValues: []string{"simple", "standard", "complex"}, Description: "Tier used when classification is unavailable or uncertain."},
				{Name: "training_enabled", Type: "boolean", Description: "Append completed routing events to daily JSONL files."},
				{Name: "training_dir", Type: "string", Description: "Training event directory relative to the CPA working directory unless absolute."},
				{Name: "training_include_images", Type: "boolean", Description: "Keep image URLs and base64 image bodies in raw_request training records."},
				{Name: "training_max_body_bytes", Type: "integer", Description: "Maximum serialized bytes for one training event."},
				{Name: "emit_decision_headers", Type: "boolean", Description: "Expose selected tier, model, source, and request ID in response headers."},
			},
		},
		Capabilities: registrationCapabilities{
			ModelProvider:         true,
			ModelRouter:           true,
			Executor:              true,
			ExecutorModelScope:    "static",
			ExecutorInputFormats:  []string{"openai", "openai-response"},
			ExecutorOutputFormats: []string{"openai", "openai-response"},
		},
	}
}

func staticModels() modelResponse {
	cfg := currentConfig()
	if !cfg.Ready() {
		return modelResponse{Provider: pluginID, Models: []modelInfo{}}
	}
	modalities := []string{"text"}
	if cfg.HasVisionModel() {
		modalities = append(modalities, "image")
	}
	return modelResponse{
		Provider: pluginID,
		Models: []modelInfo{{
			ID:                         "auto",
			Object:                     "model",
			OwnedBy:                    pluginID,
			Type:                       "chat",
			DisplayName:                "Auto Model Router",
			Description:                "Routes OpenAI-compatible requests by capability, rules, and classifier confidence.",
			SupportedGenerationMethods: []string{"chat"},
			SupportedInputModalities:   modalities,
			SupportedOutputModalities:  []string{"text"},
			UserDefined:                true,
		}},
	}
}

func routeModel(raw []byte) ([]byte, error) {
	var request rpcModelRouteRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, fmt.Errorf("decode model route request: %w", err)
	}
	cfg := currentConfig()
	format := strings.ToLower(strings.TrimSpace(request.SourceFormat))
	if !cfg.Ready() || !modelauto.IsAutoModel(request.RequestedModel) || (format != "openai" && format != "openai-response") {
		return okEnvelope(modelRouteResponse{Handled: false})
	}
	return okEnvelope(modelRouteResponse{
		Handled:    true,
		TargetKind: "self",
		Reason:     "auto_model_router",
	})
}

func okEnvelope(result any) ([]byte, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{OK: true, Result: raw})
}

func errorEnvelope(code, message string, status int) []byte {
	raw, _ := json.Marshal(envelope{
		OK: false,
		Error: &envelopeError{
			Code:       code,
			Message:    message,
			HTTPStatus: status,
		},
	})
	return raw
}
