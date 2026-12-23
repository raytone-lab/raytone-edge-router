// Package agentapi serves the two OpenAI endpoints exposed to LAN Agents.
package agentapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	"github.com/raytone-lab/raytone-edge-router/internal/modelinfo"
)

// Binding survives a reconnect, but not a Wi-Fi credential rotation.
type Binding struct{ Account, CredentialVersion, Device string }
type Grant struct {
	Binding
	Expires time.Time
	Revoked bool
}

type Station struct {
	Binding
	Identity        gateway.Identity
	Active, Enabled bool
	GatewayKey      string
	Models          map[string]bool
	Client          string
	ClientVersion   string
	Endpoint        string
}

type Digest = [sha256.Size]byte

// Lookup must consult fresh AP authorization and anti-spoofing state for the
// actual TCP peer, independent of the grant. Never infer a station from a key.
type Lookup func(context.Context, netip.Addr, Digest) (Station, Grant)

// Meter reserves the account balance before forwarding. Each reservation gets
// its own upstream correlation ID, linked locally to the wireless session.
type Meter func(context.Context, Station, string, json.RawMessage) (string, int)

const streamIdle = 2 * time.Minute
const preauthorizeAboveBytes = 256 << 10
const maxAgentRequestBytes = 8 << 20

const MaxConcurrent = gateway.MaxModelRequests
const MaxConcurrentPerDevice = 4
const maxInFlightBytes = 16 << 20
const maxConversionBytes = 32 << 20

type Handler struct {
	Reserve           Meter
	RateLimited       func(requestID string)
	PlaygroundRelease func(requestID string)
	lookup            Lookup
	accept            func(*http.Request, string) bool
	slots             chan struct{}
	capacityMu        sync.Mutex
	activeByDevice    map[string]int
	inFlightBytes     int64
	conversionBytes   int64
	list              func(context.Context, string, gateway.Identity) (*http.Response, error)
	chat              func(context.Context, string, gateway.Identity, json.RawMessage) (*http.Response, error)
}

func newHandler(lookup Lookup, accept func(*http.Request, string) bool) *Handler {
	return &Handler{
		lookup:         lookup,
		accept:         accept,
		slots:          make(chan struct{}, MaxConcurrent),
		activeByDevice: make(map[string]int),
		list:           gateway.Models,
		chat:           gateway.Completions,
	}
}

type requestSlot struct {
	handler   *Handler
	binding   Binding
	bytes     int64
	converted int64
}

func (h *Handler) trySlot() *requestSlot {
	select {
	case h.slots <- struct{}{}:
		return &requestSlot{handler: h}
	default:
		return nil
	}
}

func (s *requestSlot) bind(binding Binding) bool {
	h := s.handler
	h.capacityMu.Lock()
	defer h.capacityMu.Unlock()
	if binding.Device == "" || s.binding.Device != "" || h.activeByDevice[binding.Device] >= MaxConcurrentPerDevice {
		return false
	}
	h.activeByDevice[binding.Device]++
	s.binding = binding
	return true
}

func (s *requestSlot) charge(n int64) bool {
	h := s.handler
	h.capacityMu.Lock()
	defer h.capacityMu.Unlock()
	if n < 0 || n > maxInFlightBytes-h.inFlightBytes {
		return false
	}
	h.inFlightBytes += n
	s.bytes += n
	return true
}

func (s *requestSlot) chargeConversion(n int64) bool {
	h := s.handler
	h.capacityMu.Lock()
	defer h.capacityMu.Unlock()
	if n < 0 || n > maxConversionBytes-h.conversionBytes {
		return false
	}
	h.conversionBytes += n
	s.converted += n
	return true
}

func (s *requestSlot) release() {
	h := s.handler
	h.capacityMu.Lock()
	h.inFlightBytes -= s.bytes
	h.conversionBytes -= s.converted
	if device := s.binding.Device; device != "" {
		h.activeByDevice[device]--
		if h.activeByDevice[device] == 0 {
			delete(h.activeByDevice, device)
		}
	}
	h.capacityMu.Unlock()
	<-h.slots
}

func fail(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": reason, "type": "edge_error", "code": reason}})
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	path := r.URL.EscapedPath()
	proto := protoChat
	switch path {
	case "/v1/models", "/v1/chat/completions":
		if r.URL.RawQuery != "" {
			fail(w, 404, "unknown_endpoint")
			return
		}
	case "/v1/responses":
		if r.URL.RawQuery != "" {
			fail(w, 404, "unknown_endpoint")
			return
		}
		proto = protoResponses
	case "/v1/messages":
		if r.URL.RawQuery != "" {
			query, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil || len(query) != 1 || len(query["beta"]) != 1 || query["beta"][0] != "true" {
				fail(w, 404, "unknown_endpoint")
				return
			}
		}
		proto = protoMessages
	default:
		fail(w, 404, "unknown_endpoint")
		return
	}
	list := path == "/v1/models"
	method := "POST"
	if list {
		method = "GET"
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		failProtocol(w, proto, 405, "wrong_method")
		return
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		failProtocol(w, proto, 401, "invalid_api_key")
		return
	}
	token, authorized := h.credential(r, proto)
	if !authorized {
		failProtocol(w, proto, 401, "invalid_api_key")
		return
	}
	slot := h.trySlot()
	if slot == nil {
		failProtocol(w, proto, http.StatusTooManyRequests, "edge_busy")
		return
	}
	defer slot.release()
	addr, digest := peer.Addr().Unmap(), sha256.Sum256([]byte(token))
	var chat *chatRequest
	timeout := streamIdle
	if !list {
		typ, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || typ != "application/json" || r.Header.Get("Content-Encoding") != "" {
			failProtocol(w, proto, 415, "json_required")
			return
		}
		if r.ContentLength <= maxAgentRequestBytes && (r.ContentLength < 0 || r.ContentLength > preauthorizeAboveBytes) {
			if _, ok := slot.authorize(r.Context(), w, proto, addr, digest); !ok {
				return
			}
		}
		data, ok := slot.readAgentBody(w, r, proto)
		if !ok {
			return
		}
		switch proto {
		case protoChat:
			chat = payload(data)
		case protoResponses:
			chat = responsesRequest(data)
		case protoMessages:
			chat = messagesRequest(data)
		}
		if chat == nil {
			reason := "invalid_chat_request"
			if proto == protoResponses {
				reason = "invalid_responses_request"
			} else if proto == protoMessages {
				reason = "invalid_request_error"
			}
			failProtocol(w, proto, 400, reason)
			return
		}
		timeout = max(streamIdle, 30*time.Minute*time.Duration(chat.output)/maxOutputTokens)
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	st, ok := slot.authorize(ctx, w, proto, addr, digest)
	if !ok {
		return
	}
	routes := Routes(st.Models)
	var resp *http.Response
	var stalled *time.Timer
	if list {
		resp, err = h.list(ctx, st.GatewayKey, st.Identity)
	} else {
		route := routes[chat.model]
		if route == "" {
			failProtocol(w, proto, 403, "model_forbidden")
			return
		}
		if strings.HasPrefix(route, "auto/") {
			// Magpie only lists this group if the caller key covers all members.
			catalog, e := h.list(ctx, st.GatewayKey, st.Identity)
			if e != nil {
				failProtocol(w, proto, 503, "gateway_unavailable")
				return
			}
			if catalog.StatusCode != http.StatusOK {
				defer catalog.Body.Close()
				if proto == protoChat {
					relay(w, catalog, nil)
				} else {
					relayCompatError(w, proto, catalog, nil)
				}
				return
			}
			ids := readModels(catalog.Body)
			catalog.Body.Close()
			if _, allowed := ids[route]; !allowed {
				failProtocol(w, proto, 403, "model_forbidden")
				return
			}
		}
		chat.fields["model"], _ = json.Marshal(route)
		body, e := json.Marshal(chat.fields)
		if e != nil {
			failProtocol(w, proto, 400, "invalid_chat_request")
			return
		}
		if h.Reserve != nil {
			st.Client, st.ClientVersion = IdentifyClient(r)
			st.Endpoint = path
			id, status := h.Reserve(ctx, st, route, body)
			if status != 0 {
				failProtocol(w, proto, status, map[int]string{403: "policy_changed", 429: "daily_budget", 503: "ledger_unavailable"}[status])
				return
			}
			st.Identity.Session = id
		}
		if timeout > streamIdle {
			// Override the server's short write timeout only for this response.
			deadline, _ := ctx.Deadline()
			http.NewResponseController(w).SetWriteDeadline(deadline.Add(10 * time.Second))
			if chat.stream {
				stalled = time.AfterFunc(streamIdle, cancel)
				defer stalled.Stop()
			}
		}
		resp, err = h.chat(ctx, st.GatewayKey, st.Identity, body)
	}
	if err != nil {
		failProtocol(w, proto, 503, "gateway_unavailable")
		return
	}
	defer resp.Body.Close()
	if !list && h.Reserve != nil && h.RateLimited != nil && resp.StatusCode == http.StatusTooManyRequests {
		h.RateLimited(st.Identity.Session)
	}
	if list && resp.StatusCode == http.StatusOK {
		models(w, resp.Body, routes)
		return
	}
	if proto == protoChat {
		relay(w, resp, stalled)
		return
	}
	if resp.StatusCode != http.StatusOK {
		relayCompatError(w, proto, resp, chat)
		return
	}
	chat.chargeConversion = slot.chargeConversion
	if chat.stream {
		if mediaType(resp.Header) != "text/event-stream" {
			body := readSome(resp.Body, maxErrorBody)
			msg, typ := upstreamErrorMessage(body)
			if strings.TrimSpace(string(body)) == "" {
				msg = "invalid_upstream_stream"
			}
			writeCompatError(w, proto, http.StatusBadGateway, resp.Header, scrubRoute(chat, msg), typ)
			return
		}
		chat.finishStream = func() {
			stop := time.AfterFunc(10*time.Second, cancel)
			defer stop.Stop()
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		}
		if proto == protoResponses {
			streamResponses(w, resp, chat, stalled)
		} else {
			streamMessages(w, resp, chat, stalled)
		}
		return
	}
	if proto == protoResponses {
		serveResponses(w, resp, chat)
	} else {
		serveMessages(w, resp, chat)
	}
}

func (slot *requestSlot) authorize(ctx context.Context, w http.ResponseWriter, proto protocol, peer netip.Addr, digest Digest) (Station, bool) {
	st, g := slot.handler.lookup(ctx, peer, digest)
	if g.Revoked || !time.Now().Before(g.Expires) || g.Account == "" || g.CredentialVersion == "" {
		failProtocol(w, proto, 401, "invalid_api_key")
		return Station{}, false
	}
	if !st.Active || g.Device == "" || st.Binding != g.Binding || st.Identity.Session == "" || !st.Identity.Address.IsGlobalUnicast() {
		failProtocol(w, proto, 403, "wifi_binding_required")
		return Station{}, false
	}
	if !st.Enabled || st.GatewayKey == "" || len(st.Models) == 0 {
		failProtocol(w, proto, 403, "model_forbidden")
		return Station{}, false
	}
	if slot.binding.Device != "" && slot.binding != st.Binding {
		failProtocol(w, proto, http.StatusForbidden, "policy_changed")
		return Station{}, false
	}
	if slot.binding.Device == "" && !slot.bind(st.Binding) {
		failProtocol(w, proto, http.StatusTooManyRequests, "device_busy")
		return Station{}, false
	}
	return st, true
}

var errBodyCapacity = errors.New("request body capacity exhausted")

type chargedReader struct {
	input  io.Reader
	charge func(int64) bool
}

func (r chargedReader) Read(p []byte) (int, error) {
	n, err := r.input.Read(p)
	if n > 0 && !r.charge(int64(n)) {
		return 0, errBodyCapacity
	}
	return n, err
}

func (slot *requestSlot) readAgentBody(w http.ResponseWriter, r *http.Request, proto protocol) ([]byte, bool) {
	const limit = maxAgentRequestBytes
	var body bytes.Buffer
	if r.ContentLength <= limit {
		var input io.Reader = http.MaxBytesReader(w, r.Body, limit)
		if r.ContentLength < 0 {
			input = chargedReader{input, slot.charge}
		} else if !slot.charge(r.ContentLength) {
			failProtocol(w, proto, http.StatusTooManyRequests, "body_capacity")
			return nil, false
		} else if r.ContentLength > 0 {
			body.Grow(int(r.ContentLength) + bytes.MinRead)
		}
		n, err := body.ReadFrom(input)
		var tooLarge *http.MaxBytesError
		switch {
		case errors.Is(err, errBodyCapacity):
			failProtocol(w, proto, http.StatusTooManyRequests, "body_capacity")
			return nil, false
		case errors.As(err, &tooLarge):
		case os.IsTimeout(err):
			failProtocol(w, proto, http.StatusRequestTimeout, "request_body_timeout")
			return nil, false
		case err != nil || r.ContentLength >= 0 && n != r.ContentLength:
			failProtocol(w, proto, http.StatusBadRequest, "incomplete_request_body")
			return nil, false
		default:
			return body.Bytes(), true
		}
	}
	size := fmt.Sprintf("more than %d", limit)
	if r.ContentLength > limit {
		size = fmt.Sprint(r.ContentLength)
	}
	message := fmt.Sprintf("%s request body exceeds %d MiB (%s bytes). Compact the conversation or reduce tool output.", r.URL.EscapedPath(), limit>>20, size)
	writeCompatError(w, proto, http.StatusRequestEntityTooLarge, nil, message, "invalid_or_oversize_body")
	return nil, false
}

func (h *Handler) credential(r *http.Request, proto protocol) (string, bool) {
	auth := r.Header.Values("Authorization")
	if proto == protoMessages {
		keys := r.Header.Values("X-Api-Key")
		if len(auth) == 0 && len(keys) == 1 && keys[0] != "" {
			return keys[0], h.accept(r, keys[0])
		}
		if len(keys) != 0 {
			return "", false
		}
	}
	fields := strings.Fields(r.Header.Get("Authorization"))
	if len(auth) != 1 || len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || !h.accept(r, fields[1]) {
		return "", false
	}
	return fields[1], true
}

// Keep the upstream status and body, including non-JSON errors and SSE framing.
// Only client-facing response metadata may cross the gateway boundary.
func relay(w http.ResponseWriter, resp *http.Response, stalled *time.Timer) {
	header := w.Header()
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	header["Content-Type"] = nil // Don't sniff a missing upstream media type.
	copySafeHeaders(header, resp.Header)
	w.WriteHeader(resp.StatusCode)
	media, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	ctrl := http.NewResponseController(w)
	buf := make([]byte, 16<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if stalled != nil {
				stalled.Reset(streamIdle)
			}
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			if media == "text/event-stream" && ctrl.Flush() != nil {
				return
			}
		}
		if err == io.EOF {
			return
		}
		if err != nil {
			// After headers, a broken upstream must not look like a complete reply.
			panic(http.ErrAbortHandler)
		}
	}
}

func readModels(body io.Reader) map[string]modelinfo.Capabilities {
	var page struct {
		Data []modelinfo.Source
	}
	data, err := io.ReadAll(io.LimitReader(body, (512<<10)+1))
	if err != nil || len(data) > 512<<10 || json.Unmarshal(data, &page) != nil || page.Data == nil {
		return nil
	}
	ids := map[string]modelinfo.Capabilities{}
	for _, item := range page.Data {
		ids[item.ID] = item.Capabilities()
	}
	return ids
}
func models(w http.ResponseWriter, body io.Reader, routes map[string]string) {
	ids := readModels(body)
	if ids == nil {
		fail(w, 502, "invalid_catalogue")
		return
	}
	out := []modelinfo.Model{}
	for _, id := range slices.Sorted(maps.Keys(routes)) {
		if caps, ok := ids[routes[id]]; ok {
			out = append(out, modelinfo.Model{ID: id, Object: "model", Capabilities: caps})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": out})
}
