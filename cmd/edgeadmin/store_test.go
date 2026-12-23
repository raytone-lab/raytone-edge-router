package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

func TestSharedBalance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	b, e := openService(path)
	if e != nil {
		t.Fatal(e)
	}
	defer b.db.Close()
	b.Providers["up"] = modelList{"text"}
	pass, e := b.update(command{Action: "create", policy: policy{Name: "holder", WiFi: true, Models: []string{"up/text"}, Limit: 900}})
	if e != nil {
		t.Fatal(e)
	}
	a := b.Owners[0]
	raw, _ := json.Marshal(b.state)
	if len(pass) != 24 || a.Digest != sha256.Sum256([]byte(pass)) || bytes.Contains(raw, []byte(pass)) || a.PMK[0] == a.PMK[1] {
		t.Fatal("bad credential material")
	}
	b.Owners[0].GatewayID = "kid"
	b.Owners[0].Secret = "test"
	b.synced[a.ID] = true
	b.gatewayOK = true
	b.wirelessOK = true
	type answer struct {
		id     string
		status int
	}
	results := make(chan answer, 2)
	for _, dev := range []string{"phone", "pc"} {
		if _, e = b.db.Exec(`INSERT INTO sessions VALUES(?,?,1,?,'5 GHz',unixepoch(),NULL)`, dev, a.ID, dev); e != nil {
			t.Fatal(e)
		}
		go func() {
			st := agentapi.Station{Binding: agentapi.Binding{Account: a.ID, Device: dev, CredentialVersion: a.KeyID}, GatewayKey: "test", Identity: gateway.Identity{Session: dev}}
			id, status := b.reserve(context.Background(), st, "up/text", []byte(`{"max_tokens":300,"messages":[{"content":"hello"}]}`))
			results <- answer{id, status}
		}()
	}
	ok, deny := <-results, <-results
	if ok.status != 0 {
		ok, deny = deny, ok
	}
	if ok.status != 0 || deny.status != 429 {
		t.Fatal(ok.status, deny.status)
	}
	rec := entry{ID: "one", Seq: 1, CallerKeyID: "other", Origin: "gateway", In: 2, Out: 3, Status: 200}
	rec.Original.Request = ok.id
	apply := func() {
		if err := b.settle(page{Rows: []entry{rec}, Next: "next"}); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	if u, err := b.totals(a.ID, day(time.Now())); err != nil || u.Used != 0 || u.Held == 0 {
		t.Fatal("wrong caller changed balance")
	}
	rec.CallerKeyID = "kid"
	apply()
	apply()
	rec.Seq++
	rec.Out = 9
	apply()
	rec.Seq--
	rec.Out = 3
	apply()
	if _, e = b.update(command{Action: "rotate", policy: a.policy}); e != nil {
		t.Fatal(e)
	}
	if _, e = b.update(command{Action: "rotate", policy: a.policy}); e == nil {
		t.Fatal("stale write")
	}
	b.db.Close()
	b, e = openService(path)
	if e != nil {
		t.Fatal(e)
	}
	defer b.db.Close()
	if b.Owners[0].Digest == a.Digest || b.Owners[0].KeyID == a.KeyID || b.Owners[0].Version != 2 {
		t.Fatal("rotation not durable")
	}
	if u, err := b.totals(a.ID, day(time.Now())); err != nil || u.Used != 11 || u.Held != 0 {
		t.Fatal(u, err)
	}
	b.Owners[0].WiFi = false
	b.synced[a.ID] = true
	b.wirelessOK = true
	if e = b.remove(command{policy: b.Owners[0].policy}); e == nil || e.Error() != "history" {
		t.Fatal("audit history should survive")
	}
	m := &monitor{stations: map[string]join{}}
	b.event(m, "<3>AP-STA-CONNECTED 02:00:00:00:00:01 keyid=rbfirst keyid=rbsecond")
	if len(m.stations) != 0 {
		t.Fatal("ambiguous keyid")
	}
}
func TestRateLimitAndLateUsage(t *testing.T) {
	b, err := openService(filepath.Join(t.TempDir(), "edge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	for _, id := range []string{"busy", "inflight"} {
		if _, err := b.db.Exec(`INSERT INTO calls(id,account,kid,day,reserved,status) VALUES (?,'a','kid',?,400,'pending')`, id, day(time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	check := func(code, used int) {
		t.Helper()
		var status string
		var actual int
		if err := b.db.QueryRow(`SELECT status,code FROM calls WHERE id='busy'`).Scan(&status, &actual); err != nil || actual != code || (code == 429 && status != "rejected") || (code == 200 && status != "settled") {
			t.Fatal(err, actual, status)
		}
		if u, err := b.totals("a", day(time.Now())); err != nil || u.Used != used || u.Held != 400 {
			t.Fatal(err, u)
		}
	}
	b.rateLimited("busy")
	b.rateLimited("busy")
	check(429, 0)
	r := entry{ID: "late", Seq: 1, CallerKeyID: "kid", Origin: "gateway", In: 2, Out: 5, Status: 200}
	r.Original.Request = "busy"
	if err := b.settle(page{Rows: []entry{r, r}, Next: "next"}); err != nil {
		t.Fatal(err)
	}
	b.rateLimited("busy")
	check(200, 7)
}

const testAdminIP = "192.168.8.137"
const testAdminMAC = "02:12:34:56:78:90"

func TestConsoleAuthentication(t *testing.T) {
	currentIP, currentMAC := testAdminIP, testAdminMAC
	h := consoleHandler{
		wiredMAC: func(ip netip.Addr) string {
			if ip.String() == currentIP {
				return currentMAC
			}
			return ""
		},
		sessions: map[string]consoleSession{},
		verify:   func(ctx context.Context, p string) bool { return p == "unit" },
	}
	req := func(path, key, origin, addr string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(`{"pass":"unit"}`))
		r.Host = management
		r.RemoteAddr = addr + ":50000"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Edge-Console", "1")
		r.Header.Set("X-Edge-Session", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	origin := managementOrigin
	if req("/api/login", "", origin, "192.168.8.60").Code != 403 || req("/api/login", "", "https://example.net", testAdminIP).Code != 403 || req("/api/accounts", "", origin, testAdminIP).Code != 401 {
		t.Fatal("admin access")
	}
	if req("/api/login", "", "https://"+management, testAdminIP).Code != 403 || req("/api/login", "", "", testAdminIP).Code != 403 {
		t.Fatal("wrong or missing Origin")
	}
	var reply struct{ Session string }
	if json.Unmarshal(req("/api/login", "", origin, testAdminIP).Body.Bytes(), &reply) != nil || reply.Session == "" {
		t.Fatal("admin login")
	}
	currentMAC = ""
	if req("/api/accounts", reply.Session, origin, testAdminIP).Code != 403 {
		t.Fatal("session persisted across change of port")
	}
	currentMAC = "02:12:34:56:78:91"
	if req("/api/accounts", reply.Session, origin, testAdminIP).Code != 401 || req("/api/logout", reply.Session, origin, testAdminIP).Code != 401 {
		t.Fatal("another computer could use the first computer's session")
	}
	currentMAC = testAdminMAC
	currentIP = "192.168.8.149"
	if req("/api/logout", reply.Session, origin, currentIP).Code != 200 || req("/api/accounts", reply.Session, origin, currentIP).Code != 401 {
		t.Fatal("admin logout")
	}
}

func TestProtectProviderEndpoint(t *testing.T) {
	b := service{state: state{Providers: map[string]modelList{"iruidong": {"glm-5.3"}}, Owners: []owner{{policy: policy{Models: []string{"iruidong/glm-5.3"}}}}}}
	for _, c := range []providerChange{{ID: "iruidong", Previous: []string{"glm-5.3"}, URL: "https://example.com", Models: []string{"glm-5.3"}}, {Name: "demo", Protocol: "chat", URL: "https://192.168.8.1", Models: []string{"text"}, Key: "test-not-real"}, {Name: "demo", Protocol: "chat", URL: "http://example.com/v1", Models: []string{"text"}, Key: "test-not-real"}} {
		if _, e := b.provider(context.Background(), c); e == nil || e.Error() != "endpoint" {
			t.Fatal(e)
		}
	}
}

func TestProviderAccess(t *testing.T) {
	b, err := openService(filepath.Join(t.TempDir(), "edge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	if err = json.Unmarshal([]byte(`{"Providers":{"iruidong":"text","rb-kimi":["first","second","lab/text"]}}`), &b.state); err != nil || len(b.models()) != 4 {
		t.Fatal(err, b.models())
	}
	if _, err = b.update(command{Action: "create", policy: policy{Name: "test", WiFi: true, Models: []string{"rb-kimi/first", "rb-kimi/second", "rb-kimi/lab/text"}, Limit: 900}}); err != nil {
		t.Fatal(err)
	}
	old := b.Owners[0]
	b.Owners = append(b.Owners, owner{policy: policy{Name: "other", Models: []string{"iruidong/text", "rb-kimi/lab/text"}}}, owner{policy: policy{Name: "unaffected", Models: []string{"iruidong/text"}}})
	b.Providers["rb-kimi"] = modelList{"first", "new"}
	s := b.state
	changed := s.pruneGrants("rb-kimi")
	if len(changed) != 2 || len(s.Owners[0].Models) != 1 || s.Owners[0].Models[0] != "rb-kimi/first" || len(s.Owners[1].Models) != 1 || s.Owners[1].Models[0] != "iruidong/text" || s.Owners[2].Revision != 0 || len(b.Owners[0].Models) != 3 {
		t.Fatal("incorrect grant pruning")
	}
	s.Providers["rb-kimi"] = modelList{}
	if len(s.pruneGrants("rb-kimi")) != 1 {
		t.Fatal("last grant not revoked")
	}
	a := s.Owners[0]
	if !a.WiFi || a.Limit != old.Limit || a.Digest != old.Digest || a.KeyID != old.KeyID || a.Revision != old.Revision+2 || len(a.Models) != 0 {
		t.Fatal("Wi-Fi or quota changed")
	}
	if err = b.save(s); err != nil {
		t.Fatal(err)
	}
	if _, err = b.update(command{Action: "edit", policy: old.policy}); err == nil || err.Error() != "conflict" {
		t.Fatal("stale form restored grant")
	}
	for _, change := range []providerChange{{ID: "rb-kimi", URL: "https://example.com", Key: "synthetic-key"}, {ID: "rb-kimi", Key: "bad"}, {ID: "not-known", Key: "synthetic-key"}, {Name: "test", URL: "https://127.0.0.1", Protocol: "chat", Key: "synthetic-key"}} {
		if _, err = b.dispatch(command{Action: "fetch-models", Provider: change}); err == nil || err.Error() != "endpoint" {
			t.Fatal(err)
		}
	}
}

func TestDailyUsageBeyondAuditPage(t *testing.T) {
	b, err := openService(filepath.Join(t.TempDir(), "edge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	_, err = b.db.Exec(`WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<106)
 INSERT INTO calls(id,account,device,session,model,at,day,reserved,used,status)
 SELECT x,CASE WHEN x=105 THEN 'b' ELSE 'a' END,'device','session','up/text',1,
 CASE WHEN x=106 THEN '2026-12-15' ELSE '2026-12-16' END,
 CASE WHEN x=104 THEN 42 ELSE 0 END, CASE WHEN x IN (103,104) THEN 0 ELSE 5 END,
 CASE x WHEN 103 THEN 'rejected' WHEN 104 THEN 'pending' ELSE 'settled' END FROM n`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.db.Exec("INSERT INTO call_clients SELECT id, 'codex','0.178.0','/v1/responses' FROM calls WHERE rowid%2=0"); err != nil {
		t.Fatal(err)
	}
	page, err := b.audit(command{policy: policy{ID: "a"}})
	if err != nil || len(page["calls"].([]object)) != 100 {
		t.Fatal(err)
	}
	for _, scope := range []command{{}, {policy: policy{ID: "a"}}, {policy: policy{ID: "a"}, Session: "session", Day: "2026-12-16"}} {
		next := 106
		if scope.Day != "" {
			next = 104
		}
		for {
			page, err = b.audit(scope)
			if err != nil {
				t.Fatal(err)
			}
			rows := page["calls"].([]object)
			for _, row := range rows {
				if scope.ID != "" && next == 105 {
					next--
				}
				want := ""
				if next%2 == 0 {
					want = "codex"
				}
				if row["row"] != next || row["client"] != want {
					t.Fatalf("cursor %d got %v", next, row)
				}
				scope.Before = int64(next)
				next--
			}
			if len(rows) < 100 {
				break
			}
		}
		if next != 0 {
			t.Fatalf("missing rows at %d", next)
		}
	}
	for id, want := range map[string]usage{"a": {104, 510, 42}, "b": {1, 5, 0}, "unused": {}} {
		got, err := b.totals(id, "2026-12-16")
		if err != nil || got != want {
			t.Fatalf("%s: %v, %v", id, got, err)
		}
	}
}

func TestProviderSwitchPreservesGrantsAndBlocksStaleRoute(t *testing.T) {
	b := service{providerEnabled: map[string]bool{"a": true, "b": true}}
	a := &owner{policy: policy{Models: []string{"a/x", "b/x"}}}
	st := agentapi.Station{Models: map[string]bool{"a/x": true, "b/x": true}}
	if !b.canReserve(a, st, "auto/x") {
		t.Fatal("missing shared model")
	}
	b.providerEnabled["a"] = false
	if b.canReserve(a, st, "auto/x") || b.canReserve(a, st, "a/x") || !b.canReserve(a, st, "b/x") {
		t.Fatal("paused route still reachable or alternate route lost")
	}
	b.providerEnabled["a"] = true
	if !b.canReserve(a, st, "auto/x") || !b.canReserve(a, st, "a/x") {
		t.Fatal("grant lost")
	}
}

func TestConcurrentReservationsRespectSharedBudgetAndRollback(t *testing.T) {
	body := json.RawMessage(`{"messages":[{"role":"user","content":"hello"}],"max_tokens":512}`)
	hold := len(body) + 32 + 256 + 512
	for _, quota := range []int{1, 4, 31, 32, 63, 127, 128} {
		b, err := openService(filepath.Join(t.TempDir(), "store.db"))
		if err != nil {
			t.Fatal(err)
		}
		b.gatewayOK, b.wirelessOK = true, true
		b.Providers["up"] = modelList{"text"}
		b.Owners = []owner{{policy: policy{ID: "shared", WiFi: true, Models: []string{"up/text"}, Limit: quota * hold}, Version: 1, KeyID: "key", GatewayID: "gateway", Secret: "test"}}
		b.synced["shared"] = true
		stations := make([]agentapi.Station, 32)
		for i := range stations {
			id := fmt.Sprint(i)
			if _, err = b.db.Exec("INSERT INTO sessions VALUES(?,'shared',1,?,'5 GHz',unixepoch(),NULL)", id, id); err != nil {
				t.Fatal(err)
			}
			stations[i] = agentapi.Station{Binding: agentapi.Binding{Account: "shared", CredentialVersion: "key", Device: id}, Identity: gateway.Identity{Session: id}, GatewayKey: "test"}
		}
		if _, err = b.db.Exec("CREATE TRIGGER abort_batch BEFORE INSERT ON calls WHEN NEW.device='1' BEGIN SELECT RAISE(ABORT,'test storage failure'); END"); err != nil {
			t.Fatal(err)
		}
		for _, st := range stations[:2] {
			b.pending = append(b.pending, &reservation{ctx: context.Background(), station: st, hold: hold / 2, model: "up/text", done: make(chan struct{})})
		}
		batch := b.pending
		b.flushReservations()
		for _, r := range batch {
			<-r.done
			if r.id != "" || r.status != 503 {
				t.Fatal("reservation escaped failed transaction")
			}
		}
		if _, err = b.db.Exec("DROP TRIGGER abort_batch"); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if id, status := b.reserve(ctx, stations[0], "up/text", body); id != "" || status != 503 {
			t.Fatal("canceled request consumed quota")
		}
		start := make(chan struct{})
		results := make(chan int, 128)
		for i := range 128 {
			go func() {
				<-start
				st := stations[i%32]
				st.Client = []string{"codex", "omp", "claude-code", ""}[i%4]
				st.ClientVersion = fmt.Sprintf("1.0.%d", i)
				st.Endpoint = "/v1/responses"
				id, status := b.reserve(context.Background(), st, "up/text", body)
				if status == 0 {
					var client, version string
					if st.Client == "" {
						st.ClientVersion = ""
					}
					if err := b.db.QueryRow("SELECT client,client_version FROM call_clients WHERE call_id=?", id).Scan(&client, &version); err != nil || client != st.Client || version != st.ClientVersion {
						t.Errorf("mixed concurrent request metadata: %s %s %v", client, version, err)
					}
				}
				if (id == "") != (status != 0) {
					status = -1
				}
				results <- status
			}()
		}
		close(start)
		statusCounts := map[int]int{}
		for range 128 {
			statusCounts[<-results]++
		}
		var n, reserved int
		if err = b.db.QueryRow("SELECT count(*),coalesce(sum(reserved),0) FROM calls").Scan(&n, &reserved); err != nil || n != quota || reserved != quota*hold || statusCounts[0] != quota || statusCounts[429] != 128-quota {
			t.Fatal(err, n, reserved, quota, statusCounts)
		}
		if err = b.db.QueryRow("SELECT count(*) FROM call_clients").Scan(&n); err != nil || n != quota {
			t.Fatal(err, n, quota)
		}
		if err = b.db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
