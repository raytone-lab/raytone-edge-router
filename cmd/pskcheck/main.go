// pskcheck consumes only the temporary RB test BSS. No MACs or keys are logged.
package main

import (
	"encoding/json"
	"github.com/raytone-lab/raytone-edge-router/internal/wireless"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type counts struct{ A, B, Unknown int }
type stations map[string]string

func (s stations) event(line string) bool {
	if strings.HasPrefix(line, "<") {
		_, line, _ = strings.Cut(line, ">")
	}
	f := strings.Fields(line)
	if len(f) < 2 {
		return false
	}
	mac, err := net.ParseMAC(f[1])
	if err != nil || len(mac) != 6 {
		return false
	}
	switch f[0] {
	case "AP-STA-DISCONNECTED":
		delete(s, mac.String())
	case "AP-STA-CONNECTED":
		id := "unknown"
		seen := false
		for _, field := range f[2:] {
			if name, value, ok := strings.Cut(field, "="); ok && name == "keyid" {
				if seen {
					id = "unknown"
					break
				}
				seen = true
				if value == "wa3" || value == "wb1" {
					id = value
				}
			}
		}
		s[mac.String()] = id
	default:
		return false
	}
	return true
}
func (s stations) count() counts {
	var c counts
	for _, k := range s {
		switch k {
		case "wa3":
			c.A++
		case "wb1":
			c.B++
		default:
			c.Unknown++
		}
	}
	return c
}
func check(err error) {
	if err != nil {
		os.Exit(2)
	}
}
func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	seconds, err := strconv.Atoi(os.Args[1])
	check(err)
	if seconds < 1 || seconds > 300 {
		os.Exit(2)
	}
	c, err := net.DialUnix("unixgram", &net.UnixAddr{Name: "/tmp/rb-psk-check/events/monitor", Net: "unixgram"}, &net.UnixAddr{Name: "/var/run/hostapd/rbtest0", Net: "unixgram"})
	check(err)
	defer c.Close()
	b := make([]byte, 4096)
	check(c.SetDeadline(time.Now().Add(3 * time.Second)))
	_, err = c.Write([]byte("ATTACH"))
	check(err)
	n, err := c.Read(b)
	check(err)
	if strings.TrimSpace(string(b[:n])) != "OK" {
		os.Exit(3)
	}
	end := time.Now().Add(time.Duration(seconds) * time.Second)
	var verified checks
	next := time.Now()
	s := stations{}
	history := []counts{}
	matched := false
	for time.Now().Before(end) {
		if !time.Now().Before(next) {
			active, err := activeStations()
			check(err)
			previous := verified.Disagreements
			verified.sample(s, active)
			counts := s.count()
			// Only anonymous, cross-checked counts are available to the console.
			status := wireless.Lab{At: time.Now().Unix(), Matched: verified.Disagreements == previous, Rejoin: verified.Rejoin, Simultaneous: verified.Simultaneous}
			if status.Matched {
				status.A, status.B, status.Unknown = counts.A, counts.B, counts.Unknown
			}
			status.Publish()
			next = time.Now().Add(time.Second)
			if end.Before(next) {
				next = end
			}
			check(c.SetReadDeadline(next))
		}
		n, err := c.Read(b)
		if os.IsTimeout(err) {
			continue
		}
		check(err)
		if s.event(string(b[:n])) {
			v := s.count()
			if v.Unknown > 0 {
				verified.Unknown = true
			}
			if len(history) < 100 {
				history = append(history, v)
			}
			if v == (counts{A: 2, B: 1}) {
				matched = true
			}
		}
	}
	c.SetWriteDeadline(time.Now().Add(time.Second))
	c.Write([]byte("DETACH"))
	json.NewEncoder(os.Stdout).Encode(map[string]any{"authorization_source": "iw rbtest0", "verification": verified, "attached": true, "seconds": seconds, "events": history, "observed_2_plus_1": matched, "last": s.count()})
}
