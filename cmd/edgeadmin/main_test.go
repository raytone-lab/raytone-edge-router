package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestOnlineComesFromAuthorizedAPs(t *testing.T) {
	const mac = "02:00:00:00:00:01"
	hints := leases(strings.NewReader("100 "+mac+" 192.0.2.2 old *\n201 "+mac+" 192.0.2.3 laptop *\n300 02:00:00:00:00:02 192.0.2.4 offline *\n"), 150)
	query := func(ctx context.Context, args ...string) (string, error) {
		if args[1] != "phy0-ap0" && args[1] != "phy1-ap0" {
			t.Fatal("upstream included")
		}
		if args[2] == "info" {
			return "ssid Example AP\ntype AP\nchannel 40 (5200 MHz), width: 80 MHz", nil
		}
		return "Station " + mac + " (on " + args[1] + ")\nsignal: -37 [-39, -37] dBm\nauthorized: yes\nconnected time: 40 seconds\nStation 02:00:00:00:00:02 (on " + args[1] + ")\nauthorized: no\n", nil
	}
	r, err := collect([]byte("test"), hints, query)
	if err != nil || r.Online != 1 || len(r.AP) != 2 || len(r.AP[1].Devices) != 1 {
		t.Fatalf("overlap or stale lease miscounted: %v", err)
	}
	d := r.AP[1].Devices[0]
	if d.Name != "laptop" || d.IP != "192.0.2.3" || *d.Signal != -37 || *d.Seconds != 40 || r.AP[0].Devices[0].ID != d.ID {
		t.Fatal("bad device hints")
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), mac) || strings.Contains(string(data), "offline") {
		t.Fatal("private or offline fields exported")
	}
	r, err = collect([]byte("new session"), nil, query)
	if err != nil || r.Online != 1 || r.AP[0].Devices[0].ID == d.ID {
		t.Fatal("requires a lease or reuses identity")
	}
	_, err = collect(nil, nil, func(context.Context, ...string) (string, error) { return "", errors.New("no AP") })
	if err == nil {
		t.Fatal("failure presented as zero devices")
	}
}

func TestUnavailableBandDoesNotMaskWorkingAP(t *testing.T) {
	r, err := collect([]byte("test"), nil, func(ctx context.Context, args ...string) (string, error) {
		if args[1] == "phy1-ap0" {
			return "type AP", nil
		}
		if args[2] == "info" {
			return "ssid Demo\ntype AP\nchannel 1 (2412 MHz)", nil
		}
		return "Station 02:00:00:00:00:01 (on phy0-ap0)\nauthorized: yes", nil
	})
	if err != nil || !r.AP[1].Unavailable || r.AP[0].Unavailable || r.Online != 1 {
		t.Fatal("partial data was lost or presented as complete")
	}
}
