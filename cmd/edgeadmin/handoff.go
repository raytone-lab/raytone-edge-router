package main

import (
	"encoding/json"
	"os"
	"strings"
	"time"
)

// A controlled service update can carry forward an open session only for
// the exact same kernel association. DHCP and a matching MAC alone never suffice.
type handoff struct {
	Boot     string
	At       int64
	Sessions map[string]string // open session -> iw association time since boot
}
type resume struct {
	id, stamp, band, account string
	version                  int
	start, expires           int64
}

func (b *service) takeHandoff(path string) map[string]resume {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 128*1024 {
		return nil
	}
	data, err := os.ReadFile(path)
	if os.Remove(path) != nil || err != nil {
		return nil
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	var h handoff
	now := time.Now().Unix()
	if err != nil || json.Unmarshal(data, &h) != nil || h.Boot == "" || h.Boot != strings.TrimSpace(string(boot)) || h.At > now || h.At < now-30 {
		return nil
	}
	return b.matchOpen(h)
}
func (b *service) matchOpen(h handoff) map[string]resume {
	rows, err := b.db.Query("SELECT id,account,version,device,band,started FROM sessions WHERE ended IS NULL")
	if err != nil {
		return nil
	}
	defer rows.Close()
	found := map[string]resume{}
	for rows.Next() {
		var dev string
		var r resume
		if rows.Scan(&r.id, &r.account, &r.version, &dev, &r.band, &r.start) != nil {
			return nil
		}
		if _, exists := found[dev]; exists {
			return nil
		}
		r.stamp = h.Sessions[r.id]
		r.expires = h.At + 30
		found[dev] = r
	}
	if rows.Err() != nil {
		return nil
	}
	return found
}
func (b *service) resume(m *monitor, d *device, h resume, band string) {
	if _, joined := m.stations[d.MAC]; joined || h.stamp == "" || d.AssociatedBoot != h.stamp || h.band != band || time.Now().Unix() > h.expires {
		return
	}
	a := b.account(h.account)
	if a == nil || !a.WiFi || a.Version != h.version {
		return
	}
	res, err := b.db.Exec("UPDATE sessions SET ended=NULL WHERE id=? AND device=? AND account=? AND version=?", h.id, d.ID, a.ID, a.Version)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n == 1 {
		m.stations[d.MAC] = join{key: a.KeyID, session: h.id, start: h.start, observed: time.Now(), stamp: h.stamp}
	}
}
