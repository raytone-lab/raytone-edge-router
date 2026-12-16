package main

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
)

const probeAddress = "192.168.8.1:18886"
const welcomeWindow = 30 * time.Second

// Only a fresh hostapd event can arm a prompt. Never persist the association,
// re-arm from a DHCP renewal, or restore it from the service handoff.
type welcome struct {
	session, key string
	until        time.Time
}

// One atomic, non-blocking write to a root-owned FIFO. The optional OpenWrt
// helper accepts only +/- and a canonical station MAC, never a URL or rule.
func notifyWelcome(mac string, enable bool) bool {
	fd, err := syscall.Open("/var/run/raytone-welcome/notify", syscall.O_WRONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)
	op := "-"
	if enable {
		op = "+"
	}
	line := []byte(op + mac + "\n")
	n, err := syscall.Write(fd, line)
	return err == nil && n == len(line)
}

// All state changes below run under service.mu. Keep a short quiet period on
// disconnect so a band handover does not generate another system prompt.
func (b *service) canWelcome(key string) bool {
	if !b.wirelessOK || !b.gatewayOK || b.providerEnabled == nil {
		return false
	}
	for _, a := range b.Owners {
		if a.KeyID == key && a.WiFi && b.synced[a.ID] {
			for _, m := range a.Models {
				if b.routeEnabled(m) {
					return true
				}
			}
		}
	}
	return false
}
func (b *service) startWelcome(mac string, j join, now time.Time) {
	if b.notify == nil || !b.canWelcome(j.key) {
		return
	}
	if b.welcomes == nil {
		b.welcomes = map[string]welcome{}
	}
	if last, ok := b.welcomes[mac]; ok && last.key == j.key && now.Before(last.until) {
		return
	}
	if b.notify(mac, true) {
		b.welcomes[mac] = welcome{j.session, j.key, now.Add(welcomeWindow)}
	}
}
func (b *service) stopWelcome(mac string, j join, now time.Time) {
	if w, ok := b.welcomes[mac]; ok && w.session == j.session && w.key == j.key {
		if now.Before(w.until) {
			b.notify(mac, false)
		}
		w.session = ""
		w.until = now.Add(10 * time.Second)
		b.welcomes[mac] = w
	}
}
func (b *service) sweepWelcomes(now time.Time) {
	for mac, w := range b.welcomes {
		if !now.Before(w.until) {
			delete(b.welcomes, mac)
			continue
		}
		if w.session != "" && !b.canWelcome(w.key) {
			b.stopWelcome(mac, join{session: w.session, key: w.key}, now)
		}
	}
}
func (b *service) pendingWelcome(st agentapi.Station, now time.Time, viewed bool) bool {
	if !st.Active || !st.Enabled || st.Device == "" || st.Account == "" || st.Identity.Session == "" || len(st.Models) == 0 || !b.canWelcome(st.CredentialVersion) {
		return false
	}
	for mac, w := range b.welcomes {
		if w.session != st.Identity.Session || w.key != st.CredentialVersion || !now.Before(w.until) {
			continue
		}
		if viewed {
			b.notify(mac, false)
			w.until = now
			b.welcomes[mac] = w
		}
		return true
	}
	return false
}

// Keep the probe origin isolated from the page and API. Return a constant
// location only. The LAN page verifies the visitor independently on every GET.
func systemProbe(r *http.Request) bool {
	if r.TLS != nil || r.Method != "GET" || r.URL.IsAbs() || r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 || r.Header.Get("Authorization") != "" {
		return false
	}
	path := r.URL.EscapedPath()
	switch strings.ToLower(strings.TrimSuffix(r.Host, ":80")) {
	case "captive.apple.com":
		return path == "/hotspot-detect.html"
	case "connectivitycheck.gstatic.com", "connectivitycheck.platform.hicloud.com", "connect.rom.miui.com":
		return path == "/generate_204" || path == "/gen_204"
	case "www.msftconnecttest.com":
		return path == "/connecttest.txt" || path == "/redirect"
	}
	return false
}
func (b *service) welcomeRequest(ctx context.Context, ip netip.Addr, viewed bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.welcomes) == 0 || ctx.Err() != nil {
		return false
	}
	_, s, err := b.collect(ctx)
	if err != nil || ctx.Err() != nil {
		return false
	}
	return b.pendingWelcome(s.ForAddress(ip), time.Now(), viewed)
}
func probeHandler(check func(context.Context, netip.Addr, bool) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err == nil && lanSubnet.Contains(peer.Addr()) && systemProbe(r) {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if check(ctx, peer.Addr(), false) {
				w.Header().Set("Location", lanURL)
				w.WriteHeader(http.StatusFound)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	})
}
