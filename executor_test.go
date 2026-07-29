package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cpa-model-auto/internal/training"
)

func TestExecuteNonStreamSimplePreservesPromptsAndStripsAuth(t *testing.T) {
	directory := t.TempDir()
	cfg := readyTestConfig(directory)
	cfg.TrainingEnabled = true
	setTestConfig(t, cfg)

	previousInvoke := invokeHost
	defer func() { invokeHost = previousInvoke }()
	invokeHost = func(method string, payload any) (json.RawMessage, error) {
		if method != methodHostModelExecute {
			return nil, fmt.Errorf("unexpected host method %s", method)
		}
		request, ok := payload.(hostModelExecutionRequest)
		if !ok {
			return nil, fmt.Errorf("unexpected payload type %T", payload)
		}
		if request.Headers.Get("Authorization") != "" || request.Headers.Get("X-API-Key") != "" {
			return nil, fmt.Errorf("sensitive headers were forwarded: %#v", request.Headers)
		}
		if request.Model != "simple-model(high)" || request.Stream {
			return nil, fmt.Errorf("worker request = %#v", request)
		}
		var body map[string]any
		if err := json.Unmarshal(request.Body, &body); err != nil {
			return nil, err
		}
		if body["model"] != "simple-model(high)" || body["stream"] != false {
			return nil, fmt.Errorf("rewritten body = %#v", body)
		}
		responseBody := []byte(`{"id":"chatcmpl_1","model":"provider-alias","choices":[{"message":{"role":"assistant","content":"done"}}],"usage":{"prompt_tokens":9,"completion_tokens":1}}`)
		return marshalHostResult(hostModelExecutionResponse{StatusCode: 200, Headers: http.Header{"X-Upstream": []string{"yes"}}, Body: responseBody})
	}

	clientBody := []byte(`{"model":"auto(high)","messages":[{"role":"system","content":"system built-in policy"},{"role":"developer","content":"developer policy"},{"role":"user","content":"hi"}]}`)
	rpcRaw, _ := json.Marshal(rpcExecutorRequest{
		Model:           "auto(high)",
		Format:          "openai",
		SourceFormat:    "openai",
		Headers:         http.Header{"Authorization": []string{"Bearer secret"}, "X-API-Key": []string{"secret"}},
		OriginalRequest: clientBody,
		HostCallbackID:  "callback-1",
	})
	raw, err := executeNonStream(rpcRaw)
	if err != nil {
		t.Fatalf("executeNonStream() error = %v", err)
	}
	response := decodeExecutorEnvelope(t, raw)
	if response.Headers.Get("X-CPA-Auto-Model") != "simple-model(high)" {
		t.Fatalf("decision headers = %#v", response.Headers)
	}
	var responseBody map[string]any
	if err = json.Unmarshal(response.Payload, &responseBody); err != nil {
		t.Fatalf("response body error = %v", err)
	}
	if responseBody["model"] != "simple-model(high)" {
		t.Fatalf("response model = %#v", responseBody["model"])
	}
	event := readTrainingEvent(t, directory)
	if !strings.Contains(string(event.RawRequest), "system built-in policy") || !strings.Contains(string(event.RawRequest), "developer policy") {
		t.Fatalf("raw request did not preserve prompts: %s", event.RawRequest)
	}
	if event.Decision.Tier != "simple" || event.Decision.SelectedModel != "simple-model(high)" || !event.Execution.Success {
		t.Fatalf("event = %#v", event)
	}
	if !strings.Contains(string(event.Execution.RawResponse), "done") || !strings.Contains(string(event.Execution.Usage), "prompt_tokens") {
		t.Fatalf("execution capture = %#v", event.Execution)
	}
}

func TestExecuteNonStreamResponsesProtocol(t *testing.T) {
	cfg := readyTestConfig(t.TempDir())
	setTestConfig(t, cfg)
	previousInvoke := invokeHost
	defer func() { invokeHost = previousInvoke }()
	invokeHost = func(method string, payload any) (json.RawMessage, error) {
		request := payload.(hostModelExecutionRequest)
		if method != methodHostModelExecute || request.EntryProtocol != "openai-response" || request.ExitProtocol != "openai-response" {
			return nil, fmt.Errorf("Responses worker request = %#v method=%s", request, method)
		}
		return marshalHostResult(hostModelExecutionResponse{StatusCode: 200, Body: []byte(`{"id":"resp_1","model":"alias","output":[],"usage":{"input_tokens":3,"output_tokens":1}}`)})
	}
	body := []byte(`{"model":"auto","instructions":"answer briefly","input":"hello"}`)
	rpcRaw, _ := json.Marshal(rpcExecutorRequest{Model: "auto", Format: "openai-response", SourceFormat: "openai-response", OriginalRequest: body})
	raw, err := executeNonStream(rpcRaw)
	if err != nil {
		t.Fatalf("executeNonStream(Responses) error = %v", err)
	}
	response := decodeExecutorEnvelope(t, raw)
	if !strings.Contains(string(response.Payload), `"model":"simple-model"`) {
		t.Fatalf("Responses payload = %s", response.Payload)
	}
}

func TestExecuteNonStreamClassifierAndFallback(t *testing.T) {
	tests := []struct {
		name               string
		classifierResult   json.RawMessage
		classifierError    error
		wantWorker         string
		wantDecisionSource string
	}{
		{
			name:               "classifier complex",
			classifierResult:   mustHostResult(hostModelExecutionResponse{StatusCode: 200, Body: []byte(`{"choices":[{"message":{"content":"{\"tier\":\"complex\",\"confidence\":0.94,\"reason\":\"multi-step\"}"}}]}`)}),
			wantWorker:         "complex-model",
			wantDecisionSource: "classifier",
		},
		{
			name:               "classifier call failure",
			classifierError:    rpcError{message: "classifier unavailable", status: 503},
			wantWorker:         "standard-model",
			wantDecisionSource: "fallback",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := readyTestConfig(t.TempDir())
			setTestConfig(t, cfg)
			previousInvoke := invokeHost
			defer func() { invokeHost = previousInvoke }()
			calls := 0
			invokeHost = func(method string, payload any) (json.RawMessage, error) {
				calls++
				if calls == 1 {
					if method != methodHostModelExecute {
						return nil, fmt.Errorf("classifier method = %s", method)
					}
					return test.classifierResult, test.classifierError
				}
				request := payload.(hostModelExecutionRequest)
				if request.Model != test.wantWorker {
					return nil, fmt.Errorf("worker model = %q, want %q", request.Model, test.wantWorker)
				}
				return marshalHostResult(hostModelExecutionResponse{StatusCode: 200, Body: []byte(`{"model":"ignored","choices":[]}`)})
			}
			body := []byte(`{"model":"auto","messages":[{"role":"user","content":"` + strings.Repeat("analyze ", 30) + `"}]}`)
			rpcRaw, _ := json.Marshal(rpcExecutorRequest{Model: "auto", Format: "openai", SourceFormat: "openai", OriginalRequest: body, HostCallbackID: "callback"})
			raw, err := executeNonStream(rpcRaw)
			if err != nil {
				t.Fatalf("executeNonStream() error = %v", err)
			}
			response := decodeExecutorEnvelope(t, raw)
			meta := response.Metadata["auto_router"].(map[string]any)
			if meta["source"] != test.wantDecisionSource || meta["model"] != test.wantWorker {
				t.Fatalf("auto metadata = %#v", meta)
			}
		})
	}
}

func TestClassifierArtifactsAreSaved(t *testing.T) {
	directory := t.TempDir()
	cfg := readyTestConfig(directory)
	cfg.TrainingEnabled = true
	setTestConfig(t, cfg)
	previousInvoke := invokeHost
	defer func() { invokeHost = previousInvoke }()
	calls := 0
	classifierBody := []byte(`{"choices":[{"message":{"content":"{\"tier\":\"standard\",\"confidence\":0.88,\"reason\":\"analysis\"}"}}]}`)
	invokeHost = func(_ string, _ any) (json.RawMessage, error) {
		calls++
		if calls == 1 {
			return marshalHostResult(hostModelExecutionResponse{StatusCode: 200, Body: classifierBody})
		}
		return marshalHostResult(hostModelExecutionResponse{StatusCode: 200, Body: []byte(`{"model":"standard-model","choices":[{"message":{"content":"answer"}}]}`)})
	}
	body := []byte(`{"model":"auto","messages":[{"role":"system","content":"private system policy"},{"role":"user","content":"` + strings.Repeat("analyze this carefully ", 12) + `"}]}`)
	rpcRaw, _ := json.Marshal(rpcExecutorRequest{Model: "auto", Format: "openai", SourceFormat: "openai", OriginalRequest: body})
	if _, err := executeNonStream(rpcRaw); err != nil {
		t.Fatalf("executeNonStream() error = %v", err)
	}
	event := readTrainingEvent(t, directory)
	if event.Decision.ClassifierModel != "classifier-model" || event.Decision.Source != "classifier" {
		t.Fatalf("classifier decision = %#v", event.Decision)
	}
	var savedClassifierRequest map[string]any
	if err := json.Unmarshal(event.Decision.ClassifierRequest, &savedClassifierRequest); err != nil {
		t.Fatalf("classifier request JSON error = %v", err)
	}
	messages := savedClassifierRequest["messages"].([]any)
	systemMessage := messages[0].(map[string]any)["content"].(string)
	userMessage := messages[1].(map[string]any)["content"].(string)
	if systemMessage != classifierSystemPrompt || !strings.Contains(userMessage, "private system policy") {
		t.Fatalf("classifier request = %#v", savedClassifierRequest)
	}
	if !strings.Contains(string(event.Decision.ClassifierResponse), "analysis") {
		t.Fatalf("classifier response = %s", event.Decision.ClassifierResponse)
	}
}

func TestVisionCapabilityAdjustmentAndNoVisionError(t *testing.T) {
	cfg := readyTestConfig(t.TempDir())
	setTestConfig(t, cfg)
	previousInvoke := invokeHost
	defer func() { invokeHost = previousInvoke }()
	calls := 0
	invokeHost = func(method string, payload any) (json.RawMessage, error) {
		calls++
		if calls == 1 {
			return mustHostResult(hostModelExecutionResponse{StatusCode: 200, Body: []byte(`{"choices":[{"message":{"content":"{\"tier\":\"simple\",\"confidence\":0.9}"}}]}`)}), nil
		}
		request := payload.(hostModelExecutionRequest)
		if request.Model != "standard-model" {
			return nil, fmt.Errorf("vision worker = %q, want standard-model", request.Model)
		}
		return marshalHostResult(hostModelExecutionResponse{StatusCode: 200, Body: []byte(`{"model":"standard-model","choices":[]}`)})
	}
	body := []byte(`{"model":"auto","messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`)
	rpcRaw, _ := json.Marshal(rpcExecutorRequest{Model: "auto", Format: "openai", SourceFormat: "openai", OriginalRequest: body})
	if _, err := executeNonStream(rpcRaw); err != nil {
		t.Fatalf("vision execute error = %v", err)
	}

	noVision := cfg
	noVision.StandardSupportsVision = false
	noVision.ComplexSupportsVision = false
	setTestConfig(t, noVision)
	calls = 0
	if _, err := executeNonStream(rpcRaw); err == nil || !strings.Contains(err.Error(), "vision-capable") {
		t.Fatalf("no-vision error = %v", err)
	}
	if calls != 0 {
		t.Fatalf("host callbacks = %d, want 0 before no-vision failure", calls)
	}
}

func marshalHostResult(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	return raw, err
}

func mustHostResult(value any) json.RawMessage {
	raw, err := marshalHostResult(value)
	if err != nil {
		panic(err)
	}
	return raw
}

func decodeExecutorEnvelope(t *testing.T, raw []byte) executorResponse {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if !env.OK {
		t.Fatalf("envelope error = %#v", env.Error)
	}
	var response executorResponse
	if err := json.Unmarshal(env.Result, &response); err != nil {
		t.Fatalf("decode executor response: %v", err)
	}
	return response
}

func readTrainingEvent(t *testing.T, directory string) training.Event {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(directory, "events-*.jsonl"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("event files = %#v, %v", paths, err)
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	var event training.Event
	if err = json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &event); err != nil {
		t.Fatalf("Unmarshal event error = %v\n%s", err, raw)
	}
	return event
}
