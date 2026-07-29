/*
@file request_helpers.go
@project CpaModelAuto
@module Nested request preparation
@description Provides request identity, protocol normalization, model rewriting, credential stripping, response usage extraction, and safe byte cloning.
@logic Select the original OpenAI body, rewrite only model and stream fields, remove inbound authentication material before host callbacks, and extract the latest usage object from JSON or SSE payloads.
@dependencies OpenAI-compatible JSON and SSE payloads, net/http
@index_tags request, headers, model-rewrite, usage, sse, uuid
@author holic512
*/
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

var fallbackRequestCounter atomic.Uint64

func newRequestID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err == nil {
		raw[6] = (raw[6] & 0x0f) | 0x40
		raw[8] = (raw[8] & 0x3f) | 0x80
		encoded := hex.EncodeToString(raw[:])
		return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:32]
	}
	return fmt.Sprintf("fallback-%d-%d", time.Now().UnixNano(), fallbackRequestCounter.Add(1))
}

func executorProtocol(req rpcExecutorRequest) string {
	for _, candidate := range []string{req.SourceFormat, req.Format} {
		candidate = strings.ToLower(strings.TrimSpace(candidate))
		if candidate == "openai" || candidate == "openai-response" {
			return candidate
		}
	}
	return ""
}

func originalBody(req rpcExecutorRequest) []byte {
	if len(req.OriginalRequest) > 0 {
		return bytes.Clone(req.OriginalRequest)
	}
	return bytes.Clone(req.Payload)
}

func rewriteOpenAIRequest(raw []byte, model string, stream bool) ([]byte, error) {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("decode OpenAI request for execution: %w", err)
	}
	if body == nil {
		return nil, fmt.Errorf("OpenAI request body must be a JSON object")
	}
	body["model"] = model
	body["stream"] = stream
	out, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode OpenAI request for execution: %w", err)
	}
	return out, nil
}

func rewriteOutputModel(raw []byte, model string) []byte {
	if len(raw) == 0 || strings.TrimSpace(model) == "" {
		return bytes.Clone(raw)
	}
	if json.Valid(raw) {
		return rewriteJSONModel(raw, model)
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	changed := false
	for index, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if !bytes.HasPrefix(trimmed, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) || !json.Valid(payload) {
			continue
		}
		rewritten := rewriteJSONModel(payload, model)
		if bytes.Equal(rewritten, payload) {
			continue
		}
		ending := []byte(nil)
		if bytes.HasSuffix(line, []byte("\r\n")) {
			ending = []byte("\r\n")
		} else if bytes.HasSuffix(line, []byte("\n")) {
			ending = []byte("\n")
		}
		lines[index] = append(append([]byte("data: "), rewritten...), ending...)
		changed = true
	}
	if !changed {
		return bytes.Clone(raw)
	}
	return bytes.Join(lines, nil)
}

func rewriteJSONModel(raw []byte, model string) []byte {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return bytes.Clone(raw)
	}
	changed := false
	if _, exists := root["model"]; exists {
		root["model"] = model
		changed = true
	}
	if response, ok := root["response"].(map[string]any); ok {
		if _, exists := response["model"]; exists {
			response["model"] = model
			changed = true
		}
	}
	if !changed {
		return bytes.Clone(raw)
	}
	out, err := json.Marshal(root)
	if err != nil {
		return bytes.Clone(raw)
	}
	return out
}

func safeNestedHeaders(source http.Header) http.Header {
	out := cloneHeader(source)
	for key := range out {
		lower := strings.ToLower(strings.TrimSpace(key))
		if isSensitiveHeader(lower) {
			out.Del(key)
		}
	}
	return out
}

func isSensitiveHeader(lower string) bool {
	switch lower {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "api-key", "x-api-key", "x-cpa-api-key", "x-cliproxyapi-key":
		return true
	}
	return strings.Contains(lower, "api-key") || strings.Contains(lower, "apikey") || strings.Contains(lower, "access-token") || strings.HasSuffix(lower, "-token")
}

func safeNestedQuery(source url.Values) url.Values {
	out := cloneValues(source)
	for key := range out {
		lower := strings.ToLower(strings.TrimSpace(key))
		switch lower {
		case "api_key", "apikey", "key", "access_token", "token", "authorization":
			out.Del(key)
		}
	}
	return out
}

func cloneHeader(source http.Header) http.Header {
	if source == nil {
		return nil
	}
	out := make(http.Header, len(source))
	for key, values := range source {
		out[key] = append([]string(nil), values...)
	}
	return out
}

func cloneValues(source url.Values) url.Values {
	if source == nil {
		return nil
	}
	out := make(url.Values, len(source))
	for key, values := range source {
		out[key] = append([]string(nil), values...)
	}
	return out
}

func addDecisionHeaders(headers http.Header, requestID, tier, model, source string) http.Header {
	headers = cloneHeader(headers)
	if headers == nil {
		headers = make(http.Header)
	}
	headers.Set("X-CPA-Auto-Request-ID", requestID)
	headers.Set("X-CPA-Auto-Tier", tier)
	headers.Set("X-CPA-Auto-Model", model)
	headers.Set("X-CPA-Auto-Decision-Source", source)
	return headers
}

func extractUsage(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	if json.Valid(raw) {
		return usageFromJSON(raw)
	}
	var latest json.RawMessage
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) || !json.Valid(payload) {
			continue
		}
		if usage := usageFromJSON(payload); len(usage) > 0 {
			latest = usage
		}
	}
	return latest
}

func usageFromJSON(raw []byte) json.RawMessage {
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil
	}
	usage := findUsage(decoded)
	if usage == nil {
		return nil
	}
	out, err := json.Marshal(usage)
	if err != nil {
		return nil
	}
	return out
}

func findUsage(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		if usage, ok := typed["usage"]; ok && usage != nil {
			return usage
		}
		for _, key := range []string{"response", "result", "data"} {
			if child, ok := typed[key]; ok {
				if usage := findUsage(child); usage != nil {
					return usage
				}
			}
		}
		for _, child := range typed {
			if usage := findUsage(child); usage != nil {
				return usage
			}
		}
	case []any:
		for index := len(typed) - 1; index >= 0; index-- {
			if usage := findUsage(typed[index]); usage != nil {
				return usage
			}
		}
	}
	return nil
}

func statusFromError(err error, fallback int) int {
	if err == nil {
		return fallback
	}
	if provider, ok := err.(interface{ StatusCode() int }); ok && provider.StatusCode() > 0 {
		return provider.StatusCode()
	}
	return fallback
}
