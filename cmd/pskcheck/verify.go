package main

import (
	"context"
	"github.com/raytone-lab/raytone-edge-router/internal/wireless"
	"os/exec"
	"time"
)

// This OpenWrt build does not implement hostapd STA-FIRST. Read the kernel
// table as the network user. Never forward command output or MACs to logs.
func activeStations() (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()
	data, err := exec.CommandContext(ctx, "/usr/sbin/iw", "dev", "rbtest0", "station", "dump").Output()
	if err != nil {
		return nil, err
	}
	return authorized(string(data))
}

func authorized(dump string) (map[string]bool, error) {
	rows, err := wireless.Authorized(dump, "rbtest0", 3)
	if err != nil {
		return nil, err
	}
	active := map[string]bool{}
	for _, row := range rows {
		active[row.MAC] = true
	}
	return active, nil
}

type checks struct {
	Samples       int      `json:"samples"`
	Disagreements int      `json:"disagreements"`
	Changes       []counts `json:"confirmed_counts"`
	Switch        bool     `json:"a_offline_then_b"`
	Simultaneous  bool     `json:"confirmed_2_plus_1"`
	Rejoin        bool     `json:"confirmed_2_plus_1_rejoin"`
	Unknown       bool     `json:"unknown_seen"`
}

// Only record samples for which both views agree on the exact set of stations.
func (v *checks) sample(s stations, active map[string]bool) {
	v.Samples++
	if len(s) != len(active) {
		v.Disagreements++
		return
	}
	for mac := range s {
		if !active[mac] {
			v.Disagreements++
			return
		}
	}
	n := s.count()
	if n.Unknown > 0 {
		v.Unknown = true
	}
	if size := len(v.Changes); size >= 300 || size > 0 && v.Changes[size-1] == n {
		return
	}
	v.Changes = append(v.Changes, n)
	if n == (counts{A: 2, B: 1}) {
		v.Simultaneous = true
	}
	if i := len(v.Changes); i >= 3 {
		tail := v.Changes[i-3:]
		if tail[0] == (counts{A: 1}) && tail[1] == (counts{}) && tail[2] == (counts{B: 1}) {
			v.Switch = true
		}
		if tail[0] == (counts{A: 2, B: 1}) && tail[1] == (counts{A: 1, B: 1}) && tail[2] == (counts{A: 2, B: 1}) {
			v.Rejoin = true
		}
	}
}
