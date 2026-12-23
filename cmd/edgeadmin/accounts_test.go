package main

import (
	"fmt"
	"path/filepath"
	"testing"
)

func accountService(t *testing.T) *service {
	t.Helper()
	b, err := openService(filepath.Join(t.TempDir(), "edge.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.db.Close() })
	return b
}

func TestDisconnectTargetRequiresUniqueLiveBinding(t *testing.T) {
	b := accountService(t)
	b.Owners = []owner{{policy: policy{ID: "a", WiFi: true}, Version: 2, KeyID: "key"}, {policy: policy{ID: "b", WiFi: true}, Version: 2, KeyID: "other"}}
	const mac = "02:00:00:00:00:01"
	dev := deviceID(b.Salt, mac)
	other := deviceID(b.Salt, "02:00:00:00:00:02")
	for _, tc := range []struct {
		name, account, device, key, session string
		version                             int
		ended                               any
		duplicate, valid                    bool
	}{
		{"live", "a", dev, "key", "s", 2, nil, false, true},
		{"ended", "a", dev, "key", "s", 2, 1, false, false},
		{"rotated", "a", dev, "key", "s", 1, nil, false, false},
		{"rejoined", "a", dev, "key", "new", 2, nil, false, false},
		{"wrong device", "a", other, "key", "s", 2, nil, false, false},
		{"unknown owner", "gone", dev, "key", "s", 2, nil, false, false},
		{"other owner", "b", dev, "key", "s", 2, nil, false, false},
		{"unbound", "a", dev, "", "s", 2, nil, false, false},
		{"ambiguous", "a", dev, "key", "s", 2, nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := b.db.Exec(`INSERT OR REPLACE INTO sessions VALUES('s',?,?,?,'5 GHz',0,?)`, tc.account, tc.version, tc.device, tc.ended); err != nil {
				t.Fatal(err)
			}
			j := join{key: tc.key, session: tc.session}
			m := &monitor{stations: map[string]join{mac: j}}
			b.aps = [2]*monitor{nil, m}
			if tc.duplicate {
				b.aps[0] = &monitor{stations: map[string]join{mac: j}}
			}
			for _, id := range []string{"", "a", "b"} {
				for _, device := range []string{"", dev, other} {
					for _, session := range []string{"", "s", "new"} {
						c := command{policy: policy{ID: id}, Device: device, Session: session}
						target, addr := b.disconnectTarget(c)
						want := tc.valid && session == "s" && id != "b" && device != other
						if want && (target != m || addr != mac) || !want && (target != nil || addr != "") {
							t.Fatalf("id=%q device=%q session=%q got %p %q, want match=%t", id, device, session, target, addr, want)
						}
					}
				}
			}
		})
	}
}

func TestAccountRemovalEligibility(t *testing.T) {
	b := accountService(t)
	for mask := range 128 {
		id := fmt.Sprint(mask)
		active, synced, wireless, gateway, models, session, call := mask&1 != 0, mask&2 != 0, mask&4 != 0, mask&8 != 0, mask&16 != 0, mask&32 != 0, mask&64 != 0
		a := owner{policy: policy{ID: id, Revision: 2}}
		b.Owners = []owner{a}
		b.synced[id], b.wirelessOK, b.gatewayOK = true, true, true
		row, err := b.accountRow(&b.Owners[0], "2026-01-01")
		if err != nil || row["removable"] != true {
			t.Fatalf("%d initial row %v: %v", mask, row, err)
		}
		if err = b.remove(command{policy: policy{ID: id, Revision: 1}}); err == nil || err.Error() != "conflict" {
			t.Fatalf("stale revision: %v", err)
		}
		b.Owners[0].WiFi = active
		if models {
			b.Owners[0].Models = []string{"up/one"}
		}
		b.synced[id], b.wirelessOK, b.gatewayOK = synced, wireless, gateway
		if session {
			if _, err = b.db.Exec(`INSERT INTO sessions VALUES(?,?,1,'dev','5 GHz',0,1)`, id, id); err != nil {
				t.Fatal(err)
			}
		}
		if call {
			if _, err = b.db.Exec(`INSERT INTO calls(id,account,used,reserved) VALUES(?,?,1,0)`, id, id); err != nil {
				t.Fatal(err)
			}
		}
		wantErr := ""
		switch {
		case active || !synced || !wireless:
			wantErr = "invalid"
		case session || call:
			wantErr = "history"
		case models && !gateway:
			wantErr = "invalid"
		}
		row, err = b.accountRow(&b.Owners[0], "2026-01-01")
		_, history := row["history"]
		if err != nil || history || row["synced"] != (synced && (!models || gateway)) || row["removable"] != (wantErr == "") {
			t.Fatalf("%d row %v: %v", mask, row, err)
		}
		_, err = b.dispatch(command{Action: "remove", policy: a.policy})
		if (err == nil) != (wantErr == "") || err != nil && err.Error() != wantErr || (b.account(id) == nil) != (wantErr == "") {
			t.Fatalf("%d remove: %v, want %q", mask, err, wantErr)
		}
	}
}
