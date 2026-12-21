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
	const limit = 4 << 20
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
					if w.Code != 413 || !strings.Contains(w.Body.String(), "4 MiB") || state.reserveCalls != 0 || state.chatCalls != 0 {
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
		limit := 256 << 10
		if path == "/v1/responses" {
			limit = 4 << 20
		}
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
			if w.Code != tc.status || state.reserveCalls != 0 || state.chatCalls != 0 || len(h.slots) != 0 {
				t.Errorf("%s %s: status %d expected %d", path, tc.name, w.Code, tc.status)
			}
		}
	}
}

func TestLargeResponsesRequireValidBindingBeforeAndAfterUpload(t *testing.T) {
	for _, chunked := range []bool{true, false} {
		for _, initiallyRevoked := range []bool{true, false} {
			h, key, state := newCompat(t)
			state.grant.Revoked = initiallyRevoked
			body, _ := codexBody(maxAgentRequestBytes + 1)
			src := strings.NewReader(body)
			r := httptest.NewRequest("POST", "/v1/responses", src)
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

func TestResponsesInputLimitCountsAllItemsIncludingReasoning(t *testing.T) {
	for _, n := range []int{1, 2, 511, 512, 513, 32768} {
		body := `{"model":"model","input":[` + strings.Repeat(`{"type":"reasoning"},`, n-1) + `{"role":"user","content":[{"type":"input_text","text":"hi"}]}]}`
		if (responsesRequest([]byte(body)) != nil) != (n <= 512) {
			t.Fatal(n)
		}
	}
}
