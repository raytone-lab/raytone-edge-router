package agentapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

func anthropicSystem(raw json.RawMessage) (string, bool) {
	if isNull(raw) {
		return "", true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil {
		return "", false
	}
	parts := make([]string, 0, len(blocks))
	for _, rawBlock := range blocks {
		var block struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(rawBlock, &block) != nil || block.Type != "text" {
			return "", false
		}
		parts = append(parts, block.Text)
	}
	return strings.Join(parts, "\n"), true
}

func anthropicToolResultContent(raw json.RawMessage) (string, bool) {
	if isNull(raw) {
		return "", true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil {
		return "", false
	}
	var b strings.Builder
	for _, rawBlock := range blocks {
		var block struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(rawBlock, &block) != nil || block.Type != "text" {
			return "", false
		}
		b.WriteString(block.Text)
	}
	return b.String(), true
}

func anthropicUserContent(raw json.RawMessage) ([]chatMessage, string, bool) {
	if isNull(raw) {
		return nil, "", false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return nil, s, true
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil || len(blocks) == 0 {
		return nil, "", false
	}
	tools := []chatMessage{}
	var text strings.Builder
	for _, rawBlock := range blocks {
		var block struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(rawBlock, &block) != nil {
			return nil, "", false
		}
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "tool_result":
			if block.ToolUseID == "" {
				return nil, "", false
			}
			content, ok := anthropicToolResultContent(block.Content)
			if !ok {
				return nil, "", false
			}
			tools = append(tools, chatMessage{Role: "tool", ToolCallID: block.ToolUseID, Content: content})
		default:
			return nil, "", false
		}
	}
	return tools, text.String(), true
}

func anthropicAssistantContent(raw json.RawMessage) (string, []chatToolCall, bool) {
	if isNull(raw) {
		return "", nil, false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil, true
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil || len(blocks) == 0 {
		return "", nil, false
	}
	var text strings.Builder
	calls := []chatToolCall{}
	for _, rawBlock := range blocks {
		var block struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		if json.Unmarshal(rawBlock, &block) != nil {
			return "", nil, false
		}
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "tool_use":
			if block.ID == "" || block.Name == "" {
				return "", nil, false
			}
			args := "{}"
			if !isNull(block.Input) {
				if !json.Valid(block.Input) {
					return "", nil, false
				}
				args = strings.TrimSpace(string(block.Input))
			}
			calls = append(calls, chatToolCall{ID: block.ID, Type: "function", Function: chatFunction{Name: block.Name, Arguments: args}})
		case "thinking", "redacted_thinking":
		default:
			return "", nil, false
		}
	}
	return text.String(), calls, true
}

func messagesRequest(data []byte) *chatRequest {
	fields, ok := decodeObject(data)
	if !ok {
		return nil
	}
	for _, name := range []string{"stream_options", "max_completion_tokens", "n"} {
		if _, exists := fields[name]; exists {
			return nil
		}
	}
	model, ok := getString(fields, "model", true)
	if !ok || model == "" {
		return nil
	}
	maxRaw, present, ok := getIntRaw(fields, "max_tokens")
	if !ok || !present {
		return nil
	}
	msgs := []chatMessage{}
	if raw, exists := fields["system"]; exists && !isNull(raw) {
		system, ok := anthropicSystem(raw)
		if !ok {
			return nil
		}
		if system != "" {
			msgs = append(msgs, chatMessage{Role: "system", Content: system})
		}
	}
	rawMessages, exists := fields["messages"]
	if !exists || isNull(rawMessages) {
		return nil
	}
	var list []json.RawMessage
	if json.Unmarshal(rawMessages, &list) != nil || len(list) == 0 || len(list) > 512 {
		return nil
	}
	for _, raw := range list {
		var msg struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(raw, &msg) != nil {
			return nil
		}
		switch msg.Role {
		case "user":
			tools, text, ok := anthropicUserContent(msg.Content)
			if !ok {
				return nil
			}
			msgs = append(msgs, tools...)
			if text != "" || len(tools) == 0 {
				msgs = append(msgs, chatMessage{Role: "user", Content: text})
			}
		case "assistant":
			text, calls, ok := anthropicAssistantContent(msg.Content)
			if !ok {
				return nil
			}
			msgs = append(msgs, chatMessage{Role: "assistant", Content: text, ToolCalls: calls})
		case "system":
			system, ok := anthropicToolResultContent(msg.Content)
			if !ok {
				return nil
			}
			if system != "" {
				msgs = append(msgs, chatMessage{Role: "system", Content: system})
			}
		default:
			return nil
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	out := map[string]any{"model": model, "messages": msgs, "max_tokens": maxRaw}
	if raw, exists := fields["stream"]; exists && !isNull(raw) {
		var stream bool
		if json.Unmarshal(raw, &stream) != nil {
			return nil
		}
		out["stream"] = stream
	}
	if raw, exists := fields["tools"]; exists && !isNull(raw) {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil {
			return nil
		}
		tools := make([]chatTool, 0, len(list))
		for _, rawTool := range list {
			var tool struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				InputSchema json.RawMessage `json:"input_schema"`
			}
			if json.Unmarshal(rawTool, &tool) != nil || tool.Name == "" {
				return nil
			}
			ct := chatTool{Type: "function"}
			ct.Function.Name = tool.Name
			ct.Function.Description = tool.Description
			ct.Function.Parameters = defaultSchema()
			if !isNull(tool.InputSchema) {
				if !json.Valid(tool.InputSchema) {
					return nil
				}
				ct.Function.Parameters = trimJSON(tool.InputSchema)
			}
			tools = append(tools, ct)
		}
		if len(tools) > 0 {
			out["tools"] = tools
		}
	}
	if raw, exists := fields["tool_choice"]; exists && !isNull(raw) {
		var tc struct {
			Type                 string `json:"type"`
			Name                 string `json:"name"`
			DisableParallelTools *bool  `json:"disable_parallel_tool_use"`
		}
		if json.Unmarshal(raw, &tc) != nil {
			return nil
		}
		switch tc.Type {
		case "auto":
			out["tool_choice"] = "auto"
		case "any":
			out["tool_choice"] = "required"
		case "none":
			out["tool_choice"] = "none"
		case "tool":
			if tc.Name == "" {
				return nil
			}
			out["tool_choice"] = map[string]any{"type": "function", "function": map[string]any{"name": tc.Name}}
		default:
			return nil
		}
		if tc.DisableParallelTools != nil {
			out["parallel_tool_calls"] = !*tc.DisableParallelTools
		}
	}
	if raw, exists := fields["stop_sequences"]; exists && !isNull(raw) {
		var stops []string
		if json.Unmarshal(raw, &stops) != nil {
			return nil
		}
		if len(stops) > 0 {
			out["stop"] = stops
		}
	}
	for _, name := range []string{"temperature", "top_p", "top_k"} {
		raw, present, ok := getNumberRaw(fields, name)
		if !ok {
			return nil
		}
		if present {
			out[name] = raw
		}
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	return payload(encoded)
}

func serveMessages(w http.ResponseWriter, resp *http.Response, req *chatRequest) {
	r, msg, err := readChatResponse(resp.Body)
	if err != nil {
		conversionFailure(w, protoMessages, resp.Header, err, scrubRoute(req, msg))
		return
	}
	idx, text, calls, ok := firstChoice(r)
	if !ok {
		conversionFailure(w, protoMessages, resp.Header, errInvalidReply, "")
		return
	}
	finish := r.Choices[idx].FinishReason
	content := []any{}
	if text != "" || len(calls) == 0 {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	for _, call := range calls {
		if call.Function.Name == "" {
			conversionFailure(w, protoMessages, resp.Header, errInvalidReply, "")
			return
		}
		input := map[string]any{}
		args := strings.TrimSpace(call.Function.Arguments)
		if args != "" {
			if json.Unmarshal([]byte(args), &input) != nil {
				conversionFailure(w, protoMessages, resp.Header, errInvalidReply, "invalid_tool_arguments")
				return
			}
			if input == nil {
				input = map[string]any{}
			}
		}
		id := call.ID
		if id == "" {
			id = newID("call_")
		}
		content = append(content, map[string]any{"type": "tool_use", "id": id, "name": call.Function.Name, "input": input})
	}
	id := r.ID
	if id == "" {
		id = newID("msg_")
	}
	obj := map[string]any{
		"id":            id,
		"type":          "message",
		"role":          "assistant",
		"model":         req.model,
		"content":       content,
		"stop_reason":   anthropicStop(finish, len(calls) > 0),
		"stop_sequence": nil,
		"usage":         anthropicUsage(r.Usage),
	}
	writeJSONResponse(w, resp.Header, http.StatusOK, obj)
}

type aStreamBlock struct {
	kind    string
	index   int
	id      string
	name    string
	args    strings.Builder
	started bool
	closed  bool
}

type aStreamState struct {
	*streamState
	blocks []*aStreamBlock
	text   *aStreamBlock
	calls  map[int]*aStreamBlock
}

func (s *aStreamState) emit(event string, payload map[string]any) error {
	payload["type"] = event
	return sseWrite(s.w, s.ctrl, event, payload)
}

func (s *aStreamState) start() error {
	if s.started {
		return nil
	}
	copySafeHeaders(s.w.Header(), s.header)
	s.w.Header().Set("Content-Type", "text/event-stream")
	s.w.Header().Set("X-Content-Type-Options", "nosniff")
	s.w.WriteHeader(http.StatusOK)
	s.started = true
	id := s.id
	if id == "" {
		id = newID("msg_")
	}
	model := s.req.model
	usage := anthropicUsage(s.usage)
	usage["output_tokens"] = 0
	message := map[string]any{
		"id":            id,
		"type":          "message",
		"role":          "assistant",
		"model":         model,
		"content":       []any{},
		"stop_reason":   nil,
		"stop_sequence": nil,
		"usage":         usage,
	}
	return s.emit("message_start", map[string]any{"message": message})
}

func (s *aStreamState) fail(message string) {
	if !s.started {
		writeCompatError(s.w, protoMessages, http.StatusBadGateway, s.header, message, "")
		return
	}
	_ = s.emit("error", map[string]any{"error": map[string]string{"type": "api_error", "message": message}})
}

func (s *aStreamState) closeBlock(block *aStreamBlock) error {
	if block.closed {
		return nil
	}
	block.closed = true
	if s.text == block {
		s.text = nil
	}
	return s.emit("content_block_stop", map[string]any{"index": block.index})
}

func (s *aStreamState) addText(delta string) error {
	if s.text == nil {
		block := &aStreamBlock{kind: "text", index: s.next}
		s.next++
		s.blocks = append(s.blocks, block)
		s.text = block
		if err := s.emit("content_block_start", map[string]any{"index": block.index, "content_block": map[string]any{"type": "text", "text": ""}}); err != nil {
			return err
		}
	}
	return s.emit("content_block_delta", map[string]any{"index": s.text.index, "delta": map[string]any{"type": "text_delta", "text": delta}})
}

func (s *aStreamState) addTool(tc chatToolDelta) error {
	index := tc.Index
	if s.text != nil {
		if err := s.closeBlock(s.text); err != nil {
			return err
		}
	}
	block := s.calls[index]
	if block == nil {
		block = &aStreamBlock{kind: "tool_use", index: s.next}
		s.next++
		s.calls[index] = block
		s.blocks = append(s.blocks, block)
	}
	if block.id == "" && tc.ID != "" {
		block.id = tc.ID
	}
	if block.name == "" && tc.Function.Name != "" {
		block.name = tc.Function.Name
	}
	fragment := tc.Function.Arguments
	block.args.WriteString(fragment)
	if !block.started {
		if block.name == "" {
			return nil
		}
		if block.id == "" {
			block.id = newID("call_")
		}
		block.started = true
		if err := s.emit("content_block_start", map[string]any{"index": block.index, "content_block": map[string]any{"type": "tool_use", "id": block.id, "name": block.name, "input": map[string]any{}}}); err != nil {
			return err
		}
		if block.args.Len() > 0 {
			return s.emit("content_block_delta", map[string]any{"index": block.index, "delta": map[string]any{"type": "input_json_delta", "partial_json": block.args.String()}})
		}
		return nil
	}
	if fragment != "" {
		return s.emit("content_block_delta", map[string]any{"index": block.index, "delta": map[string]any{"type": "input_json_delta", "partial_json": fragment}})
	}
	return nil
}

func (s *aStreamState) finalize() error {
	for _, block := range s.blocks {
		if block.kind == "tool_use" {
			if !block.started || block.name == "" {
				s.fail("invalid_upstream_tool_call")
				return nil
			}
			args := strings.TrimSpace(block.args.String())
			if args != "" && !json.Valid([]byte(args)) {
				s.fail("invalid_upstream_tool_arguments")
				return nil
			}
		}
	}
	for _, block := range s.blocks {
		if err := s.closeBlock(block); err != nil {
			return err
		}
	}
	finish := s.finish
	hasTools := false
	for _, block := range s.blocks {
		if block.kind == "tool_use" {
			hasTools = true
			break
		}
	}
	if err := s.emit("message_delta", map[string]any{"delta": map[string]any{"stop_reason": anthropicStop(finish, hasTools), "stop_sequence": nil}, "usage": anthropicUsage(s.usage)}); err != nil {
		return err
	}
	return s.emit("message_stop", map[string]any{})
}

func streamMessages(w http.ResponseWriter, resp *http.Response, req *chatRequest, stalled *time.Timer) {
	state := &streamState{w: w, ctrl: http.NewResponseController(w), req: req, header: resp.Header}
	state.relay(resp.Body, stalled, &aStreamState{streamState: state, calls: make(map[int]*aStreamBlock)})
}
