package agentapi

import (
	"bytes"
	"encoding/json"
	"io"
)

const maxOutputTokens = 32_000

type chatRequest struct {
	fields map[string]json.RawMessage
	model  string
	output int
	stream bool
}

// Rebuild the top-level request. Do not forward vendor routing overrides,
// caller identity, ambiguous duplicate fields or arbitrary proxy settings.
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
		if !ok || fields[name] != nil {
			return nil
		}
		switch name {
		case "model", "messages", "stream", "stream_options", "temperature", "top_p", "max_tokens", "max_completion_tokens", "tools", "tool_choice", "parallel_tool_calls", "response_format", "stop", "frequency_penalty", "presence_penalty", "seed", "n":
		default:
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
	delete(fields, "stream_options")
	if stream {
		fields["stream_options"] = json.RawMessage(`{"include_usage":true}`)
	}
	return &chatRequest{fields: fields, model: model, output: output, stream: stream}
}
