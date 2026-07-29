/*
@file host.go
@project CpaModelAuto
@module Host callback bridge
@description Wraps CLIProxyAPI host callbacks for nested model execution, stream forwarding, and structured logging.
@logic Marshal callback requests, decode envelopes, preserve plugin HTTP status, and keep callback transport testable.
@dependencies CLIProxyAPI host callback methods, nativeHostRaw
@index_tags host-callback, model-execution, stream, logging
@author holic512
*/
package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

type rpcError struct {
	message string
	status  int
}

func (e rpcError) Error() string   { return e.message }
func (e rpcError) StatusCode() int { return e.status }

var invokeHost = callHostNative

func callHostNative(method string, payload any) (json.RawMessage, error) {
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal host callback %s: %w", method, err)
	}
	rawResponse, callCode := nativeHostRaw(method, rawPayload)
	if len(rawResponse) == 0 {
		return nil, fmt.Errorf("host callback %s returned no response, code=%d", method, callCode)
	}
	var env envelope
	if err = json.Unmarshal(rawResponse, &env); err != nil {
		return nil, fmt.Errorf("decode host callback %s: %w", method, err)
	}
	if !env.OK {
		message := "host callback failed"
		status := 0
		if env.Error != nil {
			if strings.TrimSpace(env.Error.Message) != "" {
				message = env.Error.Message
			}
			status = env.Error.HTTPStatus
		}
		return nil, rpcError{message: message, status: status}
	}
	if callCode != 0 {
		return nil, fmt.Errorf("host callback %s returned code=%d", method, callCode)
	}
	return env.Result, nil
}

func logHost(callbackID, level, message string, fields map[string]any) {
	_, _ = invokeHost(methodHostLog, hostLogRequest{
		HostCallbackID: callbackID,
		Level:          level,
		Message:        message,
		Fields:         fields,
	})
}
