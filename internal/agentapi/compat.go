package agentapi

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type protocol int

const (
	protoChat protocol = iota
	protoResponses
	protoMessages
)

const (
	maxStreamLine   = 1 << 20
	maxStreamEvent  = 2 << 20
	maxStreamOutput = 4 << 20
	maxConvertBody  = 4 << 20
	maxErrorBody    = 64 << 10
)

var (
	errTooLarge     = errors.New("too large")
	errInvalidReply = errors.New("invalid upstream response")
	idCounter       atomic.Uint64
)

type chatMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type chatToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function chatFunction `json:"function"`
}

type chatFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type chatTool struct {
	Type     string           `json:"type"`
	Function chatToolFunction `json:"function"`
}

type chatToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      *bool           `json:"strict,omitempty"`
}

type chatUsageDetails struct {
	CachedTokens    int `json:"cached_tokens"`
	ReasoningTokens int `json:"reasoning_tokens"`
}

type chatUsage struct {
	PromptTokens            int               `json:"prompt_tokens"`
	CompletionTokens        int               `json:"completion_tokens"`
	TotalTokens             int               `json:"total_tokens"`
	PromptTokensDetails     *chatUsageDetails `json:"prompt_tokens_details"`
	CompletionTokensDetails *chatUsageDetails `json:"completion_tokens_details"`
}

type chatResponse struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Content   json.RawMessage `json:"content"`
			ToolCalls []chatToolCall  `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *chatUsage      `json:"usage"`
	Error json.RawMessage `json:"error"`
}

type chatToolDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatChunk struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Type    string `json:"type"`
	Message string `json:"message"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Content   json.RawMessage `json:"content"`
			ToolCalls []chatToolDelta `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *chatUsage      `json:"usage"`
	Error json.RawMessage `json:"error"`
}

type upstreamEnvelope struct {
	Error struct {
		Message string          `json:"message"`
		Type    string          `json:"type"`
		Code    json.RawMessage `json:"code"`
	} `json:"error"`
}

func newID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return prefix + strconv.FormatUint(idCounter.Add(1), 10)
	}
	return prefix + hex.EncodeToString(b[:]) + strconv.FormatUint(idCounter.Add(1), 10)
}

func isNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func trimJSON(raw json.RawMessage) json.RawMessage {
	return json.RawMessage(bytes.TrimSpace(raw))
}

func getString(fields map[string]json.RawMessage, name string, required bool) (string, bool) {
	raw, ok := fields[name]
	if !ok || isNull(raw) {
		return "", !required
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

func getBool(fields map[string]json.RawMessage, name string) (bool, bool, bool) {
	raw, ok := fields[name]
	if !ok || isNull(raw) {
		return false, false, true
	}
	var v bool
	if json.Unmarshal(raw, &v) != nil {
		return false, true, false
	}
	return v, true, true
}

func getNumberRaw(fields map[string]json.RawMessage, name string) (json.RawMessage, bool, bool) {
	raw, ok := fields[name]
	if !ok || isNull(raw) {
		return nil, false, true
	}
	var f float64
	if json.Unmarshal(raw, &f) != nil {
		return nil, true, false
	}
	return trimJSON(raw), true, true
}

func getIntRaw(fields map[string]json.RawMessage, name string) (json.RawMessage, bool, bool) {
	raw, ok := fields[name]
	if !ok || isNull(raw) {
		return nil, false, true
	}
	var n int
	if json.Unmarshal(raw, &n) != nil {
		return nil, true, false
	}
	return trimJSON(raw), true, true
}

func generationOptions(fields map[string]json.RawMessage, out map[string]any, effort string) bool {
	for _, name := range []string{"temperature", "top_p", "top_k", "presence_penalty", "frequency_penalty", "repetition_penalty", "min_p"} {
		raw, present, ok := getNumberRaw(fields, name)
		if !ok {
			return false
		}
		if present {
			out[name] = raw
		}
	}
	for _, name := range []string{"seed", "thinking_budget"} {
		raw, present, ok := getIntRaw(fields, name)
		if !ok {
			return false
		}
		if present {
			out[name] = raw
		}
	}
	if enabled, present, ok := getBool(fields, "enable_thinking"); !ok {
		return false
	} else if present {
		out["enable_thinking"] = enabled
	}
	if raw := fields["thinking"]; !isNull(raw) {
		if raw[0] != '{' {
			return false
		}
		out["thinking"] = raw
	}
	direct, ok := getString(fields, "reasoning_effort", false)
	if !ok || direct != "" && effort != "" && direct != effort {
		return false
	}
	if direct != "" {
		effort = direct
	}
	if effort != "" {
		out["reasoning_effort"] = effort
	}
	return true
}

func defaultSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func appendAssistantCall(msgs *[]chatMessage, call chatToolCall) {
	if len(*msgs) > 0 && (*msgs)[len(*msgs)-1].Role == "assistant" {
		(*msgs)[len(*msgs)-1].ToolCalls = append((*msgs)[len(*msgs)-1].ToolCalls, call)
		return
	}
	*msgs = append(*msgs, chatMessage{Role: "assistant", ToolCalls: []chatToolCall{call}})
}

func anthropicErrorType(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType:
		return "invalid_request_error"
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case 529:
		return "overloaded_error"
	default:
		return "api_error"
	}
}

func anthropicUpstreamErrorType(errType string, status int) string {
	switch errType {
	case "invalid_request_error", "authentication_error", "permission_error", "not_found_error", "rate_limit_error", "api_error", "overloaded_error", "request_too_large":
		return errType
	}
	return anthropicErrorType(status)
}

func failAnthropic(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]string{"type": anthropicErrorType(status), "message": reason}})
}

func failProtocol(w http.ResponseWriter, p protocol, status int, reason string) {
	if p == protoMessages {
		failAnthropic(w, status, reason)
		return
	}
	fail(w, status, reason)
}

func writeCompatError(w http.ResponseWriter, p protocol, status int, header http.Header, message, errType string) {
	if status < 400 || status > 599 {
		status = http.StatusBadGateway
	}
	if header != nil {
		copySafeHeaders(w.Header(), header)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if p == protoMessages {
		json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]string{"type": anthropicUpstreamErrorType(errType, status), "message": message}})
		return
	}
	if errType == "" {
		errType = "upstream_error"
	}
	code := errType
	if p == protoChat {
		errType = "edge_error"
	}
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": message, "type": errType, "code": code}})
}

func scrubRoute(req *chatRequest, msg string) string {
	if req == nil || msg == "" {
		return msg
	}
	var route string
	if raw := req.fields["model"]; raw == nil || json.Unmarshal(raw, &route) != nil || route == "" || route == req.model {
		return msg
	}
	return strings.ReplaceAll(msg, route, req.model)
}

func upstreamErrorMessage(body []byte) (string, string) {
	var env upstreamEnvelope
	if json.Unmarshal(body, &env) == nil && env.Error.Message != "" {
		typ := env.Error.Type
		if typ == "" {
			typ = "upstream_error"
		}
		return env.Error.Message, typ
	}
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = "upstream_error"
	}
	if len(msg) > 4096 {
		msg = msg[:4096]
	}
	return msg, "upstream_error"
}

func readAllLimit(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errTooLarge
	}
	return data, nil
}

func readSome(body io.Reader, limit int64) []byte {
	data, _ := io.ReadAll(io.LimitReader(body, limit))
	return data
}

func copySafeHeaders(dst, src http.Header) {
	for name, values := range src {
		field := strings.ToLower(name)
		switch field {
		case "content-type", "content-encoding", "content-language", "retry-after", "request-id", "x-request-id", "ratelimit", "ratelimit-policy":
		default:
			if !strings.HasPrefix(field, "x-ratelimit-") && !strings.HasPrefix(field, "ratelimit-") {
				continue
			}
		}
		dst[http.CanonicalHeaderKey(name)] = values
	}
}

func relayCompatError(w http.ResponseWriter, p protocol, resp *http.Response, req *chatRequest) {
	body := readSome(resp.Body, maxErrorBody)
	msg, typ := upstreamErrorMessage(body)
	writeCompatError(w, p, resp.StatusCode, resp.Header, scrubRoute(req, msg), typ)
}

func writeJSONResponse(w http.ResponseWriter, header http.Header, status int, obj any) {
	copySafeHeaders(w.Header(), header)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(obj)
}

func messageText(raw json.RawMessage) (string, bool) {
	if isNull(raw) {
		return "", true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return "", false
	}
	var b strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "", "text", "output_text":
			b.WriteString(p.Text)
		default:
			return "", false
		}
	}
	return b.String(), true
}

func readChatResponse(body io.Reader, charge func(int64) bool) (*chatResponse, string, error) {
	if charge != nil {
		body = chargedReader{body, charge}
	}
	data, err := readAllLimit(body, maxConvertBody)
	if err != nil {
		return nil, "", err
	}
	var r chatResponse
	if json.Unmarshal(data, &r) != nil {
		return nil, "", errInvalidReply
	}
	if !isNull(r.Error) {
		msg, _ := upstreamErrorMessage(data)
		return nil, msg, errInvalidReply
	}
	if len(r.Choices) == 0 {
		return nil, "", errInvalidReply
	}
	return &r, "", nil
}

func firstChoice(r *chatResponse) (int, string, []chatToolCall, bool) {
	idx := 0
	for i, c := range r.Choices {
		if c.Index == 0 {
			idx = i
			break
		}
	}
	c := r.Choices[idx]
	text, ok := messageText(c.Message.Content)
	return idx, text, c.Message.ToolCalls, ok
}

func conversionFailure(w http.ResponseWriter, p protocol, header http.Header, err error, message string) {
	if message != "" {
		writeCompatError(w, p, http.StatusBadGateway, header, message, "upstream_error")
		return
	}
	if errors.Is(err, errBodyCapacity) {
		writeCompatError(w, p, http.StatusServiceUnavailable, header, "conversion_capacity", "edge_error")
		return
	}
	if errors.Is(err, errTooLarge) {
		writeCompatError(w, p, http.StatusBadGateway, header, "upstream_response_too_large", "upstream_error")
		return
	}
	writeCompatError(w, p, http.StatusBadGateway, header, "invalid_upstream_response", "upstream_error")
}

func sseWrite(w http.ResponseWriter, ctrl *http.ResponseController, event string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return err
	}
	return ctrl.Flush()
}

type sseDecoder struct {
	scanner *bufio.Scanner
	data    strings.Builder
}

func newSSEDecoder(body io.Reader) *sseDecoder {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), maxStreamLine)
	return &sseDecoder{scanner: sc}
}

func (d *sseDecoder) next(stalled *time.Timer) (string, bool, error) {
	for d.scanner.Scan() {
		if stalled != nil {
			stalled.Reset(streamIdle)
		}
		line := strings.TrimSuffix(d.scanner.Text(), "\r")
		if line == "" {
			if d.data.Len() == 0 {
				continue
			}
			payload := d.data.String()
			d.data.Reset()
			return payload, true, nil
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		if field != "data" {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		if d.data.Len()+len(value)+1 > maxStreamEvent {
			return "", false, errTooLarge
		}
		if d.data.Len() > 0 {
			d.data.WriteByte('\n')
		}
		d.data.WriteString(value)
	}
	if err := d.scanner.Err(); err != nil {
		return "", false, err
	}
	if d.data.Len() > 0 {
		payload := d.data.String()
		d.data.Reset()
		return payload, true, nil
	}
	return "", false, io.EOF
}

func customInput(arguments string) string {
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(arguments), &obj) != nil {
		return arguments
	}
	raw, ok := obj["input"]
	if !ok {
		return arguments
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return arguments
}

func responsesUsage(u *chatUsage) map[string]any {
	prompt, completion, total, cached, reasoning := 0, 0, 0, 0, 0
	if u != nil {
		prompt, completion, total = u.PromptTokens, u.CompletionTokens, u.TotalTokens
		if u.PromptTokensDetails != nil {
			cached = u.PromptTokensDetails.CachedTokens
		}
		if u.CompletionTokensDetails != nil {
			reasoning = u.CompletionTokensDetails.ReasoningTokens
		}
	}
	if total == 0 {
		total = prompt + completion
	}
	return map[string]any{
		"input_tokens":          prompt,
		"input_tokens_details":  map[string]any{"cached_tokens": cached},
		"output_tokens":         completion,
		"output_tokens_details": map[string]any{"reasoning_tokens": reasoning},
		"total_tokens":          total,
	}
}

func anthropicUsage(u *chatUsage) map[string]any {
	prompt, completion, cached := 0, 0, 0
	if u != nil {
		prompt, completion = u.PromptTokens, u.CompletionTokens
		if u.PromptTokensDetails != nil {
			cached = u.PromptTokensDetails.CachedTokens
		}
	}
	if cached > prompt {
		cached = prompt
	}
	usage := map[string]any{"input_tokens": prompt - cached, "output_tokens": completion}
	if cached > 0 {
		usage["cache_read_input_tokens"] = cached
	}
	return usage
}

func responsesStatus(finish string) (string, any) {
	switch finish {
	case "length":
		return "incomplete", map[string]any{"reason": "max_output_tokens"}
	case "content_filter":
		return "incomplete", map[string]any{"reason": "content_filter"}
	default:
		return "completed", nil
	}
}

func anthropicStop(finish string, hasTools bool) string {
	switch finish {
	case "length":
		return "max_tokens"
	case "content_filter":
		return "end_turn"
	case "tool_calls", "function_call":
		return "tool_use"
	}
	if hasTools {
		return "tool_use"
	}
	return "end_turn"
}

func mediaType(header http.Header) string {
	typ, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	return typ
}

type streamOutput interface {
	start() error
	fail(string)
	addText(string) error
	addTool(chatToolDelta) error
	finalize() error
}

type streamState struct {
	w       http.ResponseWriter
	ctrl    *http.ResponseController
	req     *chatRequest
	header  http.Header
	id      string
	created int64
	started bool
	next    int
	finish  string
	usage   *chatUsage
	size    int
}

func (s *streamState) addSize(n int, out streamOutput) bool {
	if n > maxStreamOutput-s.size || s.next >= 1024 {
		out.fail("upstream_response_too_large")
		return false
	}
	if s.req.chargeConversion != nil && !s.req.chargeConversion(int64(n)) {
		out.fail("conversion_capacity")
		return false
	}
	s.size += n
	return true
}

func (s *streamState) relay(body io.Reader, stalled *time.Timer, out streamOutput) {
	dec := newSSEDecoder(body)
	for {
		data, ok, err := dec.next(stalled)
		if errors.Is(err, io.EOF) {
			out.fail("upstream_stream_truncated")
			return
		}
		if err != nil {
			out.fail("upstream_stream_error")
			return
		}
		if !ok {
			continue
		}
		if strings.TrimSpace(data) == "[DONE]" {
			if s.finish == "" {
				out.fail("upstream_stream_truncated")
				return
			}
			if s.req.finishStream != nil {
				s.req.finishStream()
			}
			out.finalize()
			return
		}
		var ch chatChunk
		if json.Unmarshal([]byte(data), &ch) != nil {
			out.fail("invalid_upstream_event")
			return
		}
		if !isNull(ch.Error) || ch.Type == "error" {
			msg, _ := upstreamErrorMessage([]byte(data))
			if ch.Message != "" {
				msg = ch.Message
			}
			out.fail(scrubRoute(s.req, msg))
			return
		}
		if ch.Usage != nil {
			s.usage = ch.Usage
		}
		if !s.started {
			s.id, s.created = ch.ID, ch.Created
			if out.start() != nil {
				return
			}
		}
		for _, choice := range ch.Choices {
			if choice.Index != 0 {
				continue
			}
			text, valid := messageText(choice.Delta.Content)
			if !valid || s.finish != "" {
				out.fail("invalid_upstream_event")
				return
			}
			if text != "" {
				if !s.addSize(len(text), out) {
					return
				}
				if out.addText(text) != nil {
					return
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				if tc.Index < 0 || tc.Index >= 128 {
					out.fail("invalid_upstream_tool_call")
					return
				}
				if !s.addSize(len(tc.ID)+len(tc.Function.Name)+len(tc.Function.Arguments), out) {
					return
				}
				if out.addTool(tc) != nil {
					return
				}
			}
			if choice.FinishReason != nil {
				s.finish = *choice.FinishReason
			}
		}
	}
}
