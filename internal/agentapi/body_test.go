package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"testing/iotest"
)

func codexBody(size int) (string, string) {
	const head = `{"model":"model","stream":true,"input":[{"type":"function_call","name":"exec_command","call_id":"call-1","arguments":"{}"},{"type":"function_call_output","call_id":"call-1","output":"`
	const tail = `"},{"role":"user","content":[{"type":"input_text","text":"continue"}]}]}`
	n := size - len(head) - len(tail)
	const word = "代码 output "
	text := strings.Repeat(word, n/len(word)) + strings.Repeat("!", n%len(word))
	return head + text + tail, text
}

func TestResponsesBodySizePreservesToolOutputAndMetering(t *testing.T) {
	const old = 256 << 10
	const limit = 8 << 20
	for _, size := range []int{old - 1, old, old + 1, 512 << 10, 1 << 20, limit - 1, limit, limit + 1} {
		for _, chunked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/chunked=%t", size, chunked), func(t *testing.T) {
				h, key, state := newCompat(t)
				body, text := codexBody(size)
				req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
				req.RemoteAddr = "192.168.8.10:31119"
				req.Header.Set("Authorization", "Bearer "+key)
				req.Header.Set("Content-Type", "application/json")
				if chunked {
					req.ContentLength = -1
					req.TransferEncoding = []string{"chunked"}
				}
				state.upstream = func(json.RawMessage) (*http.Response, error) {
					return streamUpstream("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if size > limit {
					if w.Code != 413 || !strings.Contains(w.Body.String(), "8 MiB") || state.reserveCalls != 0 || state.chatCalls != 0 {
						t.Fatalf("oversize request reached accounting or unclear rejection: %d %s", w.Code, w.Body)
					}
					return
				}
				if w.Code != 200 || !strings.Contains(w.Body.String(), "response.completed") || state.reserveCalls != 1 || state.chatCalls != 1 || !bytes.Equal(state.reserveBody, state.chatBody) {
					t.Fatalf("status %d, reservations %d, upstream %d: %.200s", w.Code, state.reserveCalls, state.chatCalls, w.Body)
				}
				var f struct {
					Model         string
					Messages      []struct{ Role, Content string }
					StreamOptions struct {
						Usage bool `json:"include_usage"`
					} `json:"stream_options"`
				}
				if json.Unmarshal(state.chatBody, &f) != nil || f.Model != "up/model" || !f.StreamOptions.Usage || len(f.Messages) != 3 || f.Messages[1].Role != "tool" || f.Messages[1].Content != text || f.Messages[2].Content != "continue" {
					t.Fatal("forwarded request was truncated or changed")
				}
			})
		}
	}
}

func TestAgentBodyReadFailuresAndLimits(t *testing.T) {
	for _, path := range []string{"/v1/responses", "/v1/messages", "/v1/chat/completions"} {
		const limit = 8 << 20
		for _, tc := range []struct {
			name   string
			length int
			reader io.Reader
			status int
		}{
			{"declared oversize", limit + 1, iotest.ErrReader(io.ErrUnexpectedEOF), 413},
			{"actual oversize", -1, strings.NewReader(strings.Repeat(" ", limit+1)), 413},
			{"truncated", 200, iotest.ErrReader(io.ErrUnexpectedEOF), 400},
			{"timeout", -1, iotest.ErrReader(os.ErrDeadlineExceeded), 408},
		} {
			h, key, state := newCompat(t)
			r := httptest.NewRequest("POST", path, tc.reader)
			r.ContentLength = int64(tc.length)
			r.RemoteAddr = "192.168.8.10:31211"
			r.Header.Set("Authorization", "Bearer "+key)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if tc.status == 413 {
				var envelope struct {
					Error struct{ Type, Code string }
				}
				if json.Unmarshal(w.Body.Bytes(), &envelope) != nil {
					t.Fatal("expected a JSON error")
				}
				wantType := map[string]string{"/v1/chat/completions": "edge_error", "/v1/responses": "invalid_or_oversize_body", "/v1/messages": "invalid_request_error"}
				if envelope.Error.Type != wantType[path] || path != "/v1/messages" && envelope.Error.Code != "invalid_or_oversize_body" {
					t.Errorf("incompatible rejection for %s: %s", path, w.Body)
				}
				want := fmt.Sprintf("%d bytes", limit+1)
				if tc.length < 0 {
					want = fmt.Sprintf("more than %d bytes", limit)
				}
				if !strings.Contains(w.Body.String(), want) || !strings.Contains(w.Body.String(), path) {
					t.Errorf("missing size or path %s", w.Body)
				}
			}
			if w.Code != tc.status || state.reserveCalls != 0 || state.chatCalls != 0 || len(h.slots) != 0 {
				t.Errorf("%s %s: status %d expected %d", path, tc.name, w.Code, tc.status)
			}
		}
	}
}

func TestLargeRequestsRequireValidBindingBeforeAndAfterUpload(t *testing.T) {
	for _, path := range []string{"/v1/responses", "/v1/chat/completions", "/v1/messages"} {
		for _, chunked := range []bool{true, false} {
			for _, initiallyRevoked := range []bool{true, false} {
				h, key, state := newCompat(t)
				state.grant.Revoked = initiallyRevoked
				body, _ := longAgentBody(path, (256<<10)+1)
				src := strings.NewReader(body)
				r := httptest.NewRequest("POST", path, src)
				if chunked {
					r.ContentLength = -1
				}
				r.RemoteAddr = "192.168.8.10:31211"
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Authorization", "Bearer "+key)
				lookup := h.lookup
				h.lookup = func(ctx context.Context, addr netip.Addr, hash Digest) (Station, Grant) {
					if src.Len() == 0 {
						state.grant.Revoked = true
					}
					return lookup(ctx, addr, hash)
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != 401 || state.reserveCalls != 0 || state.chatCalls != 0 || (src.Len() == len(body)) != initiallyRevoked {
					t.Fatalf("revoked=%t, unread=%d, status=%d", initiallyRevoked, src.Len(), w.Code)
				}
			}
		}
	}
}

func TestResponsesInputLimitCountsAllItemsIncludingReasoning(t *testing.T) {
	for _, n := range []int{1, 2, 511, 512, 513, 32768} {
		body := `{"model":"model","input":[` + strings.Repeat(`{"type":"reasoning"},`, n-1) + `{"role":"user","content":[{"type":"input_text","text":"hi"}]}]}`
		if (responsesRequest([]byte(body)) != nil) != (n <= 512) {
			t.Fatal(n)
		}
	}
}

func longAgentBody(path string, size int) (string, string) {
	if path == "/v1/responses" {
		return codexBody(size)
	}
	head := `{"model":"model","max_tokens":1024,"temperature":0.25,"top_p":0.9,"reasoning_effort":"high","thinking":{"type":"enabled","budget_tokens":512},"messages":[{"role":"user","content":"next"},{"role":"assistant","content":[{"type":"tool_use","id":"c1","name":"read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":"`
	tail := `"}]}],"tools":[{"name":"read","input_schema":{"type":"object"}}]}`
	if path == "/v1/chat/completions" {
		head = `{"model":"model","max_tokens":1024,"temperature":0.25,"top_p":0.9,"reasoning_effort":"high","thinking":{"type":"enabled","budget_tokens":512},"messages":[{"role":"user","content":"next"},{"role":"assistant","tool_calls":[{"type":"function","id":"c1","function":{"name":"read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"`
		tail = `"}],"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object"}}}]}`
	}
	n := size - len(head) - len(tail)
	const word = "工具输出 🧰 "
	text := strings.Repeat(word, n/len(word)) + strings.Repeat("x", n%len(word))
	return head + text + tail, text
}

func TestChatAndMessagesAcceptLongToolResultsWithoutTruncation(t *testing.T) {
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		for _, size := range []int{256 << 10, (256 << 10) + 1, 512 << 10, (4 << 20) + 1, 8 << 20, (8 << 20) + 1} {
			for _, chunked := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%d/chunked=%t", strings.TrimPrefix(path, "/v1/"), size, chunked), func(t *testing.T) {
					h, key, state := newCompat(t)
					data, want := longAgentBody(path, size)
					state.upstream = func(json.RawMessage) (*http.Response, error) {
						return jsonUpstream(200, `{"id":"test","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`), nil
					}
					req := httptest.NewRequest("POST", path, strings.NewReader(data))
					req.RemoteAddr = "192.168.8.10:31119"
					req.Header.Set("Authorization", "Bearer "+key)
					req.Header.Set("Content-Type", "application/json")
					if chunked {
						req.ContentLength = -1
						req.TransferEncoding = []string{"chunked"}
					}
					w := httptest.NewRecorder()
					h.ServeHTTP(w, req)
					if size > 8<<20 {
						if w.Code != 413 || !strings.Contains(w.Body.String(), "8 MiB") || state.reserveCalls != 0 || state.chatCalls != 0 {
							t.Fatalf("invalid overflow handling: %d %.200s", w.Code, w.Body)
						}
						return
					}
					if w.Code != 200 || state.reserveCalls != 1 || state.chatCalls != 1 || !bytes.Equal(state.reserveBody, state.chatBody) {
						t.Fatalf("expected one identical reservation and upstream call, got %d %d %d %.200s", state.reserveCalls, state.chatCalls, w.Code, w.Body)
					}
					var sent struct {
						Model    string
						Messages []struct {
							Role, Content string
							ID            string `json:"tool_call_id"`
						}
						Tools    []chatTool
						Effort   string `json:"reasoning_effort"`
						Thinking struct {
							Type   string
							Budget int `json:"budget_tokens"`
						}
						Temperature float64
						TopP        float64 `json:"top_p"`
						Max         int     `json:"max_tokens"`
					}
					if json.Unmarshal(state.chatBody, &sent) != nil || sent.Model != "up/model" || len(sent.Messages) != 3 || sent.Messages[2].Content != want || sent.Messages[2].Role != "tool" || sent.Messages[2].ID != "c1" || len(sent.Tools) != 1 || sent.Tools[0].Function.Name != "read" {
						t.Fatal("tool history or model route lost")
					}
					if sent.Effort != "high" || sent.Thinking.Type != "enabled" || sent.Thinking.Budget != 512 || sent.Temperature != 0.25 || sent.TopP != 0.9 || sent.Max != 1024 {
						t.Fatal("lost inference parameters")
					}
				})
			}
		}
	}
}

func TestCompatibilityKeepsExplicitGenerationOptionsAndRejectsConflicts(t *testing.T) {
	for _, tc := range []struct {
		base, nested string
		convert      func([]byte) *chatRequest
	}{
		{`{"model":"model","input":"test","text":{"verbosity":"low"}`, "reasoning", responsesRequest},
		{`{"model":"model","messages":[{"role":"user","content":"test"}],"max_tokens":500`, "output_config", messagesRequest},
	} {
		for field, value := range map[string]string{"temperature": "0", "top_p": "0.7", "top_k": "5", "frequency_penalty": "-1", "presence_penalty": "0", "repetition_penalty": "1.05", "min_p": "0.1", "seed": "9007199254740993", "thinking_budget": "1024", "enable_thinking": "false", "thinking": `{"type":"disabled"}`} {
			for _, effort := range []string{"low", "medium", "high"} {
				body := fmt.Sprintf(`%s,"%s":{"effort":"%s"},"%s":%s}`, tc.base, tc.nested, effort, field, value)
				c := tc.convert([]byte(body))
				if c == nil || string(c.fields[field]) != value || string(c.fields["reasoning_effort"]) != `"`+effort+`"` || c.fields[tc.nested] != nil {
					t.Fatal(tc.nested, effort, field, value)
				}
				if tc.nested == "reasoning" && string(c.fields["verbosity"]) != `"low"` {
					t.Fatal("verbosity lost")
				}
			}
			if tc.convert([]byte(tc.base+`,"`+field+`":"invalid"}`)) != nil {
				t.Fatal("invalid type", field)
			}
		}
		for _, direct := range []string{"low", "high"} {
			data := fmt.Sprintf(`%s,"%s":{"effort":"high"},"reasoning_effort":"%s"}`, tc.base, tc.nested, direct)
			if (tc.convert([]byte(data)) != nil) != (direct == "high") {
				t.Fatal("conflicting effort", tc.nested, direct)
			}
		}
		c := tc.convert([]byte(tc.base + `}`))
		if c == nil || c.fields["thinking"] != nil || c.fields["reasoning_effort"] != nil || c.fields["enable_thinking"] != nil {
			t.Fatal("added unspecified reasoning setting")
		}
	}
}

func TestMessageCountLimitBoundsDecodingWork(t *testing.T) {
	for name, convert := range map[string]func([]byte) *chatRequest{"chat": payload, "messages": messagesRequest, "responses": responsesRequest} {
		t.Run(name, func(t *testing.T) {
			prefix := `{"model":"m","max_tokens":12,"messages":[`
			if name == "responses" {
				prefix = `{"model":"m","input":[`
			}
			measure := func(n int) float64 {
				data := []byte(prefix + strings.Repeat(`{"role":"user","content":"ok"},`, n-1) + `{"role":"user","content":"ok"}]}`)
				return testing.AllocsPerRun(1, func() {
					if (convert(data) != nil) != (n <= 512) {
						t.Fatalf("unexpected acceptance for %d messages", n)
					}
				})
			}
			measure(512)
			firstRejected := measure(513)
			if many := measure(32768); many > firstRejected*2 {
				t.Fatalf("allocations after message limit grew from %.0f to %.0f", firstRejected, many)
			}
		})
	}
}
