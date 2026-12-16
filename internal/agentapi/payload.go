package agentapi

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
)

const maxOutputTokens = 32_000

type chatRequest struct {
	fields map[string]json.RawMessage
	model  string
	output int
	stream bool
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

func payload(data []byte) *chatRequest {
	d := json.NewDecoder(bytes.NewReader(data))
	if first, e := d.Token(); e != nil || first != json.Delim('{') {
		return nil
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return nil
		}
		name, ok := k.(string)
		if !ok || fields[name] != nil || reservedField(name) {
			return nil
		}
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			return nil
		}
		fields[name] = raw
	}
	if end, e := d.Token(); e != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil
	}
	var model string
	var messages []struct {
		Role string `json:"role"`
	}
	if json.Unmarshal(fields["model"], &model) != nil || model == "" || json.Unmarshal(fields["messages"], &messages) != nil || len(messages) == 0 || len(messages) > 512 {
		return nil
	}
	for _, m := range messages {
		switch m.Role {
		case "system", "user", "developer", "assistant", "tool":
		default:
			return nil
		}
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
