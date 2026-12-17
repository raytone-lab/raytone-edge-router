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

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/portal"
)

const lanURL = "http://" + lanAddress + "/"
const userURL = "https://" + address + "/"

var lanSubnet = netip.MustParsePrefix("192.168.8.0/24")

//go:embed landing.html
var userTemplate string

var landing = template.Must(template.New("landing").Funcs(template.FuncMap{"number": number}).Parse(userTemplate))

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
type userPage struct {
	Name, URL, Nonce string
	Limit, Left      int
	usage
	Welcome bool
	Models  []modelRow
	Other   usage
}

// Use the same accounting day and settled/reserved columns as the admin ledger.
// A removed model still contributes to the shared budget, but its ID stays private.
func (b *service) overview(ctx context.Context, st agentapi.Station, base string, navigation bool) (userPage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.account(st.Account)
	if !st.Enabled || !st.Active || a == nil || a.KeyID != st.CredentialVersion || !a.WiFi || len(a.Models) == 0 || !b.synced[a.ID] || !b.gatewayOK || !b.wirelessOK {
		return userPage{}, nil
	}
	rows, err := b.db.QueryContext(ctx, `SELECT model,count(*),coalesce(sum(used),0),coalesce(sum(reserved),0)
 FROM calls WHERE account=? AND day=? GROUP BY model`, a.ID, day(time.Now()))
	if err != nil {
		return userPage{}, err
	}
	defer rows.Close()
	page := userPage{Name: a.Name, URL: base + "v1", Limit: a.Limit}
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
	capport, err := portal.New(userURL, b.resolve)
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, host := userURL, address
		if r.TLS == nil {
			page, host = lanURL, lanAddress
		}
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !lanSubnet.Contains(peer.Addr().Unmap()) || r.Host != host || r.URL.IsAbs() || (r.Header.Get("Origin") != "" && r.Header.Get("Origin")+"/" != page) {
			http.NotFound(w, r)
			return
		}
		switch r.URL.EscapedPath() {
		case "/welcome/seen":
			// Confirm visibility and release browsers without navigation headers.
			if r.Method != "POST" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Origin")+"/" != page || r.Header.Get("X-Edge-Page") != "visible" || r.ContentLength != 0 {
				http.NotFound(w, r)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			b.welcomeRequest(ctx, peer.Addr().Unmap(), "visible")
			w.Header().Set("Cache-Control", "private, no-store")
			w.WriteHeader(http.StatusNoContent)
			return
		case "/capport":
			capport.ServeHTTP(w, r)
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
		st, e := b.resolve(ctx, peer.Addr().Unmap())
		var data userPage
		if e == nil {
			data, e = b.overview(ctx, st, page, documentNavigation(r))
		}
		data.Nonce = token(16)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+data.Nonce+"'; script-src 'nonce-"+data.Nonce+"'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if e != nil || ctx.Err() != nil {
			http.Error(w, "暂时无法读取账号，请稍后重试。", http.StatusServiceUnavailable)
			return
		}
		if len(data.Models) == 0 {
			w.WriteHeader(http.StatusForbidden)
		}
		landing.Execute(w, data)
	})
}
