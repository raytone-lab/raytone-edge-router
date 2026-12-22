package agentapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

func TestSharedModelConcurrency(t *testing.T) {
	for offset, accounts := range []int{1, 2, 4, 16, 32} {
		t.Run(fmt.Sprint(offset), func(t *testing.T) {
			st := playgroundTestStation()
			h := playgroundHandlerFor(st)
			key, _, err := IssueProbeToken()
			if err != nil {
				t.Fatal(err)
			}
			var reservations atomic.Int32
			h.Reserve = func(context.Context, Station, string, json.RawMessage) (string, int) {
				reservations.Add(1)
				return "request", 0
			}
			type flight struct {
				finish chan struct{}
				done   chan int
			}
			started := make(chan chan struct{})
			stop := make(chan struct{})
			defer close(stop)
			upstream := func() (*http.Response, error) {
				finish := make(chan struct{})
				select {
				case started <- finish:
					select {
					case <-finish:
					case <-stop:
					}
				case <-stop:
				}
				return jsonUpstream(503, `{"error":{"message":"unavailable"}}`), nil
			}
			h.chat = func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error) {
				return upstream()
			}
			h.list = func(context.Context, string, gateway.Identity) (*http.Response, error) { return upstream() }
			var flights []flight
			send := func(user, seq int, reason string) {
				t.Helper()
				station := st
				station.Account = fmt.Sprint(user % accounts)
				station.Device = fmt.Sprint(user)
				station.Identity.Session = fmt.Sprint(seq)
				h.lookup = func(context.Context, netip.Addr, Digest) (Station, Grant) {
					return station, Grant{Binding: station.Binding, Expires: time.Now().Add(time.Minute)}
				}
				done := make(chan int, 1)
				before := reservations.Load()
				kind := (seq + offset) % 5
				go func() {
					var status int
					var msg string
					if kind == 0 {
						_, status, msg = h.Playground(context.Background(), station, "model", "test")
					} else {
						endpoint := []struct{ method, path, body string }{
							{"POST", "/v1/chat/completions", `{"model":"model","messages":[{"role":"user","content":"hi"}]}`},
							{"POST", "/v1/responses", `{"model":"model","input":"hi","max_output_tokens":64}`},
							{"POST", "/v1/messages", messagesRequestBody()},
							{"GET", "/v1/models", ""},
						}[kind-1]
						w := request(h, key, endpoint.method, endpoint.path, endpoint.body)
						status, msg = w.Code, w.Body.String()
					}
					if reason != "" && !strings.Contains(msg, reason) {
						status = -1
					}
					done <- status
				}()
				select {
				case finish := <-started:
					flights = append(flights, flight{finish, done})
					if reason != "" {
						t.Fatalf("user %d reached gateway, wanted %s", user, reason)
					}
				case status := <-done:
					if reason == "" || status != 429 || reservations.Load() != before {
						t.Fatalf("user %d, call %d: got %d, wanted %q, reservations %d -> %d", user, seq, status, reason, before, reservations.Load())
					}
				case <-time.After(2 * time.Second):
					t.Fatal("request queued")
				}
			}
			release := func(i int) {
				f := flights[i]
				close(f.finish)
				if status := <-f.done; status != 503 {
					t.Fatalf("upstream status %d", status)
				}
				flights = append(flights[:i], flights[i+1:]...)
			}
			for user := 0; user < 32; user++ {
				for i := range 4 {
					send(user, 5*user+i, "")
				}
				if user < 31 {
					send(user, 5*user+4, "device_busy")
				}
			}
			send(32, 160, "edge_busy")
			release(offset)
			send(32, 161, "")
			send(33, 162, "edge_busy")
			for len(flights) > 0 {
				release(len(flights) - 1)
			}
			for i := range 4 {
				send(0, 163+i, "")
			}
			send(0, 167, "device_busy")
			for len(flights) > 0 {
				release(0)
			}
			if len(h.slots) != 0 || len(h.activeByDevice) != 0 || h.inFlightBytes != 0 {
				t.Fatal("leaked shared slot")
			}
		})
	}
}

func TestUploadBindingConcurrency(t *testing.T) {
	for _, path := range []string{"/v1/responses", "/v1/chat/completions", "/v1/messages"} {
		for change := range 4 {
			h, key, state := newCompat(t)
			original := h.lookup
			attempts := 0
			h.lookup = func(ctx context.Context, addr netip.Addr, d Digest) (Station, Grant) {
				st, grant := original(ctx, addr, d)
				attempts++
				if attempts == 2 {
					switch change {
					case 1:
						st.Account = "new"
					case 2:
						st.Device = "new"
					case 3:
						st.CredentialVersion = "new"
					}
					grant.Binding = st.Binding
				}
				return st, grant
			}
			state.upstream = func(json.RawMessage) (*http.Response, error) { return jsonUpstream(503, "busy"), nil }
			held := h.trySlot()
			if !held.bind(state.station.Binding) {
				t.Fatal("failed to bind slot")
			}
			body, _ := longAgentBody(path, preauthorizeAboveBytes+1)
			result := request(h, key, "POST", path, body)
			if attempts != 2 || len(h.slots) != 1 || len(h.activeByDevice) != 1 || h.activeByDevice[state.station.Device] != 1 {
				t.Fatalf("upload changed slot counts for %s: %v", path, h.activeByDevice)
			}
			if change != 0 && (result.Code != 403 || state.reserveCalls != 0 || state.chatCalls != 0) {
				t.Fatal("upload crossed accounts", result.Code)
			}
			if change == 0 && (result.Code != 503 || state.reserveCalls != 1 || state.chatCalls != 1) {
				t.Fatal("upload counted twice", result.Code)
			}
			held.release()
		}
	}
}

func TestRequestCapacityAcrossBodyFramingAndRelease(t *testing.T) {
	for _, size := range []int{1, 511, 512, 513, 4095, 65536, 131072, 262145} {
		for _, chunked := range []bool{true, false} {
			for _, spare := range []int{size - 1, size, size + 1} {
				h := newHandler(nil, nil)
				held := h.trySlot()
				if !held.charge(int64(maxInFlightBytes - spare)) {
					t.Fatal("initial charge")
				}
				slot := h.trySlot()
				req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(strings.Repeat("a", size)))
				if chunked {
					req.ContentLength = -1
				}
				w := httptest.NewRecorder()
				data, ok := slot.readAgentBody(w, req, protoChat)
				if ok != (spare >= size) || h.inFlightBytes > maxInFlightBytes || ok && (len(data) != size || slot.bytes != int64(size)) || !ok && (w.Code != 429 || !strings.Contains(w.Body.String(), "body_capacity")) {
					t.Fatal(size, chunked, spare, w.Code, slot.bytes)
				}
				slot.release()
				if h.inFlightBytes != held.bytes || !held.charge(int64(spare)) || held.charge(1) {
					t.Fatal("capacity leak")
				}
				held.release()
				if h.inFlightBytes != 0 {
					t.Fatal("capacity not restored")
				}
			}
		}
	}
}

func TestConversionCapacityFailsWithoutTruncatingSuccess(t *testing.T) {
	for _, endpoint := range []struct{ path, body, done string }{
		{"/v1/responses", `{"model":"model","input":"hello","max_output_tokens":128,"stream":true}`, "response.completed"},
		{"/v1/messages", `{"model":"model","messages":[{"role":"user","content":"hello"}],"max_tokens":128,"stream":true}`, "message_stop"},
	} {
		for _, stream := range []bool{false, true} {
			text := "abc你好"
			response := `{"id":"c","choices":[{"index":0,"message":{"role":"assistant","content":"` + text + `"},"finish_reason":"stop"}]}`
			size := len(response)
			if stream {
				size = len(text)
			}
			for _, spare := range []int{0, size - 1, size, size + 1} {
				h, key, state := newCompat(t)
				other := h.trySlot()
				if !other.chargeConversion(int64(maxConversionBytes - spare)) {
					t.Fatal("setup failed")
				}
				state.upstream = func(json.RawMessage) (*http.Response, error) {
					if !stream {
						return jsonUpstream(200, response), nil
					}
					return streamUpstream("data: " + `{"id":"c","choices":[{"index":0,"delta":{"content":"` + text + `"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"), nil
				}
				body := strings.Replace(endpoint.body, "true", fmt.Sprint(stream), 1)
				w := request(h, key, "POST", endpoint.path, body)
				raw := w.Body.String()
				if spare < size {
					if !strings.Contains(raw, "conversion_capacity") || strings.Contains(raw, endpoint.done) || !stream && w.Code != 503 {
						t.Fatalf("%s: %d %s", endpoint.path, w.Code, raw)
					}
				} else if w.Code != 200 || !strings.Contains(raw, text) || stream && !strings.Contains(raw, endpoint.done) {
					t.Fatalf("%s: %d %s", endpoint.path, w.Code, raw)
				}
				other.release()
				if h.conversionBytes != 0 || h.inFlightBytes != 0 || len(h.slots) != 0 {
					t.Fatal("leaked conversion charge")
				}
			}
		}
	}
}

func TestConvertedStreamsFinishTheGatewayResponseBeforeReleasingCapacity(t *testing.T) {
	for _, endpoint := range []struct{ path, body, done string }{
		{"/v1/responses", `{"model":"model","input":"hello","max_output_tokens":128,"stream":true}`, "response.completed"},
		{"/v1/messages", `{"model":"model","messages":[{"role":"user","content":"hello"}],"max_tokens":128,"stream":true}`, "message_stop"},
	} {
		for _, size := range []int{1, 7, 4096, 65535, 65536, 65537} {
			h, key, state := newCompat(t)
			tail := strings.NewReader(strings.Repeat("x", size))
			state.upstream = func(json.RawMessage) (*http.Response, error) {
				data := "data: " + `{"id":"c","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"
				resp := streamUpstream("")
				resp.Body = io.NopCloser(io.MultiReader(strings.NewReader(data), tail))
				return resp, nil
			}
			w := request(h, key, "POST", endpoint.path, endpoint.body)
			if tail.Len() != max(0, size-(64<<10)) || w.Code != 200 || !strings.Contains(w.Body.String(), endpoint.done) || strings.Contains(w.Body.String(), "xxxxx") || len(h.slots) != 0 || h.conversionBytes != 0 {
				t.Fatal(endpoint.path, size, tail.Len(), w.Code)
			}
		}
	}
}
