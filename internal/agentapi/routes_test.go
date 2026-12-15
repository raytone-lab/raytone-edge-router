package agentapi

import (
	"context"
	"encoding/json"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestPublicRoutes(t *testing.T) {
	key, _, err := IssueProbeToken()
	if err != nil {
		t.Fatal(err)
	}
	b := Binding{"user", "wifi", "device"}
	st := Station{Binding: b, Identity: gateway.Identity{Address: netip.MustParseAddr("192.168.8.10"), Session: "trusted"}, Active: true, Enabled: true, GatewayKey: "private", Models: map[string]bool{"one/vendor/name": true, "two/vendor/name": false}}
	h := NewProbe(func(context.Context, netip.Addr, Digest) (Station, Grant) {
		return st, Grant{Binding: b, Expires: time.Now().Add(time.Minute)}
	})
	catalog := `{"data":[{"id":"one/vendor/name"},{"id":"two/vendor/name"},{"id":"x/bad"}]}`
	h.list = func(context.Context, string, gateway.Identity) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(catalog))}, nil
	}
	checkList := func(count int) {
		w := request(h, key, "GET", "/v1/models", "")
		s := w.Body.String()
		if w.Code != 200 || strings.Count(s, `"id":"vendor/name"`) != count || strings.Contains(s, "one/") || strings.Contains(s, "bad") || strings.Contains(s, "auto/") {
			t.Fatal(s)
		}
	}
	checkList(1)
	reserved, forwarded := 0, 0
	route := "one/vendor/name"
	h.Reserve = func(_ context.Context, _ Station, m string, _ json.RawMessage) (string, int) {
		reserved++
		if m != route {
			t.Fatal("wrong ledger route", m)
		}
		return "request", 0
	}
	stream := false
	h.chat = func(_ context.Context, _ string, id gateway.Identity, raw json.RawMessage) (*http.Response, error) {
		forwarded++
		if id.Session != "request" || !strings.Contains(string(raw), `"model":"`+route+`"`) || !strings.Contains(string(raw), `"content":"one/vendor/name"`) {
			t.Fatal(string(raw))
		}
		typ := "application/json"
		data := `{"model":"two/vendor/name","choices":[{"text":"one/vendor/name"}],"usage":{"total_tokens":17}}`
		if stream {
			typ = "text/event-stream"
			data = ": ping\r\n\r\ndata: " + data + "\r\n\r\ndata: [DONE]\n\n"
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {typ}}, Body: io.NopCloser(iotest.OneByteReader(strings.NewReader(data)))}, nil
	}
	post := func(m string, status int) {
		data, _ := json.Marshal(map[string]any{"model": m, "stream": stream, "messages": []map[string]string{{"role": "user", "content": "one/vendor/name"}}})
		w := request(h, key, "POST", "/v1/chat/completions", string(data))
		s := w.Body.String()
		if w.Code != status {
			t.Fatal(w.Code, s)
		}
		if status == 200 && (!strings.Contains(s, `"model":"vendor/name"`) || !strings.Contains(s, `"text":"one/vendor/name"`) || !strings.Contains(s, `"total_tokens":17`) || strings.Contains(s, "two/") || stream && !strings.HasSuffix(s, "data: [DONE]\n\n")) {
			t.Fatal(s)
		}
	}
	for _, bad := range []string{"two/vendor/name", "one/vendor/name", "auto/vendor/name", "group/name", "bad", "name"} {
		post(bad, 403)
	}
	post("vendor/name", 200)
	st.Models["two/vendor/name"] = true
	checkList(0)
	post("vendor/name", 403)
	route = "auto/vendor/name"
	catalog = `{"data":[{"id":"auto/vendor/name"},{"id":"one/vendor/name"}]}`
	stream = true
	checkList(1)
	post("vendor/name", 200)
	if reserved != 2 || forwarded != 2 {
		t.Fatal(reserved, forwarded)
	}
}
