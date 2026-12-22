package agentapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

func TestSharedModelConcurrency(t *testing.T) {
	for offset := 0; offset < 5; offset++ {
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
				station.Account = fmt.Sprint(user)
				station.Device = fmt.Sprint(seq)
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
			for user := 0; user < 4; user++ {
				send(user, 3*user, "")
				send(user, 3*user+1, "")
				if user < 3 {
					send(user, 3*user+2, "account_busy")
				}
			}
			send(4, 12, "edge_busy")
			release(offset)
			send(4, 13, "")
			send(5, 14, "edge_busy")
			for len(flights) > 0 {
				release(len(flights) - 1)
			}
			for i := 0; i < 2; i++ {
				send(0, 15+i, "")
			}
			send(0, 17, "account_busy")
			release(1)
			release(0)
			if len(h.slots) != 0 || len(h.activeByAccount) != 0 {
				t.Fatal("leaked shared slot")
			}
		})
	}
}

func TestUploadAccountConcurrency(t *testing.T) {
	for _, path := range []string{"/v1/responses", "/v1/chat/completions", "/v1/messages"} {
		for _, change := range []bool{false, true} {
			h, key, state := newCompat(t)
			original := h.lookup
			attempts := 0
			h.lookup = func(ctx context.Context, addr netip.Addr, d Digest) (Station, Grant) {
				st, grant := original(ctx, addr, d)
				attempts++
				if change && attempts == 2 {
					st.Account = "new"
					grant.Account = "new"
				}
				return st, grant
			}
			state.upstream = func(json.RawMessage) (*http.Response, error) { return jsonUpstream(503, "busy"), nil }
			held := h.trySlot()
			if !held.bind(state.station.Account) {
				t.Fatal("failed to bind slot")
			}
			body, _ := longAgentBody(path, preauthorizeAboveBytes+1)
			result := request(h, key, "POST", path, body)
			if attempts != 2 || len(h.slots) != 1 || len(h.activeByAccount) != 1 || h.activeByAccount[state.station.Account] != 1 {
				t.Fatalf("upload changed slot counts for %s: %v", path, h.activeByAccount)
			}
			if change && (result.Code != 403 || state.reserveCalls != 0 || state.chatCalls != 0) {
				t.Fatal("upload crossed accounts", result.Code)
			}
			if !change && (result.Code != 503 || state.reserveCalls != 1 || state.chatCalls != 1) {
				t.Fatal("upload counted twice", result.Code)
			}
			held.release()
		}
	}
}
