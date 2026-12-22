// Package gateway is the router-side client for the pinned Magpie HTTP surface.
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"
)

const MaxModelRequests = 32 * 4

const base = "http://127.0.0.1:3425/v1"
const keys = "/magpie/admin/gateway-keys"

// Ignore proxy environment and never send credentials to a redirect target.
func client(headerTimeout time.Duration, connections, idle int) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			MaxConnsPerHost:       connections,
			MaxIdleConnsPerHost:   idle,
			IdleConnTimeout:       15 * time.Second,
			ResponseHeaderTimeout: headerTimeout,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var admin = client(10*time.Second, 5, 0)
var inference = client(10*time.Second, MaxModelRequests, MaxModelRequests)

// Magpie allows 20 seconds for a provider catalog lookup. Keep that wait
// separate from the shorter policy and accounting requests.
var discovery = client(22*time.Second, 5, 0)

// Non-streaming completions can send headers only after generation. The
// caller's request context bounds the whole exchange, including the headers.
var completions = client(0, MaxModelRequests, MaxModelRequests)

type Identity struct {
	Address netip.Addr
	Session string
}

func send(ctx context.Context, c *http.Client, path, key string, payload any, who *Identity) (*http.Response, error) {
	var data []byte
	method := http.MethodGet
	if raw, ok := payload.(json.RawMessage); ok {
		if !json.Valid(raw) {
			return nil, errors.New("invalid JSON payload")
		}
		data = raw
		method = http.MethodPost
	} else if payload != nil {
		var err error
		data, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if who != nil {
		req.Header.Set("Accept-Encoding", "identity")
		if !who.Address.IsValid() || who.Address.IsLoopback() || who.Address.IsUnspecified() || who.Session == "" {
			return nil, errors.New("missing verified identity")
		}
		req.Header.Set("X-Forwarded-For", who.Address.String())
		req.Header.Set("X-Magpie-Session", who.Session)
	}
	return c.Do(req)
}

// Manage is internal only. Never accept action, payload or key directly from a browser.
func Manage(ctx context.Context, key, action string, body any) (*http.Response, error) {
	path := keys
	switch action {
	case "":
		if body != nil {
			return nil, errors.New("GET expected")
		}
	case "add-key", "models-key", "limit-key", "concurrency-key", "off-key", "on-key", "rotate-key":
		path += "/" + action
	default:
		return nil, errors.New("unsupported action")
	}
	return send(ctx, admin, path, key, body, nil)
}
func Usage(ctx context.Context, key, cursor string) (*http.Response, error) {
	return Page(ctx, key, cursor, 2*MaxModelRequests)
}
func Models(ctx context.Context, key string, who Identity) (*http.Response, error) {
	return send(ctx, inference, "/models", key, nil, &who)
}
func Chat(ctx context.Context, key string, who Identity, model, text string, stream bool) (*http.Response, error) {
	if key == "" || model == "" || len(text) > 65536 {
		return nil, errors.New("invalid chat parameters")
	}
	p := map[string]any{"model": model, "messages": []map[string]string{{"role": "user", "content": text}}, "stream": stream, "max_tokens": 512}
	if stream {
		p["stream_options"] = map[string]bool{"include_usage": true}
	}
	return send(ctx, inference, "/chat/completions", key, p, &who)
}
func Total(ctx context.Context, key string) (*http.Response, error) {
	return send(ctx, admin, "/magpie/usage/requests?period=all&limit=1", key, nil, nil)
}

// Page reads one bounded change set. The caller owns the cursor transaction.
func Page(ctx context.Context, key, cursor string, limit int) (*http.Response, error) {
	if limit < 1 || limit > 500 {
		return nil, errors.New("invalid page size")
	}
	return send(ctx, admin, "/magpie/usage/requests?limit="+strconv.Itoa(limit)+"&cursor="+url.QueryEscape(cursor), key, nil, nil)
}

// Completions forwards a validated Agent request with its generation deadline.
func Completions(ctx context.Context, key string, who Identity, body json.RawMessage) (*http.Response, error) {
	if key == "" || len(body) == 0 {
		return nil, errors.New("missing gateway credentials or request")
	}
	return send(ctx, completions, "/chat/completions", key, body, &who)
}
