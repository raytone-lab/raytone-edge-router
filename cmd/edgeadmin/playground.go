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
	"fmt"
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
	lang := portalLanguage(r)
	text := lang.T
	fail := func(status int, message string) {
		header.Set("Content-Language", lang.Lang())
		playgroundJSON(w, status, map[string]string{"error": message})
	}
	if verify == nil || sender == nil {
		fail(http.StatusNotFound, text("当前连接无法使用模型试用。", "Model playground is unavailable on this connection."))
		return
	}
	if r.Method != http.MethodPost {
		header.Set("Allow", http.MethodPost)
		fail(http.StatusMethodNotAllowed, text("请求方式无效。", "Invalid request method."))
		return
	}
	if r.URL == nil || r.URL.EscapedPath() != "/playground" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.Fragment != "" || r.URL.IsAbs() {
		fail(http.StatusNotFound, text("请求地址无效。", "Invalid request address."))
		return
	}
	origins := r.Header.Values("Origin")
	if r.TLS != nil || r.Host != lanAddress || len(origins) != 1 || origins[0] != lanOrigin {
		fail(http.StatusForbidden, text("请求来源无效。", "Invalid request origin."))
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		fail(http.StatusForbidden, text("请求来源无效。", "Invalid request origin."))
		return
	}
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" && mode != "cors" && mode != "same-origin" {
		fail(http.StatusForbidden, text("请求来源无效。", "Invalid request origin."))
		return
	}
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "empty" {
		fail(http.StatusForbidden, text("请求来源无效。", "Invalid request origin."))
		return
	}
	if r.Header.Get("Purpose") != "" || r.Header.Get("Sec-Purpose") != "" {
		fail(http.StatusForbidden, text("请求来源无效。", "Invalid request origin."))
		return
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		if err != nil || u.Scheme != "http" || u.Host != lanAddress || u.User != nil || u.Opaque != "" {
			fail(http.StatusForbidden, text("请求来源无效。", "Invalid request origin."))
			return
		}
	}
	if len(r.Header.Values("Content-Encoding")) != 0 {
		fail(http.StatusUnsupportedMediaType, text("请求格式无效。", "Invalid request format."))
		return
	}
	types := r.Header.Values("Content-Type")
	if len(types) != 1 {
		fail(http.StatusUnsupportedMediaType, text("请求格式无效。", "Invalid request format."))
		return
	}
	media, _, err := mime.ParseMediaType(types[0])
	if err != nil || media != "application/json" {
		fail(http.StatusUnsupportedMediaType, text("请求格式无效。", "Invalid request format."))
		return
	}
	proofs := r.Header.Values("X-Edge-Playground")
	if len(proofs) != 1 || len(proofs[0]) < 16 || len(proofs[0]) > 128 {
		fail(http.StatusUnauthorized, text("试用页面已失效，请刷新后重试。", "The playground page has expired. Refresh and try again."))
		return
	}
	if r.ContentLength > playgroundBodyLimit {
		fail(http.StatusRequestEntityTooLarge, text("请求内容过大。", "Request body is too large."))
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, playgroundBodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(http.StatusRequestEntityTooLarge, text("请求内容过大。", "Request body is too large."))
		} else {
			fail(http.StatusBadRequest, text("请求内容读取失败。", "Failed to read request body."))
		}
		return
	}
	if r.ContentLength >= 0 && int64(len(data)) != r.ContentLength {
		fail(http.StatusBadRequest, text("请求内容不完整。", "Incomplete request body."))
		return
	}
	invalidInput := text("请输入有效的模型和问题，问题不超过 2000 个字符。", fmt.Sprintf("Enter a valid model and question (up to %d characters).", agentapi.PlaygroundMaxPrompt))
	if !utf8.Valid(data) {
		fail(http.StatusBadRequest, invalidInput)
		return
	}
	input, ok := decodePlaygroundInput(data)
	if !ok || strings.TrimSpace(input.Model) == "" || len(input.Model) > 256 || strings.TrimSpace(input.Prompt) == "" || !utf8.ValidString(input.Prompt) || utf8.RuneCountInString(input.Prompt) > agentapi.PlaygroundMaxPrompt {
		fail(http.StatusBadRequest, invalidInput)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	st, status, code := verify(ctx, peer, proofs[0])
	cancel()
	if status != 0 {
		fail(status, playgroundMessage(lang, code))
		return
	}
	reply, status, code := sender.Playground(r.Context(), st, input.Model, input.Prompt)
	if status != 0 && status != http.StatusOK {
		fail(status, playgroundMessage(lang, code))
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

func playgroundMessage(lang portalLocale, code string) string {
	text := lang.T
	switch code {
	case "proof_invalid":
		return text("试用页面已失效，请刷新后重试。", "The playground page has expired. Refresh and try again.")
	case "session_changed", "not_authorized", "wifi_binding_required":
		return text("当前连接或账号状态已变化，请确认 Wi-Fi 连接后刷新页面。", "The connection or account state has changed. Check your Wi-Fi connection and refresh the page.")
	case "resolve_failed":
		return text("暂时无法验证当前连接，请稍后重试。", "Unable to verify this connection right now. Please try again later.")
	case "model_forbidden", "policy_changed":
		return text("该模型当前不可用，请重新选择模型。", "This model is currently unavailable. Select another model.")
	case "daily_budget":
		return text("今日额度不足，请查看页面上的当前可用 Token。", "Daily quota is insufficient. Check the available tokens on this page.")
	case "edge_busy":
		return text(
			fmt.Sprintf("整机已有 %d 个模型请求正在处理，请稍后再试。", agentapi.MaxConcurrent),
			fmt.Sprintf("The router is already handling %d model requests. Please try again later.", agentapi.MaxConcurrent),
		)
	case "device_busy":
		return text(
			fmt.Sprintf("这台终端已有 %d 个模型请求正在处理，请稍后再试。", agentapi.MaxConcurrentPerDevice),
			fmt.Sprintf("This device already has %d model requests in progress. Please try again later.", agentapi.MaxConcurrentPerDevice),
		)
	case "rate_limited":
		return text("当前试用请求较多，请稍后再试。", "Too many playground requests right now. Please try again later.")
	case "gateway_unavailable", "upstream_unavailable", "ledger_unavailable":
		return text("模型服务暂时不可用，请稍后重试。", "The model service is temporarily unavailable. Please try again later.")
	case "request_timeout":
		return text("模型响应超时，请稍后重试。", "The model response timed out. Please try again later.")
	case "upstream_error":
		return text("模型响应异常，请稍后重试。", "The model returned an invalid response. Please try again later.")
	case "invalid_request":
		return text("请输入有效的模型和问题。", "Enter a valid model and question.")
	}
	return text("试用失败，请稍后重试。", "Playground failed. Please try again later.")
}
