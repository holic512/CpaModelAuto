package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExecuteStreamRelaysCollectsAndCloses(t *testing.T) {
	directory := t.TempDir()
	cfg := readyTestConfig(directory)
	cfg.TrainingEnabled = true
	setTestConfig(t, cfg)

	previousInvoke := invokeHost
	defer func() { invokeHost = previousInvoke }()
	var mu sync.Mutex
	reads := 0
	emitted := make([]string, 0)
	nestedClosed := false
	closed := make(chan string, 1)
	invokeHost = func(method string, payload any) (json.RawMessage, error) {
		switch method {
		case methodHostModelExecuteStream:
			request := payload.(hostModelExecutionRequest)
			if request.Model != "simple-model" || !request.Stream {
				return nil, fmt.Errorf("stream worker request = %#v", request)
			}
			return marshalHostResult(hostModelStreamResponse{StatusCode: 200, Headers: http.Header{"Content-Type": []string{"text/event-stream"}}, StreamID: "nested-stream"})
		case methodHostModelStreamRead:
			mu.Lock()
			defer mu.Unlock()
			reads++
			switch reads {
			case 1:
				return marshalHostResult(hostModelStreamReadResponse{Payload: []byte("data: {\"id\":\"chunk-1\",\"model\":\"provider-alias\",\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n")})
			case 2:
				return marshalHostResult(hostModelStreamReadResponse{Payload: []byte("data: {\"model\":\"provider-alias\",\"choices\":[],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":1}}\n\n")})
			default:
				return marshalHostResult(hostModelStreamReadResponse{Done: true})
			}
		case methodHostStreamEmit:
			request := payload.(hostStreamEmitRequest)
			mu.Lock()
			emitted = append(emitted, string(request.Payload))
			mu.Unlock()
			return json.RawMessage(`{}`), nil
		case methodHostModelStreamClose:
			mu.Lock()
			nestedClosed = true
			mu.Unlock()
			return json.RawMessage(`{}`), nil
		case methodHostStreamClose:
			request := payload.(hostStreamCloseRequest)
			closed <- request.Error
			return json.RawMessage(`{}`), nil
		case methodHostLog:
			return json.RawMessage(`{}`), nil
		default:
			return nil, fmt.Errorf("unexpected host method %s", method)
		}
	}

	body := []byte(`{"model":"auto","messages":[{"role":"system","content":"stream policy"},{"role":"user","content":"hi"}],"stream":true}`)
	rpcRaw, _ := json.Marshal(rpcExecutorRequest{
		Model:           "auto",
		Format:          "openai",
		SourceFormat:    "openai",
		Stream:          true,
		OriginalRequest: body,
		StreamID:        "plugin-stream",
		HostCallbackID:  "callback-stream",
	})
	raw, err := executeStream(rpcRaw)
	if err != nil {
		t.Fatalf("executeStream() error = %v", err)
	}
	var env envelope
	if err = json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("stream envelope = %s, %v", raw, err)
	}
	select {
	case closeError := <-closed:
		if closeError != "" {
			t.Fatalf("plugin stream closed with error %q", closeError)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for plugin stream close")
	}
	mu.Lock()
	gotEmitted := append([]string(nil), emitted...)
	gotNestedClosed := nestedClosed
	mu.Unlock()
	if len(gotEmitted) != 2 || !gotNestedClosed {
		t.Fatalf("emitted=%#v nestedClosed=%v", gotEmitted, gotNestedClosed)
	}
	for _, chunk := range gotEmitted {
		if !strings.Contains(chunk, `"model":"simple-model"`) {
			t.Fatalf("stream chunk did not expose selected model: %s", chunk)
		}
	}
	event := readTrainingEvent(t, directory)
	if !event.Execution.Success || len(event.Execution.StreamChunks) != 2 || event.Execution.TTFTMS < 0 {
		t.Fatalf("stream event = %#v", event.Execution)
	}
	if !strings.Contains(string(event.Execution.Usage), "prompt_tokens") || !strings.Contains(string(event.RawRequest), "stream policy") {
		t.Fatalf("stream capture event = %#v", event)
	}
}
