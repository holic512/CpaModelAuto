/*
@file rpc_types.go
@project CpaModelAuto
@module CPA RPC contracts
@description Mirrors the CLIProxyAPI v7 C ABI v1 and RPC schema v2 request, response, stream, registration, and host callback JSON shapes used by this standalone plugin.
@logic Keep ABI-facing structures dependency-free while preserving the exact field casing and snake-case tags expected by CPA and its host model callback bridge.
@dependencies CLIProxyAPI v7 sdk/pluginapi schema snapshot
@index_tags rpc, abi, schema, executor, model-provider, host-callback
@author holic512
*/
package main

import (
	"encoding/json"
	"net/http"
	"net/url"
)

const (
	abiVersion    uint32 = 1
	schemaVersion uint32 = 2
	pluginID             = "model-auto-router"
	pluginVersion        = "0.1.2"

	methodPluginRegister         = "plugin.register"
	methodPluginReconfigure      = "plugin.reconfigure"
	methodModelStatic            = "model.static"
	methodModelForAuth           = "model.for_auth"
	methodModelRoute             = "model.route"
	methodExecutorIdentifier     = "executor.identifier"
	methodExecutorExecute        = "executor.execute"
	methodExecutorExecuteStream  = "executor.execute_stream"
	methodExecutorCountTokens    = "executor.count_tokens"
	methodExecutorHTTPRequest    = "executor.http_request"
	methodHostModelExecute       = "host.model.execute"
	methodHostModelExecuteStream = "host.model.execute_stream"
	methodHostModelStreamRead    = "host.model.stream_read"
	methodHostModelStreamClose   = "host.model.stream_close"
	methodHostStreamEmit         = "host.stream.emit"
	methodHostStreamClose        = "host.stream.close"
	methodHostLog                = "host.log"
)

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *envelopeError  `json:"error,omitempty"`
}

type envelopeError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Retryable  bool   `json:"retryable,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

type lifecycleRequest struct {
	ConfigYAML []byte `json:"config_yaml"`
}

type pluginRegistration struct {
	SchemaVersion uint32                   `json:"schema_version"`
	Metadata      pluginMetadata           `json:"metadata"`
	Capabilities  registrationCapabilities `json:"capabilities"`
}

type pluginMetadata struct {
	Name             string
	Version          string
	Author           string
	GitHubRepository string
	Logo             string
	ConfigFields     []configField
}

type configField struct {
	Name        string
	Type        string
	EnumValues  []string
	Description string
}

type registrationCapabilities struct {
	ModelProvider         bool     `json:"model_provider"`
	ModelRouter           bool     `json:"model_router"`
	Executor              bool     `json:"executor"`
	ExecutorModelScope    string   `json:"executor_model_scope"`
	ExecutorInputFormats  []string `json:"executor_input_formats"`
	ExecutorOutputFormats []string `json:"executor_output_formats"`
}

type modelResponse struct {
	Provider string
	Models   []modelInfo
}

type modelInfo struct {
	ID                         string
	Object                     string
	OwnedBy                    string
	Type                       string
	DisplayName                string
	Description                string
	SupportedGenerationMethods []string
	SupportedInputModalities   []string
	SupportedOutputModalities  []string
	UserDefined                bool
}

type rpcModelRouteRequest struct {
	SourceFormat       string
	RequestedModel     string
	Stream             bool
	Headers            http.Header
	Query              url.Values
	Body               []byte
	Metadata           map[string]any
	AvailableProviders []string
	HostCallbackID     string `json:"host_callback_id,omitempty"`
}

type modelRouteResponse struct {
	Handled     bool
	TargetKind  string
	Target      string
	TargetModel string
	Reason      string
}

type rpcExecutorRequest struct {
	AuthID          string
	AuthProvider    string
	Model           string
	Format          string
	Stream          bool
	Alt             string
	Headers         http.Header
	Query           url.Values
	OriginalRequest []byte
	SourceFormat    string
	Payload         []byte
	Metadata        map[string]any
	StorageJSON     []byte
	AuthMetadata    map[string]any
	AuthAttributes  map[string]string
	StreamID        string `json:"stream_id,omitempty"`
	HostCallbackID  string `json:"host_callback_id,omitempty"`
}

type executorResponse struct {
	Payload  []byte
	Headers  http.Header
	Metadata map[string]any
}

type hostModelExecutionRequest struct {
	EntryProtocol  string      `json:"entry_protocol"`
	ExitProtocol   string      `json:"exit_protocol"`
	Model          string      `json:"model"`
	Stream         bool        `json:"stream"`
	Body           []byte      `json:"body"`
	Headers        http.Header `json:"headers"`
	Query          url.Values  `json:"query"`
	Alt            string      `json:"alt"`
	HostCallbackID string      `json:"host_callback_id,omitempty"`
}

type hostModelExecutionResponse struct {
	StatusCode int         `json:"status_code"`
	Headers    http.Header `json:"headers"`
	Body       []byte      `json:"body"`
}

type hostModelStreamResponse struct {
	StatusCode int         `json:"status_code"`
	Headers    http.Header `json:"headers"`
	StreamID   string      `json:"stream_id"`
}

type hostModelStreamReadRequest struct {
	StreamID string `json:"stream_id"`
}

type hostModelStreamReadResponse struct {
	Payload []byte `json:"payload"`
	Error   string `json:"error"`
	Done    bool   `json:"done"`
}

type hostModelStreamCloseRequest struct {
	StreamID string `json:"stream_id"`
}

type hostStreamEmitRequest struct {
	StreamID string `json:"stream_id"`
	Payload  []byte `json:"payload,omitempty"`
	Error    string `json:"error,omitempty"`
}

type hostStreamCloseRequest struct {
	StreamID string `json:"stream_id"`
	Error    string `json:"error,omitempty"`
}

type hostLogRequest struct {
	HostCallbackID string         `json:"host_callback_id,omitempty"`
	Level          string         `json:"level,omitempty"`
	Message        string         `json:"message,omitempty"`
	Fields         map[string]any `json:"fields,omitempty"`
}
