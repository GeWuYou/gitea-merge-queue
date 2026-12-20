package domain

import (
	"encoding/json"
	"strings"
)

// LocalizedText pairs a stable message key with string interpolation parameters.
// Existing English string fields remain untouched so CLI and MCP consumers stay English-first.
type LocalizedText struct {
	Key    string            `json:"key,omitempty"`
	Params map[string]string `json:"params,omitempty"`
}

// NewLocalizedText constructs a LocalizedText, omitting empty parameter maps.
func NewLocalizedText(key string, params map[string]string) LocalizedText {
	if strings.TrimSpace(key) == "" {
		return LocalizedText{}
	}
	if len(params) == 0 {
		return LocalizedText{Key: key}
	}
	cp := make(map[string]string, len(params))
	for k, v := range params {
		cp[k] = v
	}
	return LocalizedText{Key: key, Params: cp}
}

// EncodeMessageParamsJSON serializes optional localization parameters to JSON (empty string when nil/empty).
func EncodeMessageParamsJSON(params map[string]string) string {
	if len(params) == 0 {
		return ""
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return ""
	}
	return string(raw)
}

// DecodeMessageParamsJSON deserializes optional localization parameters from JSON (nil when empty/invalid).
func DecodeMessageParamsJSON(raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// CloneMessageParams returns a shallow copy of params, or nil when empty.
func CloneMessageParams(params map[string]string) map[string]string {
	if len(params) == 0 {
		return nil
	}
	out := make(map[string]string, len(params))
	for k, v := range params {
		out[k] = v
	}
	return out
}
