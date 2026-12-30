package main

import (
	"context"
	_ "embed"
	"html/template"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/pilot/console"
)

const lanURL = "http://" + lanAddress + "/"
const lanOrigin = "http://" + lanAddress
const windowsSetupPublisher = "Shenzhen iSoftStone Information Technology Company Limited"

var lanSubnet = netip.MustParsePrefix("192.168.8.0/24")

//go:embed landing.html
var userTemplate string

var landing = newLandingTemplate()

var designTokens = func() template.CSS {
	data, err := console.Assets.ReadFile("tokens.css")
	if err != nil {
		panic(err)
	}
	return template.CSS(data)
}()

func newLandingTemplate() *template.Template {
	page := template.Must(template.New("landing").Funcs(template.FuncMap{
		"number":           number,
		"routerLimit":      func() int { return agentapi.MaxConcurrent },
		"deviceLimit":      func() int { return agentapi.MaxConcurrentPerDevice },
		"windowsPublisher": func() string { return windowsSetupPublisher },
		"tokens":           func() template.CSS { return designTokens },
	}).Parse(userTemplate))
	for _, name := range []string{"raytone-international", "deepseek-color", "zhipu-color", "kimi-color", "qwen-color", "openai", "anthropic"} {
		data, err := console.Assets.ReadFile("logos/" + name + ".svg")
		if err != nil {
			panic(err)
		}
		_, body, found := strings.Cut(string(data), "<svg")
		if !found {
			panic("invalid console logo: " + name)
		}
		svg := "<svg" + body
		svg = strings.ReplaceAll(svg, "<style>", `<style nonce="{{.Nonce}}">`)
		svg = strings.ReplaceAll(svg, ` style="flex:none;line-height:1"`, "")
		template.Must(page.New(name).Parse(svg))
	}
	return page
}

func number(value int) string {
	s := strconv.Itoa(value)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

type modelRow struct {
	ID string
	usage
}

func (m modelRow) PlaygroundEligible() bool {
	return agentapi.PlaygroundTextModel(m.ID)
}

func (m modelRow) Mark() string {
	id := strings.ToLower(m.ID)
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	family, _, _ := strings.Cut(id, "-")
	switch family {
	case "deepseek", "glm", "kimi", "qwen", "gpt", "claude":
		return family
	case "k3", "k3.1":
		return "kimi"
	}
	if strings.HasPrefix(family, "qwen") && len(family) > 4 && family[4] >= '0' && family[4] <= '9' {
		return "qwen"
	}
	return ""
}

func (m modelRow) Initial() string {
	id := m.ID
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	r, size := utf8.DecodeRuneInString(id)
	if size == 0 {
		return "?"
	}
	return strings.ToUpper(string(r))
}

type userPage struct {
	Name, URL, Nonce string
	Platform         string
	Proof, View      string
	Limit, Left      int
	usage
	Welcome          bool
	SetupUnavailable bool
	Unverified       bool
	portalLocale
	Models []modelRow
	Other  usage
}

// Keep the endpoints exclusive to empty and untouched balances.
// Account limits are bounded at one billion tokens.
func (p userPage) RemainingPercent() string {
	if p.Limit <= 0 {
		return "—"
	}
	if p.Left <= 0 {
		return "0%"
	}
	if p.Left >= p.Limit {
		return "100%"
	}
	// Round to hundredths of a percent without rounding the balance itself.
	limit := int64(p.Limit)
	hundredths := (int64(p.Left)*10000 + limit/2) / limit
	switch hundredths {
	case 0:
		return "<0.01%"
	case 10000:
		return ">99.99%"
	}
	return strconv.FormatFloat(float64(hundredths)/100, 'f', -1, 64) + "%"
}

func (p userPage) LowBalance() bool {
	return p.Limit > 0 && int64(p.Left)*10 <= int64(p.Limit)
}

func (p userPage) QuotaExhausted() bool {
	return p.Limit > 0 && p.Used >= p.Limit
}

func (p userPage) QuotaPending() bool {
	return p.Limit > 0 && p.Left <= 0 && p.Used < p.Limit && p.Held > 0
}

func (p userPage) QuotaBlocked() bool {
	return p.QuotaExhausted() || p.QuotaPending()
}

func (p userPage) HasPlayableModels() bool {
	for _, model := range p.Models {
		if model.PlaygroundEligible() {
			return true
		}
	}
	return false
}

// Use the same accounting day and settled/reserved columns as the admin ledger.
// A removed model still contributes to the shared budget, but its ID stays private.
func (b *service) overview(ctx context.Context, st agentapi.Station, navigation bool) (userPage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.account(st.Account)
	if !st.Enabled || !st.Active || a == nil || a.KeyID != st.CredentialVersion || !a.WiFi || len(a.Models) == 0 {
		return userPage{}, nil
	}
	if !b.synced[a.ID] || !b.gatewayOK || !b.wirelessOK {
		return userPage{Unverified: true}, nil
	}
	rows, err := b.db.QueryContext(ctx, `SELECT model,count(*),coalesce(sum(used),0),coalesce(sum(reserved),0)
 FROM calls WHERE account=? AND day=? GROUP BY model`, a.ID, day(time.Now()))
	if err != nil {
		return userPage{}, err
	}
	defer rows.Close()
	page := userPage{Name: a.Name, URL: lanURL + "v1", Limit: a.Limit}
	byModel := map[string]usage{}
	for rows.Next() {
		var id string
		var u usage
		if err := rows.Scan(&id, &u.Requests, &u.Used, &u.Held); err != nil {
			return userPage{}, err
		}
		page.Requests += u.Requests
		page.Used += u.Used
		page.Held += u.Held
		name := agentapi.PublicID(id)
		total := byModel[name]
		byModel[name] = usage{total.Requests + u.Requests, total.Used + u.Used, total.Held + u.Held}
	}
	if err := rows.Err(); err != nil {
		return userPage{}, err
	}
	page.Left = max(0, page.Limit-page.Used-page.Held)
	page.Other = page.usage
	seen := map[string]bool{}
	for _, route := range a.Models {
		id := agentapi.PublicID(route)
		if seen[id] || !b.routeEnabled(route) {
			continue
		}
		seen[id] = true
		u := byModel[id]
		page.Models = append(page.Models, modelRow{id, u})
		page.Other.Requests -= u.Requests
		page.Other.Used -= u.Used
		page.Other.Held -= u.Held
	}
	// Keep active models first and use the public ID as a stable tie-breaker.
	slices.SortFunc(page.Models, func(a, b modelRow) int {
		if (a.Requests > 0) != (b.Requests > 0) {
			if a.Requests > 0 {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	now := time.Now()
	page.Welcome = b.pendingWelcome(st, now, probeStep)
	if page.Welcome {
		b.recordWelcome(st.Device, "page")
		if navigation && ctx.Err() == nil {
			b.pendingWelcome(st, now, navigationStep)
		}
	}
	return page, nil
}

func (b *service) resolve(ctx context.Context, ip netip.Addr) (agentapi.Station, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, s, err := b.collect(ctx)
	if err != nil {
		return agentapi.Station{}, err
	}
	return s.ForAddress(ip), nil
}
func (b *service) public(api http.Handler) http.Handler {
	if setupPackageDigests != "" {
		go setupDownloads()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL != nil && strings.HasPrefix(r.URL.EscapedPath(), "/setup-") {
			setupHandler(b.resolve, b.setupAllowed).ServeHTTP(w, r)
			return
		}
		peer, ok := lanPeer(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		switch r.URL.EscapedPath() {
		case "/welcome/seen":
			// Confirm visibility and release browsers without navigation headers.
			if r.Method != "POST" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Origin")+"/" != lanURL || r.Header.Get("X-Edge-Page") != "visible" || r.ContentLength != 0 {
				http.NotFound(w, r)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			b.welcomeRequest(ctx, peer, "visible")
			w.Header().Set("Cache-Control", "private, no-store")
			w.WriteHeader(http.StatusNoContent)
			return
		case "/capport":
			http.NotFound(w, r)
			return
		case "/playground":
			sender, _ := api.(playgroundSender)
			servePlayground(w, r, peer, b.playgroundStation, sender)
			return
		case "/":
			if r.Method != "GET" || r.URL.RawQuery != "" {
				http.NotFound(w, r)
				return
			}
		default:
			api.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		st, e := b.resolve(ctx, peer)
		var data userPage
		if e == nil {
			data, e = b.overview(ctx, st, documentNavigation(r))
		}
		locale := portalLanguage(r)
		platform := requestPlatform(r.UserAgent())
		nonce := token(16)
		w.Header().Set("Content-Language", locale.Lang())
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if e != nil || ctx.Err() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			landing.Execute(w, userPage{Unverified: true, portalLocale: locale, Platform: platform, Nonce: nonce})
			return
		}
		data.portalLocale = locale
		data.Platform = platform
		data.Nonce = nonce
		data.SetupUnavailable = len(data.Models) > 0 && len(setupDownloads()) == 0
		if len(data.Models) > 0 && ctx.Err() == nil {
			data.Proof, data.View = b.issuePlaygroundProof(st)
		}
		if data.Unverified {
			w.WriteHeader(http.StatusServiceUnavailable)
		} else if len(data.Models) == 0 {
			w.WriteHeader(http.StatusForbidden)
		}
		landing.Execute(w, data)
	})
}
