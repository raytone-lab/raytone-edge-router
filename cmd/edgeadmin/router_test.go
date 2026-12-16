//go:build linux && arm64

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

// A maintenance test on the router. No wireless identity, production bill,
// browser session or public listener is created by this test.
func TestRouterPolicy(t *testing.T) {
	if os.Getenv("RB_CHECK_POLICY") != "1" {
		t.Skip("manual router test")
	}
	b, e := openService(t.TempDir() + "/check.db")
	if e != nil {
		t.Fatal(e)
	}
	defer b.db.Close()
	admin, e := os.ReadFile(root + "admin")
	if e != nil {
		t.Fatal(e)
	}
	b.admin = strings.TrimSpace(string(admin))
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	b.Providers = map[string]modelList{"iruidong": {"glm-5.3"}, "rb-kimi": {"k3.1-pro"}}
	a := owner{policy: policy{ID: "check-" + token(4), WiFi: true, Limit: 4096, Models: b.models()}}
	b.Owners = []owner{a}
	acct := &b.Owners[0]
	defer func() {
		if acct.GatewayID != "" {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			_, ok := b.manage(ctx, "off-key", object{"key": acct.GatewayID})
			if !ok {
				t.Error("cleanup failed")
			}
		}
	}()
	if !b.provision(ctx, acct) {
		rows, ok := b.manage(ctx, "", nil)
		t.Log("readback", ok, "created", acct.GatewayID != "")
		for _, r := range rows.Keys {
			if r.Name == acct.ID {
				t.Log("policy", slices.Equal(r.Models, acct.Models), r.Limit, r.MaxConcurrency, r.NoQueue, r.Disabled, r.Off)
			}
		}
		t.Fatal("policy mismatch")
	}
	who := gateway.Identity{Address: netip.MustParseAddr("192.168.8.2"), Session: "check-" + token(8)}
	r, e := gateway.Models(ctx, acct.Secret, who)
	var models struct{ Data []struct{ ID string } }
	if !decode(r, e, &models) {
		t.Fatal("list")
	}
	var ids []string
	for _, m := range models.Data {
		ids = append(ids, m.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, acct.Models) {
		t.Fatalf("model list mismatch: %d entries", len(ids))
	}
	t.Log("verified models", ids)
	if os.Getenv("RB_CHECK_UPSTREAM") == "1" {
		cur, err := gateway.Usage(ctx, b.admin, "now")
		var start page
		if !decode(cur, err, &start) || start.Next == "" {
			t.Fatal("cursor")
		}
		// Only the station snapshot is synthetic. Exercise the public handler,
		// budget reservation, loopback gateway and upstream against a temporary ledger.
		pass, digest, err := agentapi.NewWiFiPassword()
		if err != nil {
			t.Fatal(err)
		}
		acct.KeyID = token(8)
		acct.Version = 1
		b.synced[acct.ID], b.wirelessOK, b.gatewayOK = true, true, true
		if _, err = b.db.Exec("INSERT INTO sessions VALUES(?,?,1,'probe','5 GHz',unixepoch(),NULL)", who.Session, acct.ID); err != nil {
			t.Fatal(err)
		}
		allow := map[string]bool{}
		for _, model := range ids {
			allow[model] = true
		}
		api := agentapi.NewAccounts(func(context.Context) (agentapi.Snapshot, error) {
			return agentapi.Snapshot{
				ValidUntil: time.Now().Add(time.Minute),
				Accounts:   []agentapi.Account{{ID: acct.ID, KeyID: acct.KeyID, PasswordDigest: digest, WiFi: true, ModelsEnabled: true, Models: allow, GatewayKey: acct.Secret}},
				Online:     []agentapi.Connection{{Device: "probe", Session: who.Session, AP: "test", KeyID: acct.KeyID, Address: who.Address, SourceVerified: true}},
			}, nil
		}, lanAddress)
		api.Reserve = b.reserve
		handler := b.public(api)
		local, err := net.ResolveTCPAddr("tcp", lanAddress)
		if err != nil {
			t.Fatal(err)
		}
		for i, model := range ids {
			stream := i%2 == 1
			id := agentapi.PublicID(model)
			body, _ := json.Marshal(object{"model": id, "max_tokens": 32, "stream": stream, "messages": []object{{"role": "user", "content": "Reply OK only."}}})
			req := httptest.NewRequestWithContext(context.WithValue(ctx, http.LocalAddrContextKey, local), http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
			req.RemoteAddr, req.Host = who.Address.String()+":32100", lanAddress
			req.Header.Set("Authorization", "Bearer "+pass)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			t.Log("chat", id, "stream", stream, w.Code, "bytes", w.Body.Len())
			if w.Code != http.StatusOK {
				t.Error("request failed", id)
				continue
			}
			if stream {
				if !w.Flushed || !bytes.Contains(w.Body.Bytes(), []byte("data: [DONE]")) || !bytes.Contains(w.Body.Bytes(), []byte(`"choices"`)) {
					t.Error("incomplete stream", id)
				}
			} else {
				var out struct{ Choices []json.RawMessage }
				if json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Choices) == 0 {
					t.Error("invalid completion", id)
				}
			}
		}
		for n := 0; n < 12; n++ {
			r, err := gateway.Usage(ctx, b.admin, start.Next)
			var p page
			if !decode(r, err, &p) {
				t.Fatal("usage decode")
			}
			if err = b.settle(p); err != nil {
				t.Fatal(err)
			}
			var count, used int
			b.db.QueryRow("SELECT count(*),coalesce(sum(used),0) FROM calls WHERE status='settled'").Scan(&count, &used)
			if count == len(ids) {
				t.Log("settled", count, used)
				break
			}
			if n == 11 {
				t.Error("matched", count, "of", len(ids), "rows", len(p.Rows))
			}
			time.Sleep(550 * time.Millisecond)
		}
	}
	acct.WiFi = false
	if !b.provision(ctx, acct) {
		t.Fatal("disable")
	}
	r, e = gateway.Models(ctx, acct.Secret, who)
	if e != nil {
		t.Fatal("disabled key transport")
	}
	defer r.Body.Close()
	t.Log("disabled key list", r.StatusCode)
}
