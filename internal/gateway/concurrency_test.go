package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

func TestModelConnectionCapacity(t *testing.T) {
	for name, c := range map[string]*http.Client{"inference": inference, "completions": completions} {
		transport := c.Transport.(*http.Transport)
		if transport.MaxConnsPerHost != 128 || transport.MaxIdleConnsPerHost != 128 {
			t.Errorf("%s connections %d, idle %d", name, transport.MaxConnsPerHost, transport.MaxIdleConnsPerHost)
		}
	}
}

func TestBurstUsageAndRawRequestForwarding(t *testing.T) {
	prior := admin
	defer func() { admin = prior }()
	for _, cursor := range []string{"now", "after+row = 127", "start"} {
		admin = &http.Client{Transport: providerTransport(func(r *http.Request) (*http.Response, error) {
			q := r.URL.Query()
			if q.Get("cursor") != cursor || q.Get("limit") != "256" || r.Method != "GET" {
				t.Fatal(r.Method, q)
			}
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})}
		r, err := Usage(context.Background(), "test", cursor)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
	}
	for _, body := range []string{`{"text":"你好<>&","n":1}`, " \n[true, null, 7] ", `{"truncated":`, `{}{}`, "garbage"} {
		called := false
		c := &http.Client{Transport: providerTransport(func(r *http.Request) (*http.Response, error) {
			called = true
			raw, err := io.ReadAll(r.Body)
			if err != nil || r.Method != "POST" || string(raw) != body {
				t.Fatal(err, r.Method, string(raw))
			}
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})}
		r, err := send(context.Background(), c, "/chat/completions", "", json.RawMessage(body), nil)
		if called != json.Valid([]byte(body)) || called != (err == nil) {
			t.Fatal(body, called, err)
		}
		if r != nil {
			r.Body.Close()
		}
	}
}
