package main

import "testing"

func TestSharedCredentials(t *testing.T) {
	s := stations{}
	for _, step := range []struct {
		event string
		want  counts
	}{
		{"<3>AP-STA-CONNECTED 02:00:00:00:00:01 keyid=wa3", counts{A: 1}},
		{"<3>AP-STA-CONNECTED 02:00:00:00:00:01 keyid=wa3", counts{A: 1}},
		{"<3>AP-STA-CONNECTED 02:00:00:00:00:02 keyid=wa3", counts{A: 2}},
		{"<3>AP-STA-CONNECTED 02:00:00:00:00:03 keyid=wb1", counts{A: 2, B: 1}},
		{"<3>AP-STA-CONNECTED 02:00:00:00:00:02", counts{A: 1, B: 1, Unknown: 1}},
		{"<3>AP-STA-CONNECTED 02:00:00:00:00:02 keyid=wa3 keyid=wb1", counts{A: 1, B: 1, Unknown: 1}},
		{"<3>AP-STA-DISCONNECTED 02:00:00:00:00:01", counts{B: 1, Unknown: 1}},
		{"<3>AP-STA-DISCONNECTED 02:00:00:00:00:02", counts{B: 1}},
	} {
		s.event(step.event)
		if s.count() != step.want {
			t.Fatalf("%s got %+v, expected %+v", step.event, s.count(), step.want)
		}
	}
}

func TestStationReconciliation(t *testing.T) {
	const a = "02:00:00:00:00:01"
	const b = "02:00:00:00:00:02"
	const c = "02:00:00:00:00:03"
	row := "Station " + a + " (on rbtest0)\n\tauthorized:\tyes\n"
	dump := row + "Station " + b + " (on rbtest0)\n\tinactive time:\t5 ms\n\tauthorized:\tno\n"
	online, err := authorized(dump)
	if err != nil || len(online) != 1 || !online[a] {
		t.Fatal("unauthorized client counted")
	}
	var v checks
	v.sample(stations{b: "wa3"}, online)
	if v.Disagreements != 1 || len(v.Changes) != 0 {
		t.Fatal("different devices matched by count")
	}
	v.sample(stations{a: "wa3"}, online)
	v.sample(stations{}, map[string]bool{})
	v.sample(stations{a: "wb1"}, online)
	if !v.Switch || v.Simultaneous {
		t.Fatal("single phone test confused with three clients")
	}
	for _, s := range []stations{{a: "wa3", b: "wa3", c: "wb1"}, {b: "wa3", c: "wb1"}, {a: "wa3", b: "wa3", c: "wb1"}} {
		active := map[string]bool{}
		for id := range s {
			active[id] = true
		}
		v.sample(s, active)
	}
	if !v.Simultaneous || !v.Rejoin {
		t.Fatal("missing reconnect")
	}
	for _, invalid := range []string{row + row, "command error", "Station " + a + " (on rbtest0)\n", row + "authorized: no\n", "Station " + b + " (on phy0-ap0)\nauthorized: yes"} {
		if _, err := authorized(invalid); err == nil {
			t.Fatal("invalid station table accepted")
		}
	}
	if online, err := authorized(""); err != nil || len(online) != 0 {
		t.Fatal("empty table should have zero stations")
	}
}
