package agentapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

func responseArray(raw json.RawMessage) *json.Decoder {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('[') {
		return nil
	}
	return d
}

func responsesContent(raw json.RawMessage) (string, bool) {
	if isNull(raw) {
		return "", true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	blocks := responseArray(raw)
	if blocks == nil {
		return "", false
	}
	var b strings.Builder
	for blocks.More() {
		var block struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Refusal string `json:"refusal"`
		}
		if blocks.Decode(&block) != nil {
			return "", false
		}
		switch block.Type {
		case "input_text", "output_text", "text":
			b.WriteString(block.Text)
		case "refusal":
			b.WriteString(block.Refusal)
		default:
			return "", false
		}
	}
	return b.String(), true
}

func responsesToolOutput(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] == '[' || raw[0] == '"' || isNull(raw) {
		return responsesContent(raw)
	}
	if json.Valid(raw) {
		return string(raw), true
	}
	return "", false
}

func responsesInputItem(raw json.RawMessage, msgs *[]chatMessage) bool {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		*msgs = append(*msgs, chatMessage{Role: "user", Content: text})
		return true
	}
	var item struct {
		Type      string          `json:"type"`
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		CallID    string          `json:"call_id"`
		Name      string          `json:"name"`
		Arguments string          `json:"arguments"`
		Input     json.RawMessage `json:"input"`
		Output    json.RawMessage `json:"output"`
	}
	if json.Unmarshal(raw, &item) != nil {
		return false
	}
	switch item.Type {
	case "", "message":
		role := item.Role
		switch role {
		case "user", "assistant", "system", "developer":
		default:
			return false
		}
		content, ok := responsesContent(item.Content)
		if !ok {
			return false
		}
		if role == "system" || role == "developer" {
			role = "system"
		}
		*msgs = append(*msgs, chatMessage{Role: role, Content: content})
	case "function_call":
		if item.CallID == "" || item.Name == "" {
			return false
		}
		args := item.Arguments
		if args == "" {
			args = "{}"
		}
		appendAssistantCall(msgs, chatToolCall{ID: item.CallID, Type: "function", Function: chatFunction{Name: item.Name, Arguments: args}})
	case "custom_tool_call":
		if item.CallID == "" || item.Name == "" {
			return false
		}
		input, ok := responsesToolOutput(item.Input)
		if !ok {
			return false
		}
		args, _ := json.Marshal(map[string]string{"input": input})
		appendAssistantCall(msgs, chatToolCall{ID: item.CallID, Type: "function", Function: chatFunction{Name: item.Name, Arguments: string(args)}})
	case "function_call_output", "custom_tool_call_output":
		if item.CallID == "" {
			return false
		}
		output, ok := responsesToolOutput(item.Output)
		if !ok {
			return false
		}
		*msgs = append(*msgs, chatMessage{Role: "tool", ToolCallID: item.CallID, Content: output})
	case "reasoning":
		return true
	default:
		return false
	}
	return true
}

func responsesRequest(data []byte) *chatRequest {
	fields, ok := decodeObject(data)
	if !ok {
		return nil
	}
	for _, name := range []string{"messages", "stream_options", "max_completion_tokens", "n", "max_tokens"} {
		if _, exists := fields[name]; exists {
			return nil
		}
	}
	model, ok := getString(fields, "model", true)
	if !ok || model == "" {
		return nil
	}
	if raw, exists := fields["previous_response_id"]; exists && !isNull(raw) {
		return nil
	}
	msgs := []chatMessage{}
	if instructions, ok := getString(fields, "instructions", false); !ok {
		return nil
	} else if instructions != "" {
		msgs = append(msgs, chatMessage{Role: "system", Content: instructions})
	}
	input, exists := fields["input"]
	if !exists || isNull(input) {
		return nil
	}
	var inputText string
	if json.Unmarshal(input, &inputText) == nil {
		msgs = append(msgs, chatMessage{Role: "user", Content: inputText})
	} else {
		items := responseArray(input)
		if items == nil || !items.More() {
			return nil
		}
		for count := 0; items.More(); count++ {
			var raw json.RawMessage
			if count >= 512 || items.Decode(&raw) != nil || !responsesInputItem(raw, &msgs) {
				return nil
			}
		}
	}
	custom := map[string]bool{}
	supported := map[string]bool{}
	out := map[string]any{"model": model, "messages": msgs}
	if raw, exists := fields["tools"]; exists && !isNull(raw) {
		list := responseArray(raw)
		if list == nil {
			return nil
		}
		var tools []chatTool
		for list.More() {
			var tool struct {
				Type        string          `json:"type"`
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
				Strict      *bool           `json:"strict"`
			}
			if list.Decode(&tool) != nil {
				return nil
			}
			if tool.Type == "" {
				tool.Type = "function"
			}
			if tool.Type != "function" && tool.Type != "custom" {
				continue
			}
			if tool.Name == "" {
				return nil
			}
			ct := chatTool{Type: "function"}
			ct.Function.Name = tool.Name
			ct.Function.Description = tool.Description
			ct.Function.Strict = tool.Strict
			ct.Function.Parameters = defaultSchema()
			if tool.Type == "custom" {
				ct.Function.Parameters = json.RawMessage(`{"type":"object","properties":{"input":{"type":"string"}},"required":["input"]}`)
				custom[tool.Name] = true
			} else if !isNull(tool.Parameters) {
				if !json.Valid(tool.Parameters) {
					return nil
				}
				ct.Function.Parameters = trimJSON(tool.Parameters)
			}
			tools = append(tools, ct)
			supported[tool.Name] = true
		}
		if len(tools) > 0 {
			out["tools"] = tools
		}
	}
	if raw, exists := fields["tool_choice"]; exists && !isNull(raw) {
		var choice string
		if json.Unmarshal(raw, &choice) == nil {
			if choice != "auto" && choice != "none" && choice != "required" {
				return nil
			}
			if choice == "required" && len(supported) == 0 {
				return nil
			}
			out["tool_choice"] = choice
		} else {
			var tc struct {
				Type string `json:"type"`
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &tc) != nil || tc.Name == "" || (tc.Type != "function" && tc.Type != "custom") || !supported[tc.Name] {
				return nil
			}
			out["tool_choice"] = map[string]any{"type": "function", "function": map[string]any{"name": tc.Name}}
		}
	}
	if v, present, ok := getBool(fields, "parallel_tool_calls"); !ok {
		return nil
	} else if present {
		out["parallel_tool_calls"] = v
	}
	maxRaw, present, ok := getIntRaw(fields, "max_output_tokens")
	if !ok {
		return nil
	}
	if present {
		out["max_tokens"] = maxRaw
	} else {
		out["max_tokens"] = maxOutputTokens
	}
	stream, present, ok := getBool(fields, "stream")
	if !ok {
		return nil
	}
	if present {
		out["stream"] = stream
	} else {
		out["stream"] = false
	}
	if raw, exists := fields["reasoning"]; exists && !isNull(raw) {
		var reason struct {
			Effort string `json:"effort"`
		}
		if json.Unmarshal(raw, &reason) != nil {
			return nil
		}
		if reason.Effort != "" {
			out["reasoning_effort"] = reason.Effort
		}
	}
	if raw, exists := fields["text"]; exists && !isNull(raw) {
		var text struct {
			Format json.RawMessage `json:"format"`
		}
		if json.Unmarshal(raw, &text) != nil {
			return nil
		}
		if !isNull(text.Format) {
			var format struct {
				Type   string          `json:"type"`
				Name   string          `json:"name"`
				Schema json.RawMessage `json:"schema"`
				Strict *bool           `json:"strict"`
			}
			if json.Unmarshal(text.Format, &format) != nil {
				return nil
			}
			switch format.Type {
			case "text":
			case "json_object":
				out["response_format"] = map[string]any{"type": "json_object"}
			case "json_schema":
				if format.Name == "" || isNull(format.Schema) || !json.Valid(format.Schema) {
					return nil
				}
				schema := map[string]any{"name": format.Name, "schema": trimJSON(format.Schema)}
				if format.Strict != nil {
					schema["strict"] = *format.Strict
				}
				out["response_format"] = map[string]any{"type": "json_schema", "json_schema": schema}
			default:
				return nil
			}
		}
	}
	if key, ok := getString(fields, "prompt_cache_key", false); !ok {
		return nil
	} else if key != "" {
		out["prompt_cache_key"] = key
	}
	if user, ok := getString(fields, "user", false); !ok {
		return nil
	} else if user != "" {
		out["user"] = user
	}
	for _, name := range []string{"temperature", "top_p"} {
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
	chat := payload(encoded)
	if chat == nil {
		return nil
	}
	if len(custom) > 0 {
		chat.custom = custom
	}
	return chat
}

func responsesCallItem(req *chatRequest, callID, name, args string) map[string]any {
	if callID == "" {
		callID = newID("call_")
	}
	if req != nil && req.custom[name] {
		return map[string]any{"id": newID("ctc_"), "type": "custom_tool_call", "status": "completed", "call_id": callID, "name": name, "input": customInput(args)}
	}
	return map[string]any{"id": newID("fc_"), "type": "function_call", "status": "completed", "call_id": callID, "name": name, "arguments": args}
}

func responsesObject(id string, created int64, model string, status string, incomplete any, output []any, usage *chatUsage) map[string]any {
	if id == "" {
		id = newID("resp_")
	}
	if created <= 0 {
		created = time.Now().Unix()
	}
	if output == nil {
		output = []any{}
	}
	return map[string]any{
		"id":                   id,
		"object":               "response",
		"created_at":           created,
		"status":               status,
		"error":                nil,
		"incomplete_details":   incomplete,
		"instructions":         nil,
		"max_output_tokens":    nil,
		"model":                model,
		"output":               output,
		"parallel_tool_calls":  true,
		"previous_response_id": nil,
		"reasoning":            nil,
		"store":                false,
		"temperature":          1.0,
		"text":                 map[string]any{"format": map[string]any{"type": "text"}},
		"tool_choice":          "auto",
		"tools":                []any{},
		"top_p":                1.0,
		"truncation":           "disabled",
		"usage":                responsesUsage(usage),
		"metadata":             map[string]any{},
	}
}

func serveResponses(w http.ResponseWriter, resp *http.Response, req *chatRequest) {
	r, msg, err := readChatResponse(resp.Body)
	if err != nil {
		conversionFailure(w, protoResponses, resp.Header, err, scrubRoute(req, msg))
		return
	}
	idx, text, calls, ok := firstChoice(r)
	if !ok {
		conversionFailure(w, protoResponses, resp.Header, errInvalidReply, "")
		return
	}
	finish := r.Choices[idx].FinishReason
	status, incomplete := responsesStatus(finish)
	items := []any{}
	if text != "" || len(calls) == 0 {
		items = append(items, map[string]any{"id": newID("msg_"), "type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}})
	}
	for _, call := range calls {
		if call.Function.Name == "" {
			conversionFailure(w, protoResponses, resp.Header, errInvalidReply, "")
			return
		}
		items = append(items, responsesCallItem(req, call.ID, call.Function.Name, call.Function.Arguments))
	}
	obj := responsesObject(r.ID, r.Created, req.model, status, incomplete, items, r.Usage)
	writeJSONResponse(w, resp.Header, http.StatusOK, obj)
}

type rStreamItem struct {
	kind   string
	id     string
	callID string
	name   string
	index  int
	args   strings.Builder
	closed bool
}

type rStreamCall struct {
	id   string
	name string
	args strings.Builder
	item *rStreamItem
}

type responsesStream struct {
	*streamState
	seq    int
	items  []*rStreamItem
	active *rStreamItem
	calls  map[int]*rStreamCall
}

func (s *responsesStream) nextSeq() int {
	n := s.seq
	s.seq++
	return n
}

func (s *responsesStream) emit(event string, payload map[string]any) error {
	payload["type"] = event
	return sseWrite(s.w, s.ctrl, event, payload)
}

func (s *responsesStream) start() error {
	if s.started {
		return nil
	}
	copySafeHeaders(s.w.Header(), s.header)
	s.w.Header().Set("Content-Type", "text/event-stream")
	s.w.Header().Set("X-Content-Type-Options", "nosniff")
	s.w.WriteHeader(http.StatusOK)
	s.started = true
	if s.id == "" {
		s.id = newID("resp_")
	}
	if s.created <= 0 {
		s.created = time.Now().Unix()
	}
	base := responsesObject(s.id, s.created, s.req.model, "in_progress", nil, nil, s.usage)
	if err := s.emit("response.created", map[string]any{"sequence_number": s.nextSeq(), "response": base}); err != nil {
		return err
	}
	return s.emit("response.in_progress", map[string]any{"sequence_number": s.nextSeq(), "response": base})
}

func (s *responsesStream) fail(message string) {
	if !s.started {
		writeCompatError(s.w, protoResponses, http.StatusBadGateway, s.header, message, "upstream_error")
		return
	}
	_ = s.emit("error", map[string]any{"sequence_number": s.nextSeq(), "code": "upstream_error", "message": message, "param": nil})
}

func (s *responsesStream) ensureText() error {
	if s.active != nil {
		return nil
	}
	item := &rStreamItem{kind: "message", id: newID("msg_"), index: s.next}
	s.next++
	s.items = append(s.items, item)
	if err := s.emit("response.output_item.added", map[string]any{"sequence_number": s.nextSeq(), "output_index": item.index, "item": map[string]any{"id": item.id, "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}}}); err != nil {
		return err
	}
	if err := s.emit("response.content_part.added", map[string]any{"sequence_number": s.nextSeq(), "item_id": item.id, "output_index": item.index, "content_index": 0, "part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}}); err != nil {
		return err
	}
	s.active = item
	return nil
}

func (s *responsesStream) addText(delta string) error {
	if err := s.ensureText(); err != nil {
		return err
	}
	item := s.active
	item.args.WriteString(delta)
	return s.emit("response.output_text.delta", map[string]any{"sequence_number": s.nextSeq(), "item_id": item.id, "output_index": item.index, "content_index": 0, "delta": delta})
}

func (s *responsesStream) closeItem(item *rStreamItem) error {
	if item.closed {
		return nil
	}
	item.closed = true
	if s.active == item {
		s.active = nil
	}
	if item.kind == "message" {
		text := item.args.String()
		if err := s.emit("response.output_text.done", map[string]any{"sequence_number": s.nextSeq(), "item_id": item.id, "output_index": item.index, "content_index": 0, "text": text}); err != nil {
			return err
		}
		if err := s.emit("response.content_part.done", map[string]any{"sequence_number": s.nextSeq(), "item_id": item.id, "output_index": item.index, "content_index": 0, "part": map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}); err != nil {
			return err
		}
		return s.emit("response.output_item.done", map[string]any{"sequence_number": s.nextSeq(), "output_index": item.index, "item": map[string]any{"id": item.id, "type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}}})
	}
	args := item.args.String()
	if item.kind == "function_call" {
		if err := s.emit("response.function_call_arguments.done", map[string]any{"sequence_number": s.nextSeq(), "item_id": item.id, "output_index": item.index, "arguments": args}); err != nil {
			return err
		}
		return s.emit("response.output_item.done", map[string]any{"sequence_number": s.nextSeq(), "output_index": item.index, "item": map[string]any{"id": item.id, "type": "function_call", "status": "completed", "call_id": item.callID, "name": item.name, "arguments": args}})
	}
	input := customInput(args)
	if input != "" {
		if err := s.emit("response.custom_tool_call_input.delta", map[string]any{"sequence_number": s.nextSeq(), "item_id": item.id, "output_index": item.index, "delta": input}); err != nil {
			return err
		}
	}
	if err := s.emit("response.custom_tool_call_input.done", map[string]any{"sequence_number": s.nextSeq(), "item_id": item.id, "output_index": item.index, "input": input}); err != nil {
		return err
	}
	return s.emit("response.output_item.done", map[string]any{"sequence_number": s.nextSeq(), "output_index": item.index, "item": map[string]any{"id": item.id, "type": "custom_tool_call", "status": "completed", "call_id": item.callID, "name": item.name, "input": input}})
}

func (s *responsesStream) addTool(tc chatToolDelta) error {
	index := tc.Index
	call := s.calls[index]
	if call == nil {
		call = &rStreamCall{}
		s.calls[index] = call
	}
	if call.id == "" && tc.ID != "" {
		call.id = tc.ID
	}
	if call.name == "" && tc.Function.Name != "" {
		call.name = tc.Function.Name
	}
	if call.item == nil {
		call.args.WriteString(tc.Function.Arguments)
	}
	if call.item == nil && call.name != "" {
		if s.active != nil {
			if err := s.closeItem(s.active); err != nil {
				return err
			}
		}
		kind := "function_call"
		if s.req != nil && s.req.custom[call.name] {
			kind = "custom_tool_call"
		}
		if call.id == "" {
			call.id = newID("call_")
		}
		prefix := "fc_"
		if kind == "custom_tool_call" {
			prefix = "ctc_"
		}
		item := &rStreamItem{kind: kind, id: newID(prefix), callID: call.id, name: call.name, index: s.next}
		s.next++
		call.item = item
		s.items = append(s.items, item)
		initial := ""
		if kind == "function_call" {
			initial = call.args.String()
			item.args.WriteString(initial)
			call.args.Reset()
		} else {
			item.args.WriteString(call.args.String())
			call.args.Reset()
		}
		added := map[string]any{"id": item.id, "type": kind, "status": "in_progress", "call_id": item.callID, "name": item.name}
		if kind == "function_call" {
			added["arguments"] = ""
		} else {
			added["input"] = ""
		}
		if err := s.emit("response.output_item.added", map[string]any{"sequence_number": s.nextSeq(), "output_index": item.index, "item": added}); err != nil {
			return err
		}
		if kind == "function_call" && initial != "" {
			return s.emit("response.function_call_arguments.delta", map[string]any{"sequence_number": s.nextSeq(), "item_id": item.id, "output_index": item.index, "delta": initial})
		}
		return nil
	}
	if call.item != nil {
		item := call.item
		item.args.WriteString(tc.Function.Arguments)
		if item.kind == "function_call" && tc.Function.Arguments != "" {
			return s.emit("response.function_call_arguments.delta", map[string]any{"sequence_number": s.nextSeq(), "item_id": item.id, "output_index": item.index, "delta": tc.Function.Arguments})
		}
	}
	return nil
}

func (s *responsesStream) finalize() error {
	for _, call := range s.calls {
		if call.item == nil {
			s.fail("invalid_upstream_tool_call")
			return nil
		}
	}
	for _, item := range s.items {
		if !item.closed {
			if err := s.closeItem(item); err != nil {
				return err
			}
		}
	}
	finish := s.finish
	status, incomplete := responsesStatus(finish)
	output := make([]any, 0, len(s.items))
	for _, item := range s.items {
		if item.kind == "message" {
			text := item.args.String()
			output = append(output, map[string]any{"id": item.id, "type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}})
		} else if item.kind == "function_call" {
			output = append(output, map[string]any{"id": item.id, "type": "function_call", "status": "completed", "call_id": item.callID, "name": item.name, "arguments": item.args.String()})
		} else {
			output = append(output, map[string]any{"id": item.id, "type": "custom_tool_call", "status": "completed", "call_id": item.callID, "name": item.name, "input": customInput(item.args.String())})
		}
	}
	obj := responsesObject(s.id, s.created, s.req.model, status, incomplete, output, s.usage)
	event := "response.completed"
	if status == "incomplete" {
		event = "response.incomplete"
	}
	return s.emit(event, map[string]any{"sequence_number": s.nextSeq(), "response": obj})
}

func streamResponses(w http.ResponseWriter, resp *http.Response, req *chatRequest, stalled *time.Timer) {
	state := &streamState{w: w, ctrl: http.NewResponseController(w), req: req, header: resp.Header}
	state.relay(resp.Body, stalled, &responsesStream{streamState: state, calls: make(map[int]*rStreamCall)})
}
