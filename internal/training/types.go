/*
@file types.go
@project CpaModelAuto
@module Training event schema
@description Defines the versioned JSONL event contract for raw requests, routing decisions, classifier artifacts, execution metrics, and pseudo-labels.
@logic Keep protocol evidence and terminal execution data in one self-contained record that can be exported without joining external state.
@dependencies encoding/json, time
@index_tags training, schema, jsonl, metrics, pseudo-label
@author holic512
*/
package training

import (
	"encoding/json"
	"time"
)

type Event struct {
	SchemaVersion   int             `json:"schema_version"`
	RequestID       string          `json:"request_id"`
	CreatedAt       time.Time       `json:"created_at"`
	Protocol        string          `json:"protocol"`
	RawRequest      json.RawMessage `json:"raw_request"`
	Features        Features        `json:"features"`
	Decision        Decision        `json:"decision"`
	Execution       Execution       `json:"execution"`
	TrainingLabel   TrainingLabel   `json:"training_label"`
	RecordTruncated bool            `json:"record_truncated,omitempty"`
}

type Features struct {
	CharacterCount  int      `json:"character_count"`
	EstimatedTokens int      `json:"estimated_tokens"`
	MessageCount    int      `json:"message_count"`
	ToolCount       int      `json:"tool_count"`
	ImageCount      int      `json:"image_count"`
	CodeBlockCount  int      `json:"code_block_count,omitempty"`
	MatchedKeywords []string `json:"matched_keywords"`
}

type Decision struct {
	Source              string          `json:"source"`
	ClassifierModel     string          `json:"classifier_model,omitempty"`
	ClassifierRequest   json.RawMessage `json:"classifier_request,omitempty"`
	ClassifierResponse  json.RawMessage `json:"classifier_response,omitempty"`
	ClassifierLatencyMS int64           `json:"classifier_latency_ms,omitempty"`
	Tier                string          `json:"tier"`
	Confidence          float64         `json:"confidence"`
	Reason              string          `json:"reason,omitempty"`
	SelectedModel       string          `json:"selected_model"`
}

type Execution struct {
	Success       bool            `json:"success"`
	StatusCode    int             `json:"status_code"`
	LatencyMS     int64           `json:"latency_ms"`
	TTFTMS        int64           `json:"ttft_ms"`
	Usage         json.RawMessage `json:"usage,omitempty"`
	RawResponse   json.RawMessage `json:"raw_response,omitempty"`
	StreamChunks  []string        `json:"stream_chunks,omitempty"`
	Error         string          `json:"error,omitempty"`
	BodyTruncated bool            `json:"body_truncated,omitempty"`
}

type TrainingLabel struct {
	Tier   string `json:"tier"`
	Source string `json:"source"`
}

func NewEvent(requestID, protocol string, createdAt time.Time) Event {
	return Event{
		SchemaVersion: 1,
		RequestID:     requestID,
		Protocol:      protocol,
		CreatedAt:     createdAt,
	}
}
