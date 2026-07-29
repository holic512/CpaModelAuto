/*
@file executor.go
@project CpaModelAuto
@module Auto model execution orchestration
@description Analyzes auto requests, applies rules or classifier decisions, selects a vision-capable worker, executes non-streaming calls, counts tokens, and records training events.
@logic Capture the complete client body, fail early for unsupported vision, route ambiguous work through the classifier, rewrite only the nested model request, and persist one terminal event with actual execution metrics.
@dependencies internal/modelauto, internal/training, CPA host.model.execute callback
@index_tags executor, auto-routing, training, non-stream, token-count
@author holic512
*/
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cpa-model-auto/internal/modelauto"
	"cpa-model-auto/internal/training"
)

var trainingWriter training.Writer

type routingExecution struct {
	Config         modelauto.Config
	Request        rpcExecutorRequest
	RequestID      string
	Protocol       string
	RequestedModel string
	SelectedTier   modelauto.Tier
	SelectedModel  string
	Body           []byte
	Headers        http.Header
	Event          training.Event
	StartedAt      time.Time
}

func executeNonStream(raw []byte) ([]byte, error) {
	var request rpcExecutorRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, fmt.Errorf("decode executor request: %w", err)
	}
	execution, err := prepareRoutingExecution(request, false)
	if err != nil {
		if execution != nil {
			execution.finishFailure(err, statusFromError(err, http.StatusBadRequest))
		}
		return nil, err
	}
	result, err := invokeHost(methodHostModelExecute, execution.hostRequest(false))
	if err != nil {
		execution.finishFailure(err, statusFromError(err, http.StatusBadGateway))
		return nil, err
	}
	var response hostModelExecutionResponse
	if err = json.Unmarshal(result, &response); err != nil {
		err = fmt.Errorf("decode worker model response: %w", err)
		execution.finishFailure(err, http.StatusBadGateway)
		return nil, err
	}
	if response.StatusCode == 0 {
		response.StatusCode = http.StatusOK
	}
	response.Body = rewriteOutputModel(response.Body, execution.SelectedModel)
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		err = rpcError{message: fmt.Sprintf("worker model returned HTTP %d", response.StatusCode), status: response.StatusCode}
		execution.finishResponse(false, response.StatusCode, response.Body, err)
		return nil, err
	}
	execution.finishResponse(true, response.StatusCode, response.Body, nil)
	headers := cloneHeader(response.Headers)
	if execution.Config.EmitDecisionHeaders {
		headers = addDecisionHeaders(headers, execution.RequestID, string(execution.SelectedTier), execution.SelectedModel, execution.Event.Decision.Source)
	}
	return okEnvelope(executorResponse{
		Payload: response.Body,
		Headers: headers,
		Metadata: map[string]any{
			"status_code": response.StatusCode,
			"auto_router": map[string]any{
				"request_id": execution.RequestID,
				"tier":       execution.SelectedTier,
				"model":      execution.SelectedModel,
				"source":     execution.Event.Decision.Source,
			},
		},
	})
}

func countTokens(raw []byte) ([]byte, error) {
	var request rpcExecutorRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, fmt.Errorf("decode count-tokens request: %w", err)
	}
	body := originalBody(request)
	features, err := modelauto.AnalyzeRequest(body, nil, nil)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]int{
		"input_tokens": features.EstimatedTokens,
		"total_tokens": features.EstimatedTokens,
	})
	if err != nil {
		return nil, err
	}
	return okEnvelope(executorResponse{Payload: payload})
}

func prepareRoutingExecution(request rpcExecutorRequest, stream bool) (*routingExecution, error) {
	startedAt := time.Now()
	cfg := currentConfig()
	protocol := executorProtocol(request)
	body := originalBody(request)
	requestedModel := strings.TrimSpace(request.Model)
	execution := &routingExecution{
		Config:         cfg,
		Request:        request,
		RequestID:      newRequestID(),
		Protocol:       protocol,
		RequestedModel: requestedModel,
		Headers:        safeNestedHeaders(request.Headers),
		StartedAt:      startedAt,
	}
	execution.Event = training.NewEvent(execution.RequestID, protocol, startedAt)
	execution.Event.RawRequest = training.RawJSON(body)
	if !cfg.Ready() {
		return execution, rpcError{message: "model-auto-router is not fully configured", status: http.StatusServiceUnavailable}
	}
	if protocol == "" {
		return execution, rpcError{message: "model-auto-router only supports openai and openai-response", status: http.StatusBadRequest}
	}
	if len(body) == 0 {
		return execution, rpcError{message: "OpenAI request body is required", status: http.StatusBadRequest}
	}
	if !modelauto.IsAutoModel(requestedModel) {
		requestedModel = modelFromBody(body)
		execution.RequestedModel = requestedModel
	}
	if !modelauto.IsAutoModel(requestedModel) {
		return execution, rpcError{message: "model-auto-router executor only accepts auto or auto(...) requests", status: http.StatusBadRequest}
	}
	trainingRequest, err := modelauto.TrainingRequest(body, cfg.TrainingIncludeImages)
	if err != nil {
		return execution, rpcError{message: err.Error(), status: http.StatusBadRequest}
	}
	execution.Event.RawRequest = trainingRequest
	features, err := modelauto.AnalyzeRequest(body, cfg.ForceSimpleKeywords, cfg.ForceComplexKeywords)
	if err != nil {
		return execution, rpcError{message: err.Error(), status: http.StatusBadRequest}
	}
	execution.Event.Features = training.Features{
		CharacterCount:  features.CharacterCount,
		EstimatedTokens: features.EstimatedTokens,
		MessageCount:    features.MessageCount,
		ToolCount:       features.ToolCount,
		ImageCount:      features.ImageCount,
		CodeBlockCount:  features.CodeBlockCount,
		MatchedKeywords: append([]string(nil), features.MatchedKeywords...),
	}
	if features.ImageCount > 0 && !cfg.HasVisionModel() {
		execution.Event.Decision = training.Decision{
			Source:     "fallback",
			Tier:       string(cfg.ClassifierErrorFallback),
			Confidence: 0,
			Reason:     "no_vision_capable_processing_model",
		}
		execution.Event.TrainingLabel = training.TrainingLabel{Tier: string(cfg.ClassifierErrorFallback), Source: "router_pseudo_label"}
		return execution, rpcError{message: "image input requires at least one configured vision-capable processing model", status: http.StatusBadRequest}
	}
	decision, decided := modelauto.FastDecision(cfg, features)
	artifacts := classifierArtifacts{}
	classifierUsed := false
	if !decided {
		classifierUsed = true
		decision, artifacts = classifyRequest(cfg, request.HostCallbackID, protocol, body, features)
	}
	resolvedTier, ok := cfg.ResolveTier(decision.Tier, features.ImageCount > 0)
	if !ok {
		return execution, rpcError{message: "no eligible processing model is configured", status: http.StatusServiceUnavailable}
	}
	selectedModel := modelauto.ApplyAutoSuffix(cfg.Model(resolvedTier), requestedModel)
	rewrittenBody, err := rewriteOpenAIRequest(body, selectedModel, stream)
	if err != nil {
		return execution, rpcError{message: err.Error(), status: http.StatusBadRequest}
	}
	execution.SelectedTier = resolvedTier
	execution.SelectedModel = selectedModel
	execution.Body = rewrittenBody
	reason := decision.Reason
	if resolvedTier != decision.Tier {
		reason = appendReason(reason, fmt.Sprintf("vision_capability_adjustment:%s->%s", decision.Tier, resolvedTier))
	}
	execution.Event.Decision = training.Decision{
		Source:              decision.Source,
		Tier:                string(resolvedTier),
		Confidence:          decision.Confidence,
		Reason:              reason,
		SelectedModel:       selectedModel,
		ClassifierLatencyMS: artifacts.LatencyMS,
	}
	if classifierUsed {
		execution.Event.Decision.ClassifierModel = cfg.ClassifierModel
		execution.Event.Decision.ClassifierRequest = artifacts.Request
		execution.Event.Decision.ClassifierResponse = artifacts.Response
	}
	execution.Event.TrainingLabel = training.TrainingLabel{Tier: string(resolvedTier), Source: "router_pseudo_label"}
	return execution, nil
}

func (e *routingExecution) hostRequest(stream bool) hostModelExecutionRequest {
	return hostModelExecutionRequest{
		EntryProtocol:  e.Protocol,
		ExitProtocol:   e.Protocol,
		Model:          e.SelectedModel,
		Stream:         stream,
		Body:           append([]byte(nil), e.Body...),
		Headers:        cloneHeader(e.Headers),
		Query:          safeNestedQuery(e.Request.Query),
		Alt:            e.Request.Alt,
		HostCallbackID: e.Request.HostCallbackID,
	}
}

func (e *routingExecution) finishResponse(success bool, status int, body []byte, executionErr error) {
	if e == nil {
		return
	}
	e.Event.Execution.Success = success
	e.Event.Execution.StatusCode = status
	e.Event.Execution.LatencyMS = time.Since(e.StartedAt).Milliseconds()
	e.Event.Execution.RawResponse = training.RawJSON(body)
	e.Event.Execution.Usage = extractUsage(body)
	if executionErr != nil {
		e.Event.Execution.Error = executionErr.Error()
	}
	e.persist()
}

func (e *routingExecution) finishFailure(err error, status int) {
	if e == nil {
		return
	}
	e.Event.Execution.Success = false
	e.Event.Execution.StatusCode = status
	e.Event.Execution.LatencyMS = time.Since(e.StartedAt).Milliseconds()
	if err != nil {
		e.Event.Execution.Error = err.Error()
	}
	e.persist()
}

func (e *routingExecution) persist() {
	if e == nil || !e.Config.TrainingEnabled {
		return
	}
	if err := trainingWriter.Write(e.Config.TrainingDir, e.Config.TrainingMaxBodyBytes, &e.Event); err != nil {
		logHost(e.Request.HostCallbackID, "error", "model-auto-router failed to save training event", map[string]any{
			"request_id": e.RequestID,
			"error":      err.Error(),
		})
	}
}

func modelFromBody(raw []byte) string {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return ""
	}
	model, _ := body["model"].(string)
	return strings.TrimSpace(model)
}

func appendReason(current, extra string) string {
	current = strings.TrimSpace(current)
	extra = strings.TrimSpace(extra)
	if current == "" {
		return extra
	}
	if extra == "" {
		return current
	}
	return current + "; " + extra
}
