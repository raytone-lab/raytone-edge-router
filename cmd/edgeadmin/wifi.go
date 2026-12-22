package main

import (
	"context"
	"fmt"
	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/wireless"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"
)

// Set these with -ldflags "-X main.ssid24=... -X main.ssid5=..." for the installed APs.
// PMK derivation and session checks must use the same SSIDs.
var ssid24 = "Raytone-Edge"
var ssid5 = "Raytone-Edge-5G"
var ssids = [2]string{ssid24, ssid5}

type join struct {
	key, session string
	start        int64 // Wall time is for the audit log only.
	observed     time.Time
	stamp        string // iw association time since boot

}

// Compare the first observation against monotonic elapsed time. Once bound,
// even a rapid reconnect on the same MAC must have its own hostapd event.
func (j *join) matches(d *device, now time.Time) bool {
	if d.AssociatedBoot == "" || d.Seconds == nil || j.observed.IsZero() {
		return false
	}
	if j.stamp == "" {
		if now.Sub(j.observed) > time.Duration(*d.Seconds)*time.Second+2*time.Second {
			return false
		}
		j.stamp = d.AssociatedBoot
	}
	return d.AssociatedBoot == j.stamp
}

type monitor struct {
	iface     string
	connected bool
	stations  map[string]join
	dirty     bool
}

func (m *monitor) dial() (*net.UnixConn, error) {
	return net.DialUnix("unixgram", &net.UnixAddr{Name: "@rb" + token(12), Net: "unixgram"}, &net.UnixAddr{Name: "/var/run/hostapd/" + m.iface, Net: "unixgram"})
}
func send(c *net.UnixConn, text string) bool {
	c.SetDeadline(time.Now().Add(time.Second))
	if _, e := c.Write([]byte(text)); e != nil {
		return false
	}
	buf := make([]byte, 256)
	n, e := c.Read(buf)
	return e == nil && strings.TrimSpace(string(buf[:n])) == "OK"
}
func (m *monitor) command(text string) bool {
	c, e := m.dial()
	if e != nil {
		return false
	}
	defer c.Close()
	return send(c, text)
}
func (b *service) end(m *monitor, mac string) {
	if j, ok := m.stations[mac]; ok {
		b.stopWelcome(mac, j, time.Now())
		delete(m.stations, mac)
		b.db.Exec("UPDATE sessions SET ended=unixepoch() WHERE id=?", j.session)
	}
}
func (b *service) event(m *monitor, line string) {
	if strings.HasPrefix(line, "<") {
		_, line, _ = strings.Cut(line, ">")
	}
	v := strings.Fields(line)
	if len(v) < 2 || v[0] != "AP-STA-CONNECTED" && v[0] != "AP-STA-DISCONNECTED" {
		return
	}
	addr, e := net.ParseMAC(v[1])
	if e != nil || len(addr) != 6 {
		return
	}
	mac := addr.String()
	b.end(m, mac)
	if v[0] == "AP-STA-DISCONNECTED" {
		return
	}
	key := ""
	for _, f := range v[2:] {
		if id, ok := strings.CutPrefix(f, "keyid="); ok {
			if key != "" || id == "" {
				return
			}
			key = id
		}
	}
	if strings.HasPrefix(key, "rb") {
		now := time.Now()
		m.stations[mac] = join{key: key, session: token(12), start: now.Unix(), observed: now}
		b.startWelcome(mac, m.stations[mac], now)
	}
}
func (b *service) listen(m *monitor) {
	for {
		b.attach(m)
		time.Sleep(time.Second)
	}
}
func (b *service) attach(m *monitor) {
	c, e := m.dial()
	if e != nil {
		return
	}
	defer c.Close()
	if !send(c, "ATTACH") {
		return
	}
	c.SetDeadline(time.Time{})
	b.mu.Lock()
	m.connected = true
	m.dirty = len(b.Owners) > 0
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		m.connected = false
		b.wirelessOK = false
		for mac := range m.stations {
			b.end(m, mac)
		}
	}()
	buf := make([]byte, 4096)
	for {
		c.SetReadDeadline(time.Now().Add(4 * time.Second))
		n, e := c.Read(buf)
		if os.IsTimeout(e) {
			if _, e = c.Write([]byte("PING")); e != nil {
				return
			}
			continue
		}
		if e != nil || n == len(buf) {
			return
		}
		b.mu.Lock()
		b.event(m, string(buf[:n]))
		b.mu.Unlock()
	}
}
func (b *service) syncAP(i int, m *monitor) bool {
	if !m.connected {
		return false
	}
	var lines strings.Builder
	valid := map[string]bool{}
	for _, a := range b.Owners {
		if a.WiFi {
			fmt.Fprintf(&lines, "keyid=%s 00:00:00:00:00:00 %s\n", a.KeyID, a.PMK[i])
			valid[a.KeyID] = true
		}
	}
	path := "/var/run/hostapd-" + m.iface + ".psk"
	old, e := os.ReadFile(path)
	if e != nil {
		return false
	}
	if string(old) != lines.String() {
		for _, l := range strings.Split(string(old), "\n") {
			if l != "" && !strings.HasPrefix(l, "keyid=rb") {
				return false
			}
		}
		m.dirty = true
		if os.WriteFile(path, []byte(lines.String()), 0600) != nil {
			return false
		}
	}
	if m.dirty {
		if !m.command("RELOAD_WPA_PSK") {
			return false
		}
		m.dirty = false
	}
	for mac, j := range m.stations {
		if !valid[j.key] {
			if !m.command("DEAUTHENTICATE " + mac) {
				return false
			}
			b.end(m, mac)
		}
	}
	return true
}
func (b *service) syncWiFi() {
	ok := true
	for i, m := range b.aps {
		if !b.syncAP(i, m) {
			ok = false
		}
	}
	b.wirelessOK = ok
}
func (b *service) collect(ctx context.Context) (report, agentapi.Snapshot, error) {
	now := time.Now()
	r, e := snapshot(b.Salt, ctx == nil)
	var s agentapi.Snapshot
	if e != nil {
		return r, s, e
	}
	s.ValidUntil = time.Now().Add(3 * time.Second)
	for _, a := range b.Owners {
		models := map[string]bool{}
		for _, v := range a.Models {
			if b.routeEnabled(v) {
				models[v] = true
			}
		}
		s.Accounts = append(s.Accounts, agentapi.Account{ID: a.ID, KeyID: a.KeyID, PasswordDigest: a.Digest, WiFi: a.WiFi, ModelsEnabled: b.synced[a.ID] && b.wirelessOK && b.gatewayOK, GatewayKey: a.Secret, Models: models})
	}
	var bridge wireless.Bridge
	if ctx != nil && ctx.Err() == nil && len(r.AP) == 2 && !r.AP[0].Unavailable && !r.AP[1].Unavailable {
		bridge = wireless.ReadBridge()
	}
	seen := map[string]int{}
	for _, ap := range r.AP {
		for _, d := range ap.Devices {
			seen[d.MAC]++
		}
	}
	for i, ap := range r.AP {
		m := b.aps[i]
		if ap.Unavailable || !m.connected || ap.SSID != ssids[i] {
			continue
		}
		active := map[string]bool{}
		for n := range ap.Devices {
			d := &ap.Devices[n]
			active[d.MAC] = true
			if h, found := b.resumes[d.ID]; found {
				delete(b.resumes, d.ID)
				if seen[d.MAC] == 1 && d.Seconds != nil {
					b.resume(m, d, h, ap.Band)
				}
			}
			j, ok := m.stations[d.MAC]
			if !ok || seen[d.MAC] != 1 || d.Seconds == nil {
				continue
			}
			if !j.matches(d, now) {
				b.end(m, d.MAC)
				continue
			}
			m.stations[d.MAC] = j
			for _, a := range b.Owners {
				if !a.WiFi || a.KeyID != j.key {
					continue
				}
				if _, e = b.db.Exec(`INSERT OR IGNORE INTO sessions VALUES(?,?,?,?,?,?,NULL)`, j.session, a.ID, a.Version, d.ID, ap.Band, j.start); e != nil {
					return r, s, e
				}
				d.Owner = a.ID
				d.OwnerName = a.Name
				d.Session = j.session
				ip, _ := netip.ParseAddr(d.IP)
				verified := false
				if ctx != nil && ip.Is4() {
					peer := wireless.Peer{IP: ip, MAC: d.MAC}
					verified = ctx.Err() == nil && bridge.Matches(peer, m.iface)
				}
				s.Online = append(s.Online, agentapi.Connection{Device: d.ID, Session: j.session, AP: m.iface, KeyID: j.key, Address: ip, SourceVerified: verified})
			}
		}
		for mac, j := range m.stations {
			if !active[mac] && now.Sub(j.observed) > 3*time.Second {
				b.end(m, mac)
			}
		}
	}
	return r, s, nil
}
