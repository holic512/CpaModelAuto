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
			Name:             "智能模型自动路由",
			Version:          pluginVersion,
			Author:           "holic512",
			GitHubRepository: "https://github.com/holic512/CpaModelAuto",
			ConfigFields: []configField{
				{Name: "classifier_model", Type: "string", Description: "难度判断模型。仅在规则无法直接判断时调用，请填写 CPA 中已有的模型名称。"},
				{Name: "simple_model", Type: "string", Description: "简单任务处理模型，请填写 CPA 中已有的模型名称。"},
				{Name: "standard_model", Type: "string", Description: "常规任务处理模型，也是判断失败时的默认降级模型。"},
				{Name: "complex_model", Type: "string", Description: "复杂任务处理模型，请填写能力最强的模型名称。"},
				{Name: "simple_supports_vision", Type: "boolean", Description: "简单任务模型是否支持图片输入。"},
				{Name: "standard_supports_vision", Type: "boolean", Description: "常规任务模型是否支持图片输入。"},
				{Name: "complex_supports_vision", Type: "boolean", Description: "复杂任务模型是否支持图片输入。"},
				{Name: "simple_max_chars", Type: "integer", Description: "无图片、工具和复杂关键词时，直接使用简单模型的最大字符数。"},
				{Name: "complex_min_chars", Type: "integer", Description: "达到此字符数后直接使用复杂模型。"},
				{Name: "classifier_max_chars", Type: "integer", Description: "发送给难度判断模型的规范化请求最大字符数；训练原始请求不受此限制。"},
				{Name: "classifier_min_confidence", Type: "number", Description: "接受判断结果所需的最低置信度，范围为 0 到 1。"},
				{Name: "force_simple_keywords", Type: "array", Description: "强制选择简单档的关键词列表，不区分大小写。"},
				{Name: "force_complex_keywords", Type: "array", Description: "强制选择复杂档的关键词列表，不区分大小写，优先级高于简单规则。"},
				{Name: "classifier_error_fallback", Type: "enum", EnumValues: []string{"simple", "standard", "complex"}, Description: "判断调用失败、格式错误或置信度不足时使用的档位。"},
				{Name: "training_enabled", Type: "boolean", Description: "是否把完成的路由事件追加到按日 JSONL 训练文件。"},
				{Name: "training_dir", Type: "string", Description: "训练数据目录；相对路径以 CPA 工作目录为基准。"},
				{Name: "training_include_images", Type: "boolean", Description: "训练记录是否保留图片 URL 和 Base64 图片正文。"},
				{Name: "training_max_body_bytes", Type: "integer", Description: "单条训练事件允许保存的最大序列化字节数。"},
				{Name: "emit_decision_headers", Type: "boolean", Description: "是否在响应头中输出请求 ID、所选档位、实际模型和判断来源。"},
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
			DisplayName:                "自动智能选模",
			Description:                "根据图片能力、长度、关键词和判断模型置信度，自动选择简单、常规或复杂模型。",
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
