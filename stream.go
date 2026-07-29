/*
@file stream.go
@project CpaModelAuto
@module Streaming execution bridge
@description Starts the selected worker stream through CPA, relays SSE chunks to the plugin-owned stream, captures TTFT and usage, and writes one terminal training event.
@logic Complete routing and upstream bootstrap synchronously, then read the nested host stream in a background goroutine, emit rewritten chunks, explicitly close both streams, and persist success or failure exactly once.
@dependencies executor routing context, CPA host.model and host.stream callbacks
@index_tags streaming, sse, host-callback, ttft, training
@author holic512
*/
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cpa-model-auto/internal/training"
)

func executeStream(raw []byte) ([]byte, error) {
	var request rpcExecutorRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		return nil, fmt.Errorf("decode streaming executor request: %w", err)
	}
	outputStreamID := strings.TrimSpace(request.StreamID)
	if outputStreamID == "" {
		return errorEnvelope("executor_error", "stream_id is required for executor.execute_stream", http.StatusBadRequest), nil
	}
	execution, err := prepareRoutingExecution(request, true)
	if err != nil {
		if execution != nil {
			execution.finishFailure(err, statusFromError(err, http.StatusBadRequest))
		}
		return nil, err
	}
	result, err := invokeHost(methodHostModelExecuteStream, execution.hostRequest(true))
	if err != nil {
		execution.finishFailure(err, statusFromError(err, http.StatusBadGateway))
		return nil, err
	}
	var upstream hostModelStreamResponse
	if err = json.Unmarshal(result, &upstream); err != nil {
		err = fmt.Errorf("decode worker stream response: %w", err)
		execution.finishFailure(err, http.StatusBadGateway)
		return nil, err
	}
	if upstream.StatusCode == 0 {
		upstream.StatusCode = http.StatusOK
	}
	if strings.TrimSpace(upstream.StreamID) == "" {
		err = rpcError{message: "host.model.execute_stream returned an empty stream_id", status: http.StatusBadGateway}
		execution.finishFailure(err, http.StatusBadGateway)
		return nil, err
	}
	headers := cloneHeader(upstream.Headers)
	if headers == nil {
		headers = make(http.Header)
	}
	if headers.Get("Content-Type") == "" {
		headers.Set("Content-Type", "text/event-stream")
	}
	if execution.Config.EmitDecisionHeaders {
		headers = addDecisionHeaders(headers, execution.RequestID, string(execution.SelectedTier), execution.SelectedModel, execution.Event.Decision.Source)
	}
	go relayWorkerStream(execution, upstream, outputStreamID)
	return okEnvelope(map[string]any{"headers": headers})
}

func relayWorkerStream(execution *routingExecution, upstream hostModelStreamResponse, outputStreamID string) {
	if execution == nil {
		closePluginStream(outputStreamID, "stream execution context is unavailable")
		return
	}
	var combined bytes.Buffer
	var streamErr error
	success := false
	firstPayload := true
	defer func() {
		if recovered := recover(); recovered != nil {
			streamErr = fmt.Errorf("stream relay panic: %v", recovered)
		}
		if _, err := invokeHost(methodHostModelStreamClose, hostModelStreamCloseRequest{StreamID: upstream.StreamID}); err != nil {
			logHost(execution.Request.HostCallbackID, "warn", "model-auto-router failed to close nested model stream", map[string]any{
				"request_id": execution.RequestID,
				"error":      err.Error(),
			})
		}
		execution.Event.Execution.Success = success && streamErr == nil
		execution.Event.Execution.StatusCode = upstream.StatusCode
		execution.Event.Execution.LatencyMS = time.Since(execution.StartedAt).Milliseconds()
		execution.Event.Execution.RawResponse = training.RawJSON(combined.Bytes())
		if streamErr != nil {
			execution.Event.Execution.Error = streamErr.Error()
		}
		execution.persist()
		closeError := ""
		if streamErr != nil {
			closeError = streamErr.Error()
		}
		closePluginStream(outputStreamID, closeError)
	}()

	for {
		result, err := invokeHost(methodHostModelStreamRead, hostModelStreamReadRequest{StreamID: upstream.StreamID})
		if err != nil {
			streamErr = fmt.Errorf("read worker stream: %w", err)
			return
		}
		var chunk hostModelStreamReadResponse
		if err = json.Unmarshal(result, &chunk); err != nil {
			streamErr = fmt.Errorf("decode worker stream chunk: %w", err)
			return
		}
		if len(chunk.Payload) > 0 {
			payload := rewriteOutputModel(chunk.Payload, execution.SelectedModel)
			if firstPayload {
				execution.Event.Execution.TTFTMS = time.Since(execution.StartedAt).Milliseconds()
				firstPayload = false
			}
			execution.Event.Execution.StreamChunks = append(execution.Event.Execution.StreamChunks, string(payload))
			_, _ = combined.Write(payload)
			if usage := extractUsage(payload); len(usage) > 0 {
				execution.Event.Execution.Usage = usage
			}
			if _, err = invokeHost(methodHostStreamEmit, hostStreamEmitRequest{StreamID: outputStreamID, Payload: payload}); err != nil {
				streamErr = fmt.Errorf("emit plugin stream chunk: %w", err)
				return
			}
		}
		if strings.TrimSpace(chunk.Error) != "" {
			streamErr = rpcError{message: chunk.Error, status: upstream.StatusCode}
			return
		}
		if chunk.Done {
			success = true
			return
		}
	}
}

func closePluginStream(streamID, message string) {
	_, _ = invokeHost(methodHostStreamClose, hostStreamCloseRequest{StreamID: streamID, Error: message})
}
