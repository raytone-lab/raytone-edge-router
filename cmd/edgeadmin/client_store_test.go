package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

func auditCall(t *testing.T, b *service, id string) object {
	t.Helper()
	page, err := b.audit(command{})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range page["calls"].([]object) {
		if row["id"] == id {
			return row
		}
	}
	t.Fatalf("missing audit row %s", id)
	return nil
}

func TestClientLedgerMigrationAndCleanup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE calls(id TEXT PRIMARY KEY,account TEXT,version INT,device TEXT,session TEXT,model TEXT,kid TEXT,at INT,day TEXT,reserved INT,used INT DEFAULT 0,status TEXT,code INT DEFAULT 0);
 INSERT INTO calls(id,account,device,session,model,at,day,reserved,used,status,code) VALUES('legacy','old','d','s','up/text',1,'2026-01-01',0,7,'settled',200);`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	b, err := openService(path)
	if err != nil {
		t.Fatal(err)
	}
	b.db.Close()
	if b, err = openService(path); err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	b.gatewayOK, b.wirelessOK = true, true
	b.Providers["up"] = modelList{"text"}
	b.Owners = []owner{{policy: policy{ID: "acct", WiFi: true, Models: []string{"up/text"}, Limit: 1_000_000}, Version: 1, KeyID: "key", GatewayID: "gateway", Secret: "test"}}
	b.synced["acct"] = true
	if _, err = b.db.Exec(`INSERT INTO sessions VALUES('station','acct',1,'device','5 GHz',unixepoch(),NULL)`); err != nil {
		t.Fatal(err)
	}
	var columns int
	if err = b.db.QueryRow(`SELECT count(*) FROM pragma_table_info('calls')`).Scan(&columns); err != nil || columns != 13 {
		t.Fatalf("calls schema changed: %d %v", columns, err)
	}
	legacy := auditCall(t, b, "legacy")
	if legacy["client"] != "" || legacy["clientVersion"] != "" || legacy["endpoint"] != "" || legacy["used"] != 7 {
		t.Fatalf("legacy metadata changed: %v", legacy)
	}
	body := []byte(`{"max_tokens":16,"messages":[{"content":"hello"}]}`)
	run := func(client, version, endpoint string) string {
		t.Helper()
		st := agentapi.Station{Binding: agentapi.Binding{Account: "acct", CredentialVersion: "key", Device: "device"}, Identity: gateway.Identity{Session: "station"}, GatewayKey: "test", Client: client, ClientVersion: version, Endpoint: endpoint}
		b.gatewayOK, b.wirelessOK = true, true
		id, status := b.reserve(context.Background(), st, "up/text", body)
		if status != 0 || id == "" {
			t.Fatalf("reserve failed: %q %d", id, status)
		}
		return id
	}
	id := run("Codex", "0.90.0", "/v1/chat/completions")
	if row := auditCall(t, b, id); row["client"] != "codex" || row["clientVersion"] != "0.90.0" || row["endpoint"] != "/v1/chat/completions" || row["held"] != len(body)+32+256+16 {
		t.Fatalf("metadata not persisted: %v", row)
	}
	cases := []struct {
		client, version, endpoint             string
		wantClient, wantVersion, wantEndpoint string
	}{
		{"playground", "9.9.9", "/v1/chat/completions", "", "", "/v1/chat/completions"},
		{"codex", "../../evil", "/v1/unknown", "codex", "", ""},
		{"codex", "1.2.3", "/playground", "playground", "", "/playground"},
		{"unknown", "1.2.3", "/v1/messages", "", "", "/v1/messages"},
	}
	for _, tc := range cases {
		row := auditCall(t, b, run(tc.client, tc.version, tc.endpoint))
		if row["client"] != tc.wantClient || row["clientVersion"] != tc.wantVersion || row["endpoint"] != tc.wantEndpoint {
			t.Fatalf("metadata %v: got %v", tc, row)
		}
	}
	if _, err = b.db.Exec(`CREATE TRIGGER abort_client BEFORE INSERT ON call_clients WHEN NEW.client='aider' BEGIN SELECT RAISE(ABORT,'test storage failure'); END`); err != nil {
		t.Fatal(err)
	}
	var before int
	if err = b.db.QueryRow(`SELECT count(*) FROM calls`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	st := agentapi.Station{Binding: agentapi.Binding{Account: "acct", CredentialVersion: "key", Device: "device"}, Identity: gateway.Identity{Session: "station"}, GatewayKey: "test", Client: "aider", ClientVersion: "0.1.0", Endpoint: "/v1/chat/completions"}
	if id, status := b.reserve(context.Background(), st, "up/text", body); id != "" || status != 503 {
		t.Fatalf("failed metadata write escaped: %q %d", id, status)
	}
	var after int
	if err = b.db.QueryRow(`SELECT count(*) FROM calls`).Scan(&after); err != nil || after != before {
		t.Fatalf("reservation survived metadata rollback: %d %d %v", before, after, err)
	}
	if _, err = b.db.Exec(`DROP TRIGGER abort_client`); err != nil {
		t.Fatal(err)
	}
	deleted := run("claude-code", "1.0.44", "/v1/messages")
	if _, err = b.db.Exec(`DELETE FROM calls WHERE id=?`, deleted); err != nil {
		t.Fatal(err)
	}
	var clients int
	if err = b.db.QueryRow(`SELECT count(*) FROM call_clients WHERE call_id=?`, deleted).Scan(&clients); err != nil || clients != 0 {
		t.Fatalf("deleted call kept metadata: %d %v", clients, err)
	}
	b.db.Close()
	if b, err = openService(path); err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	if row := auditCall(t, b, id); row["client"] != "codex" || row["clientVersion"] != "0.90.0" || row["endpoint"] != "/v1/chat/completions" {
		t.Fatalf("metadata lost on reopen: %v", row)
	}
	if page, err := b.audit(command{Day: day(time.Now())}); err != nil || len(page["calls"].([]object)) == 0 {
		t.Fatalf("filtered audit failed: %v %v", page, err)
	}
}
