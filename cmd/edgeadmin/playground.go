package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

const (
	playgroundProofTTL   = 2 * time.Minute
	playgroundProofLimit = 256
	playgroundBodyLimit  = 16 << 10
)

type playgroundProof struct {
	account, keyID, device, session string
	issued, expires                 time.Time
}

type playgroundProofs struct {
	key     [32]byte
	entries map[string]playgroundProof
}

func (p *playgroundProofs) ensureKey() {
	var zero [32]byte
	if p.key == zero {
		rand.Read(p.key[:])
	}
	if p.entries == nil {
		p.entries = map[string]playgroundProof{}
	}
}

func (p *playgroundProofs) purge(now time.Time) {
	for token, proof := range p.entries {
		if !now.Before(proof.expires) {
			delete(p.entries, token)
		}
	}
}

func (p *playgroundProofs) issue(st agentapi.Station, now time.Time) string {
	p.purge(now)
	for len(p.entries) >= playgroundProofLimit {
		oldest := ""
		var at time.Time
		for key, proof := range p.entries {
			if oldest == "" || proof.issued.Before(at) {
				oldest, at = key, proof.issued
			}
		}
		if oldest == "" {
			break
		}
		delete(p.entries, oldest)
	}
	proofToken := token(18)
	for {
		if _, seen := p.entries[proofToken]; !seen {
			break
		}
		proofToken = token(18)
	}
	p.entries[proofToken] = playgroundProof{
		account: st.Account,
		keyID:   st.CredentialVersion,
		device:  st.Device,
		session: st.Identity.Session,
		issued:  now,
		expires: now.Add(playgroundProofTTL),
	}
	return proofToken
}

func (p *playgroundProofs) lookup(value string, now time.Time) (playgroundProof, bool) {
	p.purge(now)
	proof, ok := p.entries[value]
	return proof, ok
}

func (p *playgroundProofs) view(st agentapi.Station) string {
	mac := hmac.New(sha256.New, p.key[:])
	for _, field := range []string{st.Account, st.CredentialVersion, st.Device, st.Identity.Session} {
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(field)))
		mac.Write(size[:])
		mac.Write([]byte(field))
	}
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

func (b *service) playgroundReadyLocked(st agentapi.Station) bool {
	if !st.Active || !st.Enabled || st.Device == "" || st.Identity.Session == "" || !st.Identity.Address.IsGlobalUnicast() || len(st.Models) == 0 {
		return false
	}
	a := b.account(st.Account)
	if a == nil || a.KeyID != st.CredentialVersion || !a.WiFi || len(a.Models) == 0 || !b.synced[a.ID] || !b.gatewayOK || !b.wirelessOK {
		return false
	}
	return true
}

func (b *service) issuePlaygroundProof(st agentapi.Station) (string, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.playgroundReadyLocked(st) {
		return "", ""
	}
	b.proofs.ensureKey()
	now := time.Now()
	token := b.proofs.issue(st, now)
	return token, b.proofs.view(st)
}

func (b *service) playgroundStationLocked(proof playgroundProof, st agentapi.Station, peer netip.Addr) (int, string) {
	if !st.Active || !st.Enabled || st.Device == "" || st.Identity.Session == "" || st.Identity.Address != peer {
		return http.StatusForbidden, "not_authorized"
	}
	if st.Account != proof.account || st.CredentialVersion != proof.keyID || st.Device != proof.device || st.Identity.Session != proof.session {
		return http.StatusForbidden, "session_changed"
	}
	if !b.playgroundReadyLocked(st) {
		return http.StatusForbidden, "not_authorized"
	}
	return 0, ""
}

func (b *service) playgroundStation(ctx context.Context, peer netip.Addr, value string) (agentapi.Station, int, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	proof, ok := b.proofs.lookup(value, time.Now())
	if !ok {
		return agentapi.Station{}, http.StatusUnauthorized, "proof_invalid"
	}
	_, snapshot, err := b.collect(ctx)
	if err != nil || ctx.Err() != nil {
		return agentapi.Station{}, http.StatusServiceUnavailable, "resolve_failed"
	}
	st := snapshot.ForAddress(peer)
	if status, code := b.playgroundStationLocked(proof, st, peer); status != 0 {
		return agentapi.Station{}, status, code
	}
	return st, 0, ""
}

type playgroundInput struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type playgroundSender interface {
	Playground(context.Context, agentapi.Station, string, string) (agentapi.PlaygroundReply, int, string)
}

type playgroundVerify func(context.Context, netip.Addr, string) (agentapi.Station, int, string)

func playgroundJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func servePlayground(w http.ResponseWriter, r *http.Request, peer netip.Addr, verify playgroundVerify, sender playgroundSender) {
	header := w.Header()
	header.Set("Cache-Control", "private, no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	fail := func(status int, message string) {
		playgroundJSON(w, status, map[string]string{"error": message})
	}
	if verify == nil || sender == nil {
		fail(http.StatusNotFound, "当前连接无法使用模型试用。")
		return
	}
	if r.Method != http.MethodPost {
		header.Set("Allow", http.MethodPost)
		fail(http.StatusMethodNotAllowed, "请求方式无效。")
		return
	}
	if r.URL == nil || r.URL.EscapedPath() != "/playground" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.Fragment != "" || r.URL.IsAbs() {
		fail(http.StatusNotFound, "请求地址无效。")
		return
	}
	origins := r.Header.Values("Origin")
	if r.TLS != nil || r.Host != lanAddress || len(origins) != 1 || origins[0] != lanOrigin {
		fail(http.StatusForbidden, "请求来源无效。")
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		fail(http.StatusForbidden, "请求来源无效。")
		return
	}
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" && mode != "cors" && mode != "same-origin" {
		fail(http.StatusForbidden, "请求来源无效。")
		return
	}
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "empty" {
		fail(http.StatusForbidden, "请求来源无效。")
		return
	}
	if r.Header.Get("Purpose") != "" || r.Header.Get("Sec-Purpose") != "" {
		fail(http.StatusForbidden, "请求来源无效。")
		return
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		if err != nil || u.Scheme != "http" || u.Host != lanAddress || u.User != nil || u.Opaque != "" {
			fail(http.StatusForbidden, "请求来源无效。")
			return
		}
	}
	if len(r.Header.Values("Content-Encoding")) != 0 {
		fail(http.StatusUnsupportedMediaType, "请求格式无效。")
		return
	}
	types := r.Header.Values("Content-Type")
	if len(types) != 1 {
		fail(http.StatusUnsupportedMediaType, "请求格式无效。")
		return
	}
	media, _, err := mime.ParseMediaType(types[0])
	if err != nil || media != "application/json" {
		fail(http.StatusUnsupportedMediaType, "请求格式无效。")
		return
	}
	proofs := r.Header.Values("X-Edge-Playground")
	if len(proofs) != 1 || len(proofs[0]) < 16 || len(proofs[0]) > 128 {
		fail(http.StatusUnauthorized, "试用页面已失效，请刷新后重试。")
		return
	}
	if r.ContentLength > playgroundBodyLimit {
		fail(http.StatusRequestEntityTooLarge, "请求内容过大。")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, playgroundBodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(http.StatusRequestEntityTooLarge, "请求内容过大。")
		} else {
			fail(http.StatusBadRequest, "请求内容读取失败。")
		}
		return
	}
	if r.ContentLength >= 0 && int64(len(data)) != r.ContentLength {
		fail(http.StatusBadRequest, "请求内容不完整。")
		return
	}
	if !utf8.Valid(data) {
		fail(http.StatusBadRequest, "请输入有效的模型和问题，问题不超过 2000 个字符。")
		return
	}
	input, ok := decodePlaygroundInput(data)
	if !ok || strings.TrimSpace(input.Model) == "" || len(input.Model) > 256 || strings.TrimSpace(input.Prompt) == "" || !utf8.ValidString(input.Prompt) || utf8.RuneCountInString(input.Prompt) > agentapi.PlaygroundMaxPrompt {
		fail(http.StatusBadRequest, "请输入有效的模型和问题，问题不超过 2000 个字符。")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	st, status, code := verify(ctx, peer, proofs[0])
	cancel()
	if status != 0 {
		fail(status, playgroundMessage(code))
		return
	}
	reply, status, code := sender.Playground(r.Context(), st, input.Model, input.Prompt)
	if status != 0 && status != http.StatusOK {
		fail(status, playgroundMessage(code))
		return
	}
	playgroundJSON(w, http.StatusOK, reply)
}

func decodePlaygroundInput(data []byte) (playgroundInput, bool) {
	var input playgroundInput
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return input, false
	}
	seenModel, seenPrompt := false, false
	for decoder.More() {
		token, err = decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return input, false
		}
		var raw json.RawMessage
		if decoder.Decode(&raw) != nil {
			return input, false
		}
		switch key {
		case "model":
			if seenModel || json.Unmarshal(raw, &input.Model) != nil {
				return input, false
			}
			seenModel = true
		case "prompt":
			if seenPrompt || json.Unmarshal(raw, &input.Prompt) != nil {
				return input, false
			}
			seenPrompt = true
		default:
			return input, false
		}
	}
	token, err = decoder.Token()
	if err != nil || token != json.Delim('}') || decoder.Decode(new(any)) != io.EOF {
		return input, false
	}
	return input, seenModel && seenPrompt
}

func (b *service) playgroundRelease(id string) {
	if id == "" {
		return
	}
	_, err := b.db.Exec(`DELETE FROM calls
 WHERE id=? AND status='pending' AND code=0 AND used=0
 AND NOT EXISTS (SELECT 1 FROM records WHERE req=?)`, id, id)
	if err != nil {
		b.mu.Lock()
		b.gatewayOK = false
		b.mu.Unlock()
	}
}

func playgroundMessage(code string) string {
	switch code {
	case "proof_invalid":
		return "试用页面已失效，请刷新后重试。"
	case "session_changed", "not_authorized", "wifi_binding_required":
		return "当前连接或账号状态已变化，请确认 Wi-Fi 连接后刷新页面。"
	case "resolve_failed":
		return "暂时无法验证当前连接，请稍后重试。"
	case "model_forbidden", "policy_changed":
		return "该模型当前不可用，请重新选择模型。"
	case "daily_budget":
		return "今日额度不足，无法继续试用。"
	case "edge_busy", "rate_limited":
		return "当前试用请求较多，请稍后再试。"
	case "gateway_unavailable", "upstream_unavailable", "ledger_unavailable":
		return "模型服务暂时不可用，请稍后重试。"
	case "request_timeout":
		return "模型响应超时，请稍后重试。"
	case "upstream_error":
		return "模型响应异常，请稍后重试。"
	case "invalid_request":
		return "请输入有效的模型和问题。"
	}
	return "试用失败，请稍后重试。"
}
