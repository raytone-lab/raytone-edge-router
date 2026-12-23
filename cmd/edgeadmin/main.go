// edgeadmin serves the router account API and a private management socket.
package main

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/wireless"
)

type lease struct {
	IP   string `json:"ip,omitempty"`
	Name string `json:"name,omitempty"`
}
type device struct {
	AdminMAC string `json:"mac,omitempty"`
	wireless.Station
	lease
	ID        string `json:"id"`
	Owner     string `json:"owner,omitempty"`
	OwnerName string `json:"ownerName,omitempty"`
	Session   string `json:"session,omitempty"`
}
type accessPoint struct {
	Unavailable bool     `json:"unavailable,omitempty"`
	Band        string   `json:"band"`
	SSID        string   `json:"ssid"`
	Channel     int      `json:"channel"`
	Devices     []device `json:"devices"`
}
type setupSummary struct {
	Accounts  int `json:"accounts"`
	Providers int `json:"providers"`
}
type report struct {
	Route        string        `json:"route"`
	WAN          string        `json:"wan"`
	RelayChannel int           `json:"relay_channel"`
	At           int64         `json:"at"`
	AP           []accessPoint `json:"ap"`
	Online       int           `json:"online"`
	Lab          *wireless.Lab `json:"lab"`
	RSS          int           `json:"rss_kib"`
	Setup        *setupSummary `json:"setup,omitempty"`
}

// Leases may provide display hints only. Ignore conflicting leases.
func leases(reader io.Reader, now int64) map[string]lease {
	list := map[string]lease{}
	scan := bufio.NewScanner(reader)
	for scan.Scan() {
		f := strings.Fields(scan.Text())
		if len(f) < 4 {
			continue
		}
		expiry, e := strconv.ParseInt(f[0], 10, 64)
		if e != nil || expiry != 0 && expiry <= now {
			continue
		}
		mac, e := net.ParseMAC(f[1])
		ip := net.ParseIP(f[2])
		if e != nil || len(mac) != 6 || ip.To4() == nil {
			continue
		}
		name := f[3]
		if name == "*" || len(name) > 80 {
			name = ""
		}
		key := mac.String()
		hint := lease{IP: ip.String(), Name: name}
		if prev, ok := list[key]; ok && prev != hint {
			hint = lease{}
		}
		list[key] = hint
	}
	if scan.Err() != nil {
		return nil
	}
	return list
}

func iw(ctx context.Context, args ...string) (string, error) {
	b, e := exec.CommandContext(ctx, "/usr/sbin/iw", args...).Output()
	return string(b), e
}

func metadata(text string) (accessPoint, error) {
	ap := accessPoint{Devices: []device{}}
	isAP := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "type AP" {
			isAP = true
		}
		if ssid, ok := strings.CutPrefix(line, "ssid "); ok {
			ap.SSID = ssid
		}
		if ch, ok := strings.CutPrefix(line, "channel "); ok {
			parts := strings.Fields(ch)
			if len(parts) < 3 {
				continue
			}
			ap.Channel, _ = strconv.Atoi(parts[0])
			freq, _ := strconv.Atoi(strings.TrimPrefix(parts[1], "("))
			switch {
			case freq >= 2400 && freq < 2500:
				ap.Band = "2.4 GHz"
			case freq >= 4900 && freq < 5900:
				ap.Band = "5 GHz"
			}
		}
	}
	if !isAP || ap.SSID == "" || ap.Band == "" || ap.Channel < 1 {
		return ap, errors.New("AP unavailable")
	}
	return ap, nil
}

type queryFunc func(context.Context, ...string) (string, error)

func radio(ctx context.Context, iface string, query queryFunc) (accessPoint, []wireless.Station, error) {
	info, e := query(ctx, "dev", iface, "info")
	if e != nil {
		return accessPoint{}, nil, e
	}
	ap, e := metadata(info)
	if e != nil {
		return accessPoint{}, nil, e
	}
	dump, e := query(ctx, "dev", iface, "station", "dump")
	if e != nil {
		return accessPoint{}, nil, e
	}
	rows, e := wireless.Authorized(dump, iface, 512)
	return ap, rows, e
}

func deviceID(key []byte, mac string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(mac))
	return hex.EncodeToString(h.Sum(nil)[:5])
}

func collect(key []byte, hints map[string]lease, query queryFunc) (report, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r := report{}
	unique := map[string]bool{}
	for i, iface := range []string{"phy0-ap0", "phy1-ap0"} {
		ap, rows, e := radio(ctx, iface, query)
		if e != nil {
			r.AP = append(r.AP, accessPoint{Band: []string{"2.4 GHz", "5 GHz"}[i], Unavailable: true, Devices: []device{}})
			continue
		}
		for _, row := range rows {
			ap.Devices = append(ap.Devices, device{Station: row, lease: hints[row.MAC], ID: deviceID(key, row.MAC)})
			unique[row.MAC] = true
		}
		r.AP = append(r.AP, ap)
	}
	if r.AP[0].Unavailable && r.AP[1].Unavailable {
		return report{}, errors.New("no AP data")
	}
	r.At = time.Now().Unix()
	r.Online = len(unique)
	return r, nil
}

func carrier(iface string) string {
	data, _ := os.ReadFile("/sys/class/net/" + iface + "/carrier")
	switch strings.TrimSpace(string(data)) {
	case "1":
		return "up"
	case "0":
		return "down"
	}
	return "unknown"
}

// Ask the kernel which device it would use. This does not send a packet.
func routeDevice(route string) string {
	fields := strings.Fields(route)
	for i := 1; i < len(fields); i++ {
		if fields[i-1] == "dev" {
			return fields[i]
		}
	}
	return ""
}
func wiredRouteDevice(dev string) bool {
	return dev != "" && !(strings.HasPrefix(dev, "phy") && strings.Contains(dev, "-sta"))
}
func wiredDefaultRoute() bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "/sbin/ip", "-4", "route", "get", "1.1.1.1").Output()
	if err != nil {
		return false
	}
	return wiredRouteDevice(routeDevice(string(raw)))
}
func (r *report) uplink() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r.WAN = carrier("eth1")
	raw, _ := exec.CommandContext(ctx, "/sbin/ip", "-4", "route", "get", "1.1.1.1").Output()
	dev := routeDevice(string(raw))
	switch dev {
	case "eth1":
		r.Route = "wan"
	case "":
		r.Route = "unknown"
	default:
		r.Route = "other"
		if !strings.HasPrefix(dev, "phy") || !strings.Contains(dev, "-sta") {
			return
		}
		r.Route = "wwan"
		info, _ := iw(ctx, "dev", dev, "info")
		for _, line := range strings.Split(info, "\n") {
			fields := strings.Fields(line)
			if len(fields) > 1 && fields[0] == "channel" {
				r.RelayChannel, _ = strconv.Atoi(fields[1])
			}
		}
	}
}
func snapshot(key []byte, diagnostics bool) (report, error) {
	var hints map[string]lease
	if f, e := os.Open("/tmp/dhcp.leases"); e == nil {
		hints = leases(io.LimitReader(f, 512*1024), time.Now().Unix())
		f.Close()
	}
	r, e := collect(key, hints, func(ctx context.Context, args ...string) (string, error) {
		if args[2] == "info" && carrier(args[1]) != "up" {
			return "", errors.New("AP has no carrier")
		}
		return iw(ctx, args...)
	})
	if e != nil {
		return report{}, e
	}
	if !diagnostics {
		return r, nil
	}
	r.uplink()
	r.Lab = wireless.CurrentLab()
	status, _ := os.ReadFile("/proc/self/status")
	for _, s := range strings.Split(string(status), "\n") {
		if f := strings.Fields(s); len(f) == 3 && f[0] == "VmRSS:" {
			r.RSS, _ = strconv.Atoi(f[1])
		}
	}
	return r, nil
}
