package agentapi

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
)

const maxOutputTokens = 32_000
const maxMessages = 512

type chatRequest struct {
	chargeConversion func(int64) bool
	finishStream     func()
	fields           map[string]json.RawMessage
	model            string
	output           int
	stream           bool
	custom           map[string]bool
}

// Forward extensions by default. Protect router control fields, including
// variants that case-insensitive downstream JSON decoders would also match.
func reservedField(name string) bool {
	lower := strings.ToLower(name)
	switch lower {
	case "model", "messages", "stream", "stream_options", "max_tokens", "max_completion_tokens", "n":
		return name != lower
	case "provider", "providers", "route", "routing", "proxy", "base_url", "baseurl", "api_base",
		"api_key", "apikey", "authorization", "headers", "extra_headers", "extraheaders":
		return true
	}
	return false
}

func decodeObject(data []byte) (map[string]json.RawMessage, bool) {
	d := json.NewDecoder(bytes.NewReader(data))
	if first, e := d.Token(); e != nil || first != json.Delim('{') {
		return nil, false
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return nil, false
		}
		name, ok := k.(string)
		if !ok || fields[name] != nil || reservedField(name) {
			return nil, false
		}
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			return nil, false
		}
		fields[name] = raw
	}
	if end, e := d.Token(); e != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil, false
	}
	return fields, true
}

func arrayDecoder(raw json.RawMessage) *json.Decoder {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('[') {
		return nil
	}
	return d
}

func joinedText(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '[' {
		return "", false
	}
	parts := arrayDecoder(raw)
	if parts == nil || !parts.More() {
		return "", false
	}
	var b strings.Builder
	for parts.More() {
		var part map[string]json.RawMessage
		if parts.Decode(&part) != nil {
			return "", false
		}
		kind, ok := getString(part, "type", true)
		if !ok || kind != "text" || len(part) != 2 {
			return "", false
		}
		text, ok := getString(part, "text", true)
		if !ok {
			return "", false
		}
		b.WriteString(text)
	}
	return b.String(), true
}

func payload(data []byte) *chatRequest {
	fields, ok := decodeObject(data)
	if !ok {
		return nil
	}
	var model string
	items := arrayDecoder(fields["messages"])
	if json.Unmarshal(fields["model"], &model) != nil || model == "" || items == nil || !items.More() {
		return nil
	}
	changed := false
	var messages []map[string]json.RawMessage
	for items.More() {
		var m map[string]json.RawMessage
		if len(messages) >= maxMessages || items.Decode(&m) != nil {
			return nil
		}
		messages = append(messages, m)
		role, _ := getString(m, "role", true)
		switch role {
		case "system", "user", "developer", "assistant", "tool":
		default:
			return nil
		}
		if text, ok := joinedText(m["content"]); ok {
			m["content"], _ = json.Marshal(text)
			changed = true
		}
	}
	if changed {
		fields["messages"], _ = json.Marshal(messages)
	}
	if n := fields["n"]; n != nil && string(n) != "1" {
		return nil
	}
	max := fields["max_tokens"]
	if v := fields["max_completion_tokens"]; v != nil {
		if max != nil {
			return nil
		}
		max = v
	}
	if max == nil {
		max = json.RawMessage("512")
		fields["max_tokens"] = max
	}
	var output int
	if json.Unmarshal(max, &output) != nil || output < 1 || output > maxOutputTokens {
		return nil
	}
	var stream bool
	if v := fields["stream"]; v != nil && json.Unmarshal(v, &stream) != nil {
		return nil
	}
	if stream {
		// Preserve client stream extensions while requesting the usage event.
		var options map[string]json.RawMessage
		if raw := fields["stream_options"]; raw != nil && json.Unmarshal(raw, &options) != nil {
			return nil
		}
		if options == nil {
			options = make(map[string]json.RawMessage)
		}
		options["include_usage"] = json.RawMessage("true")
		fields["stream_options"], _ = json.Marshal(options)
	}
	return &chatRequest{fields: fields, model: model, output: output, stream: stream}
}
