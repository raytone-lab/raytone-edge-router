package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewAccountLimit(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{`{"action":"create","models":["a/b"]}`, 100_000_000},
		{`{"action":"create","models":["a/b"],"limit":150}`, 150},
		{`{"action":"create"}`, 0},
		{`{"action":"edit","models":["a/b"]}`, 0},
	} {
		var c command
		if err := json.Unmarshal([]byte(tc.raw), &c); err != nil || c.Limit != tc.want {
			t.Fatal(tc.raw, c.Limit, err)
		}
	}
	var zero command
	if json.Unmarshal([]byte(`{"action":"create","models":["a/b"],"limit":0}`), &zero) == nil {
		t.Fatal("explicit zero must not enable default credit")
	}
}

func TestRemainingQuota(t *testing.T) {
	for _, tc := range []struct {
		left, limit int
		percent     string
		low         bool
	}{
		{0, 0, "—", false},
		{0, 100, "0%", true},
		{1, 100_000_000, "<0.01%", true},
		{5, 100, "5%", true},
		{1, 10, "10%", true},
		{101, 1_000, "10.1%", false},
		{2, 3, "66.67%", false},
		{999_999_999, 1_000_000_000, ">99.99%", false},
		{100, 100, "100%", false},
	} {
		p := userPage{Left: tc.left, Limit: tc.limit}
		if p.RemainingPercent() != tc.percent || p.LowBalance() != tc.low {
			t.Errorf("%d/%d: got %s, low=%t", tc.left, tc.limit, p.RemainingPercent(), p.LowBalance())
		}
	}
}

func TestAccountOverview(t *testing.T) {
	b, err := openService(filepath.Join(t.TempDir(), "edge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	b.Owners = []owner{{policy: policy{ID: "private-account", Name: `<script>unsafe</script>`, WiFi: true, Limit: defaultDailyTokens, Models: []string{"up/unused", "up/visible", "second/visible"}}, KeyID: "internal-key", Secret: "private-key"}}
	a := &b.Owners[0]
	b.synced[a.ID] = true
	b.gatewayOK = true
	b.wirelessOK = true
	st := agentapi.Station{Active: true, Enabled: true, Binding: agentapi.Binding{Account: a.ID, CredentialVersion: a.KeyID}}
	today := day(time.Now())
	for i, r := range []struct {
		owner, device, model, date string
		used, held                 int
	}{
		{a.ID, "phone", "up/visible", today, 3000, 0}, {a.ID, "laptop", "up/visible", today, 200, 0}, {a.ID, "phone", "up/visible", today, 0, 500},
		{a.ID, "laptop", "up/withdrawn", today, 28, 0}, {"other", "other", "up/visible", today, 777, 0}, {a.ID, "phone", "up/visible", "2000-01-01", 111, 0},
	} {
		if _, err = b.db.Exec(`INSERT INTO calls(id,account,device,model,day,used,reserved) VALUES(?,?,?,?,?,?,?)`, i, r.owner, r.device, r.model, r.date, r.used, r.held); err != nil {
			t.Fatal(err)
		}
	}
	read := func() userPage {
		page, err := b.overview(context.Background(), st, false)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	page := read()
	if page.Requests != 4 || page.Used != 3228 || page.Left != 99_996_272 || page.Held != 500 || len(page.Models) != 2 || page.Models[0].Used != 3200 || page.Models[1].Requests != 0 || page.Other.Used != 28 {
		t.Fatal("bad account usage")
	}
	var buf bytes.Buffer
	if err := landing.Execute(&buf, page); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{a.Name, a.ID, a.KeyID, a.Secret, "up/", "laptop"} {
		if strings.Contains(buf.String(), s) {
			t.Fatal("unexpected private data in page")
		}
	}
	for _, s := range []string{"unused", "3,228", "99,996,272", "100,000,000", "&lt;script&gt;", "http://192.168.8.1:18885/v1"} {
		if !strings.Contains(buf.String(), s) {
			t.Fatal("missing", s)
		}
	}
	// All devices and withdrawn models count, including in-flight reservations.
	a.Limit = 4000
	buf.Reset()
	if err := landing.Execute(&buf, read()); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`class="usage low"`, `class="percent">6.8%</span>`, `<progress max="4000" value="272"`, `aria-valuetext="6.8%"`} {
		if !strings.Contains(buf.String(), s) {
			t.Error("missing", s)
		}
	}
	a.Limit = 3000
	if p := read(); p.Left != 0 || p.RemainingPercent() != "0%" {
		t.Fatal("overdrawn account must show an empty balance")
	}
	a.KeyID = "changed"
	if read().Name != "" {
		t.Fatal("stale credential")
	}
	a.KeyID = st.CredentialVersion
	a.Models = nil
	if read().Name != "" {
		t.Fatal("revoked account visible")
	}
}
func TestLiveHandoffRequiresSameAssociation(t *testing.T) {
	b, err := openService(filepath.Join(t.TempDir(), "edge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	b.Owners = []owner{{policy: policy{ID: "account", WiFi: true}, Version: 1, KeyID: "rbdemo"}}
	_, err = b.db.Exec(`INSERT INTO sessions VALUES('id','account',1,'device','5 GHz',unixepoch(),NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	h := b.matchOpen(handoff{At: time.Now().Unix(), Sessions: map[string]string{"id": "110.121s"}})["device"]
	m := &monitor{stations: map[string]join{}}
	d := &device{ID: "device"}
	d.MAC = "02:00:00:00:00:02"
	d.AssociatedBoot = "120.310s"
	b.resume(m, d, h, "5 GHz")
	d.AssociatedBoot = h.stamp
	b.resume(m, d, h, "2.4 GHz")
	b.Owners[0].Version++
	b.resume(m, d, h, "5 GHz")
	b.Owners[0].Version--
	if len(m.stations) != 0 {
		t.Fatal("unverified session restored")
	}
	b.resume(m, d, h, "5 GHz")
	if j := m.stations[d.MAC]; j.session != "id" || j.stamp != h.stamp || j.observed.IsZero() {
		t.Fatal("unchanged session lost")
	}
}

func TestAssociationSurvivesClockStepsButNotReconnect(t *testing.T) {
	now := time.Now()
	seconds := 3
	d := &device{}
	d.Seconds = &seconds
	d.AssociatedBoot = "103.425s"
	for _, skew := range []time.Duration{-39 * time.Minute, 39 * time.Minute} {
		j := join{start: now.Add(skew).Unix(), observed: now.Add(-3 * time.Second)}
		if !j.matches(d, now) || !j.matches(d, now.Add(4*time.Second)) {
			t.Fatal("clock step discarded active association")
		}
		other := *d
		other.AssociatedBoot = "103.426s"
		if j.matches(&other, now) {
			t.Fatal("reused association on rapid reconnect")
		}
		other.AssociatedBoot = ""
		if j.matches(&other, now) {
			t.Fatal("accepted missing boot stamp")
		}
	}
	stale := join{observed: now.Add(-20 * time.Second)}
	if stale.matches(d, now) {
		t.Fatal("stale event matched new association")
	}
}
