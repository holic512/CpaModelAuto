/*
@file training_request.go
@project CpaModelAuto
@module Training request capture
@description Produces the request JSON stored in training events while optionally replacing image URLs and inline image bodies.
@logic Preserve the exact valid JSON bytes when images are enabled; otherwise decode a copy, replace image-bearing values, and serialize a valid normalized request.
@dependencies encoding/json
@index_tags training, raw-request, images, json
@author holic512
*/
package modelauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

func TrainingRequest(raw []byte, includeImages bool) (json.RawMessage, error) {
	if !json.Valid(raw) {
		return nil, fmt.Errorf("training request is not valid JSON")
	}
	if includeImages {
		return bytes.Clone(raw), nil
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("decode training request: %w", err)
	}
	scrubTrainingImages(decoded)
	out, err := json.Marshal(decoded)
	if err != nil {
		return nil, fmt.Errorf("encode training request: %w", err)
	}
	return out, nil
}

func scrubTrainingImages(value any) {
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			scrubTrainingImages(item)
		}
	case map[string]any:
		partType := strings.ToLower(stringValue(typed["type"]))
		if partType == "image_url" || partType == "input_image" || partType == "output_image" || partType == "image" {
			for key := range typed {
				if key != "type" && key != "detail" {
					typed[key] = "<image omitted from training record>"
				}
			}
			return
		}
		for key, item := range typed {
			lowerKey := strings.ToLower(key)
			if lowerKey == "image_url" || lowerKey == "file_data" || lowerKey == "image_data" {
				typed[key] = "<image omitted from training record>"
				continue
			}
			scrubTrainingImages(item)
		}
	}
}
