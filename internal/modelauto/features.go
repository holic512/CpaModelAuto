/*
@file features.go
@project CpaModelAuto
@module Request feature extraction
@description Parses OpenAI Chat and Responses payloads for routing features and builds the bounded classifier input.
@logic Collect all relevant text and structural signals, count image/tool usage, estimate tokens, remove online image bodies, and truncate only the classifier copy.
@dependencies github.com/tiktoken-go/tokenizer, OpenAI-compatible JSON request schemas
@index_tags features, chat-completions, responses, images, tokenizer, classifier-input
@author holic512
*/
package modelauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/tiktoken-go/tokenizer"
)

type Features struct {
	CharacterCount  int      `json:"character_count"`
	EstimatedTokens int      `json:"estimated_tokens"`
	MessageCount    int      `json:"message_count"`
	ToolCount       int      `json:"tool_count"`
	ImageCount      int      `json:"image_count"`
	CodeBlockCount  int      `json:"code_block_count"`
	MatchedKeywords []string `json:"matched_keywords"`
	Text            string   `json:"-"`
}

type featureCollector struct {
	segments     []string
	messageCount int
	toolCount    int
	imageCount   int
}

var (
	tokenizerOnce sync.Once
	tokenCodec    tokenizer.Codec
	tokenizerErr  error
)

func AnalyzeRequest(raw []byte, simpleKeywords, complexKeywords []string) (Features, error) {
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return Features{}, fmt.Errorf("decode OpenAI request: %w", err)
	}
	collector := &featureCollector{}
	collector.collectRoot(root)
	text := strings.TrimSpace(strings.Join(collector.segments, "\n"))
	features := Features{
		CharacterCount:  utf8.RuneCountInString(text),
		EstimatedTokens: estimateTokens(text),
		MessageCount:    collector.messageCount,
		ToolCount:       collector.toolCount,
		ImageCount:      collector.imageCount,
		CodeBlockCount:  strings.Count(text, "```") / 2,
		Text:            text,
	}
	features.MatchedKeywords = matchKeywords(text, simpleKeywords, complexKeywords)
	return features, nil
}

func (c *featureCollector) collectRoot(root any) {
	object, ok := root.(map[string]any)
	if !ok {
		c.collectContent(root)
		return
	}
	c.addString(object["instructions"])
	if messages, ok := object["messages"].([]any); ok {
		for _, rawMessage := range messages {
			message, okMessage := rawMessage.(map[string]any)
			if !okMessage {
				continue
			}
			c.messageCount++
			c.addString(message["role"])
			c.addString(message["name"])
			c.collectContent(message["content"])
			c.collectContent(message["tool_calls"])
			c.collectContent(message["function_call"])
		}
	}
	if input, ok := object["input"]; ok {
		c.collectResponsesInput(input)
	}
	if prompt, ok := object["prompt"]; ok {
		c.collectContent(prompt)
	}
	if tools, ok := object["tools"].([]any); ok {
		c.toolCount += len(tools)
		c.appendJSON(tools)
	}
	if functions, ok := object["functions"].([]any); ok {
		c.toolCount += len(functions)
		c.appendJSON(functions)
	}
	c.collectImages(root)
}

func (c *featureCollector) collectResponsesInput(input any) {
	switch value := input.(type) {
	case string:
		c.messageCount++
		c.addText(value)
	case []any:
		for _, item := range value {
			object, ok := item.(map[string]any)
			if !ok {
				c.collectContent(item)
				continue
			}
			itemType := stringValue(object["type"])
			if itemType == "message" || object["role"] != nil {
				c.messageCount++
			}
			c.addString(object["role"])
			c.addString(object["name"])
			c.collectContent(object["content"])
			c.collectContent(object["arguments"])
			c.collectContent(object["output"])
		}
	default:
		c.collectContent(value)
	}
}

func (c *featureCollector) collectContent(value any) {
	switch typed := value.(type) {
	case nil:
		return
	case string:
		c.addText(typed)
	case []any:
		for _, item := range typed {
			c.collectContent(item)
		}
	case map[string]any:
		partType := strings.ToLower(stringValue(typed["type"]))
		switch partType {
		case "image_url", "input_image", "output_image", "image":
			return
		}
		for _, key := range []string{"text", "input_text", "output_text", "refusal", "arguments", "output", "name"} {
			if raw, exists := typed[key]; exists {
				c.collectContent(raw)
			}
		}
	}
}

func (c *featureCollector) collectImages(value any) {
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			c.collectImages(item)
		}
	case map[string]any:
		partType := strings.ToLower(stringValue(typed["type"]))
		if partType == "image_url" || partType == "input_image" || partType == "output_image" || partType == "image" {
			c.imageCount++
			return
		}
		for key, item := range typed {
			lowerKey := strings.ToLower(key)
			if lowerKey == "image_url" && partType == "" {
				c.imageCount++
				continue
			}
			c.collectImages(item)
		}
	}
}

func (c *featureCollector) appendJSON(value any) {
	raw, err := json.Marshal(value)
	if err == nil {
		c.addText(string(raw))
	}
}

func (c *featureCollector) addString(value any) {
	if text, ok := value.(string); ok {
		c.addText(text)
	}
}

func (c *featureCollector) addText(text string) {
	text = strings.TrimSpace(text)
	if text != "" {
		c.segments = append(c.segments, text)
	}
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func estimateTokens(text string) int {
	if text == "" {
		return 0
	}
	tokenizerOnce.Do(func() {
		tokenCodec, tokenizerErr = tokenizer.Get(tokenizer.O200kBase)
	})
	if tokenizerErr == nil && tokenCodec != nil {
		count, err := tokenCodec.Count(text)
		if err == nil {
			return count
		}
	}
	runes := utf8.RuneCountInString(text)
	return (runes + 2) / 3
}

func matchKeywords(text string, simpleKeywords, complexKeywords []string) []string {
	lower := strings.ToLower(text)
	out := make([]string, 0)
	seen := make(map[string]struct{})
	for _, keyword := range append(append([]string(nil), complexKeywords...), simpleKeywords...) {
		needle := strings.ToLower(strings.TrimSpace(keyword))
		if needle == "" || !strings.Contains(lower, needle) {
			continue
		}
		if _, ok := seen[needle]; ok {
			continue
		}
		seen[needle] = struct{}{}
		out = append(out, keyword)
	}
	return out
}

func HasKeyword(text string, keywords []string) bool {
	lower := strings.ToLower(text)
	for _, keyword := range keywords {
		keyword = strings.ToLower(strings.TrimSpace(keyword))
		if keyword != "" && strings.Contains(lower, keyword) {
			return true
		}
	}
	return false
}

func BuildClassifierInput(protocol string, raw []byte, features Features, maxChars int) (string, error) {
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return "", fmt.Errorf("decode classifier input: %w", err)
	}
	scrubClassifierImages(decoded)
	requestJSON, err := json.Marshal(decoded)
	if err != nil {
		return "", fmt.Errorf("encode classifier input: %w", err)
	}
	requestJSON = bytes.TrimSpace(requestJSON)
	requestText := truncateRunes(string(requestJSON), maxChars)
	payload := map[string]any{
		"protocol": protocol,
		"features": map[string]any{
			"character_count":  features.CharacterCount,
			"estimated_tokens": features.EstimatedTokens,
			"message_count":    features.MessageCount,
			"tool_count":       features.ToolCount,
			"image_count":      features.ImageCount,
			"code_block_count": features.CodeBlockCount,
		},
		"request_json": requestText,
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode classifier prompt: %w", err)
	}
	return string(out), nil
}

func scrubClassifierImages(value any) {
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			scrubClassifierImages(item)
		}
	case map[string]any:
		partType := strings.ToLower(stringValue(typed["type"]))
		if partType == "image_url" || partType == "input_image" || partType == "output_image" || partType == "image" {
			for key := range typed {
				if key != "type" && key != "detail" {
					typed[key] = "<image omitted from online classifier>"
				}
			}
			return
		}
		for key, item := range typed {
			lowerKey := strings.ToLower(key)
			if lowerKey == "image_url" || lowerKey == "file_data" || lowerKey == "image_data" {
				typed[key] = "<image omitted from online classifier>"
				continue
			}
			scrubClassifierImages(item)
		}
	}
}

func truncateRunes(text string, max int) string {
	if max <= 0 || utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	return string(runes[:max]) + "…<truncated>"
}
