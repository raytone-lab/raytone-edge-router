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
	armed        bool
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

// Only the local control socket can read these bounded diagnostics. Keep
// no headers, URLs, credentials, raw station addresses or session identifiers.
type welcomeEvent struct {
	At     int64  `json:"at"`
	Device string `json:"device"`
	Event  string `json:"event"`
}

// All state changes below run under service.mu.
func (b *service) recordWelcome(id, event string) {
	if len(b.welcomeEvents) == 64 {
		copy(b.welcomeEvents, b.welcomeEvents[1:])
		b.welcomeEvents = b.welcomeEvents[:63]
	}
	b.welcomeEvents = append(b.welcomeEvents, welcomeEvent{time.Now().UnixMilli(), id, event})
}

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
	if b.notify == nil {
		return
	}
	for _, a := range b.Owners {
		if a.KeyID != j.key || !a.WiFi || len(a.Models) == 0 {
			continue
		}
		if b.welcomes == nil {
			b.welcomes = map[string]welcome{}
		}
		w := welcome{session: j.session, key: j.key, until: now.Add(welcomeWindow)}
		b.armWelcome(mac, w)
		return
	}
}

// Arm inline with authentication. If the helper or account sync is still
// starting, retry only within the original event window.
func (b *service) armWelcome(mac string, w welcome) {
	event := "waiting-sync"
	if b.canWelcome(w.key) {
		w.armed = b.notify(mac, true)
		event = "notify-failed"
		if w.armed {
			event = "notified"
		}
	}
	if _, exists := b.welcomes[mac]; !exists || w.armed {
		b.recordWelcome(deviceID(b.Salt, mac), event)
	}
	b.welcomes[mac] = w
}

func (b *service) stopWelcome(mac string, j join, now time.Time) {
	if w, ok := b.welcomes[mac]; ok && w.session == j.session && w.key == j.key {
		if w.armed {
			b.notify(mac, false)
		}
		event := "stopped"
		if !now.Before(w.until) {
			event = "expired"
		}
		b.recordWelcome(deviceID(b.Salt, mac), event)
		delete(b.welcomes, mac)
	}
}
func (b *service) sweepWelcomes(now time.Time) {
	for mac, w := range b.welcomes {
		if !now.Before(w.until) || (w.armed && !b.canWelcome(w.key)) {
			b.stopWelcome(mac, join{session: w.session, key: w.key}, now)
		} else if !w.armed && b.canWelcome(w.key) {
			b.armWelcome(mac, w)
		}
	}
}
func (b *service) pendingWelcome(st agentapi.Station, now time.Time, viewed bool) bool {
	if !st.Active || !st.Enabled || st.Device == "" || st.Account == "" || st.Identity.Session == "" || len(st.Models) == 0 || !b.canWelcome(st.CredentialVersion) {
		return false
	}
	for mac, w := range b.welcomes {
		if !w.armed || w.session != st.Identity.Session || w.key != st.CredentialVersion || !now.Before(w.until) {
			continue
		}
		if viewed {
			b.notify(mac, false)
			delete(b.welcomes, mac)
		}
		return true
	}
	return false
}

// Keep the probe origin isolated from the page and API. Return a constant
// location only. The LAN page verifies the visitor independently on every GET.
func systemProbe(r *http.Request) string {
	if r.TLS != nil || r.Method != "GET" || r.URL.IsAbs() || r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 || r.Header.Get("Authorization") != "" {
		return ""
	}
	path := r.URL.EscapedPath()
	switch strings.ToLower(strings.TrimSuffix(r.Host, ":80")) {
	case "captive.apple.com":
		if path == "/hotspot-detect.html" {
			return "apple"
		}
	case "connectivitycheck.gstatic.com", "connectivitycheck.platform.hicloud.com", "connect.rom.miui.com":
		if path == "/generate_204" || path == "/gen_204" {
			return "android"
		}
	case "www.msftconnecttest.com":
		if path == "/connecttest.txt" {
			return "windows"
		}
		if path == "/redirect" {
			return "windows-redirect"
		}
	case "www.msftncsi.com":
		if path == "/ncsi.txt" {
			return "windows-legacy"
		}
	}
	return ""
}
func (b *service) welcomeRequest(ctx context.Context, ip netip.Addr, kind string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.welcomes) == 0 || ctx.Err() != nil {
		return false
	}
	_, s, err := b.collect(ctx)
	if err != nil || ctx.Err() != nil {
		return false
	}
	st := s.ForAddress(ip)
	ok := b.pendingWelcome(st, time.Now(), kind == "visible")
	if !ok {
		kind += "-denied"
	} else if kind != "visible" {
		kind += "-302"
	}
	id := st.Device
	if id == "" {
		id = ip.String()
	}
	b.recordWelcome(id, kind)
	return ok
}
func probeHandler(check func(context.Context, netip.Addr, string) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if kind := systemProbe(r); err == nil && lanSubnet.Contains(peer.Addr()) && kind != "" {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if check(ctx, peer.Addr(), kind) {
				http.Redirect(w, r, lanURL, http.StatusFound)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	})
}
