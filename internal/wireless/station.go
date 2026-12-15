// Package wireless parses an iw station dump for a specified access point.
package wireless

import (
	"errors"
	"net"
	"strconv"
	"strings"
)

// Addresses are only used to join records on the router. They are never serialized.
type Station struct {
	MAC            string `json:"-"`
	AssociatedBoot string `json:"-"`
	Signal         *int   `json:"signal"`
	Seconds        *int   `json:"seconds"`
}

// Authorized excludes associations still completing authentication and rejects
// truncated or ambiguous output. An unavailable dump is not an empty AP.
func Authorized(dump, iface string, limit int) ([]Station, error) {
	var result []Station
	seen := map[string]bool{}
	bad := errors.New("invalid iw station table")
	var current Station
	auth := ""
	finish := func() bool {
		if current.MAC == "" {
			return true
		}
		if auth == "yes" {
			result = append(result, current)
		}
		return auth != ""
	}
	for _, line := range strings.Split(dump, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == "Station" {
			if !finish() || len(seen) >= limit || len(f) != 4 || f[2] != "(on" || f[3] != iface+")" {
				return nil, bad
			}
			mac, err := net.ParseMAC(f[1])
			if err != nil || len(mac) != 6 || seen[mac.String()] {
				return nil, bad
			}
			current = Station{MAC: mac.String()}
			seen[current.MAC] = true
			auth = ""
			continue
		}
		if current.MAC == "" {
			return nil, bad
		}
		switch f[0] {
		case "authorized:":
			if auth != "" || len(f) != 2 || f[1] != "yes" && f[1] != "no" {
				return nil, bad
			}
			auth = f[1]
		case "signal:":
			if len(f) >= 2 {
				if v, e := strconv.Atoi(f[1]); e == nil && v < 0 && v >= -128 {
					current.Signal = &v
				}
			}
		case "associated":
			if len(f) == 4 && f[1] == "at" && f[2] == "[boottime]:" && strings.HasSuffix(f[3], "s") {
				if current.AssociatedBoot != "" {
					return nil, bad
				}
				if v, err := strconv.ParseFloat(strings.TrimSuffix(f[3], "s"), 64); err == nil && v > 0 {
					current.AssociatedBoot = f[3]
				}
			}
		case "connected":
			if len(f) >= 3 && f[1] == "time:" {
				if v, e := strconv.Atoi(f[2]); e == nil && v >= 0 {
					current.Seconds = &v
				}
			}
		}
	}
	if !finish() {
		return nil, bad
	}
	return result, nil
}
