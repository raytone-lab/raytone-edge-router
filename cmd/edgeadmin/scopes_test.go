package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

func TestIndependentOffers(t *testing.T) {
	b := &service{}
	spec := gateway.Catalog()["iruidong"]
	const a, beta = "sample-alpha-key", "sample-bravo-key"
	pool := providerPool{{Key: a}, {Key: beta}, {Key: "sample-off-key", Off: true}}
	c := providerChange{ID: "iruidong", Models: []string{"shared", "b"}, Keys: []keyChange{{Skip: []int{0}}, {}, {Off: true}}}
	ctx := context.Background()
	fetch := func(_ context.Context, _ string, _ gateway.Spec, key string) ([]string, error) {
		if key == a {
			return []string{"a", "shared"}, nil
		}
		if key != beta {
			t.Error("disabled key queried")
		}
		return []string{"b", "shared"}, nil
	}
	obj, err := b.discover(ctx, c, spec, pool, fetch)
	if err != nil || obj["coverage"].(map[string]int)["shared"] != 2 || !slices.Equal(obj["counts"].([]int), []int{2, 2, -2}) {
		t.Fatal("incorrect coverage")
	}
	c.Preview = obj["preview"].(string)
	scopes, err := b.applyScopes(c, spec, pool)
	if err != nil || !slices.Equal(scopes[gateway.KeyRef(a)], []string{"shared"}) || len(scopes[gateway.KeyRef(beta)]) != 2 {
		t.Fatal("incorrect per-key grant")
	}
	for _, models := range [][]string{{"a"}, {"unknown"}} {
		bad := c
		bad.Models = models
		if _, err = b.applyScopes(bad, spec, pool); err == nil {
			t.Fatal("unsupported route")
		}
	}
	pool[0], pool[1] = pool[1], pool[0]
	c.Keys[0], c.Keys[1] = c.Keys[1], c.Keys[0]
	if _, err = b.applyScopes(c, spec, pool); err != nil {
		t.Fatal("selection tied to position")
	}
	for _, skip := range [][]int{{0, 1}, {2}, {-1}, {1, 1}} {
		c.Keys[1].Skip = skip
		if _, err = b.applyScopes(c, spec, pool); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	c.Keys[1].Skip = nil
	spec.URL = "https://example.invalid"
	if _, err = b.applyScopes(c, spec, pool); err == nil {
		t.Fatal("endpoint mismatch")
	}
	obj, _ = b.discover(ctx, c, spec, pool, func(ctx context.Context, s string, g gateway.Spec, k string) ([]string, error) {
		if k == a {
			return nil, nil
		}
		return fetch(ctx, s, g, k)
	})
	if obj["preview"] != "" || obj["counts"].([]int)[1] != -1 {
		t.Fatal("partial refresh authorized")
	}
	var large []string
	for i := 0; i < 95; i++ {
		large = append(large, fmt.Sprintf("m%03d", i))
	}
	if !gateway.ValidSelection(large) {
		t.Fatal("95-model list rejected")
	}
}

func TestCrashRecovery(t *testing.T) {
	const variable = "RAYTONE_CRASH_TEST_PATH"
	if path := os.Getenv(variable); path != "" {
		b, err := openService(path)
		if err != nil {
			t.Fatal(err)
		}
		b.Providers["iruidong"] = modelList{"text"}
		pool := providerPool{{Key: token(20), Offered: []string{"a", "text"}, Skip: []int{0}}}
		if b.sealPool(&b.state, "iruidong", b.catalog()["iruidong"], pool) != nil {
			t.Fatal("pool")
		}
		if _, err = b.update(command{Action: "create", policy: policy{Name: "sample", WiFi: true, Models: []string{"iruidong/text"}, Limit: 900}}); err != nil {
			t.Fatal(err)
		}
		if _, err = b.db.Exec(`INSERT INTO calls(id,account,used) VALUES('committed',?,123)`, b.Owners[0].ID); err != nil {
			t.Fatal(err)
		}
		if _, err = b.db.Exec(`BEGIN; UPDATE calls SET used=999; DELETE FROM config`); err != nil {
			t.Fatal(err)
		}
		os.Exit(23)
	}
	path := filepath.Join(t.TempDir(), "edge.db")
	child := exec.Command(os.Args[0], "-test.run=^TestCrashRecovery$")
	child.Env = append(os.Environ(), variable+"="+path)
	if out, err := child.CombinedOutput(); err == nil || child.ProcessState.ExitCode() != 23 {
		t.Fatalf("child %v %s", err, out)
	}
	b, err := openService(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	if len(b.Owners) != 1 || !slices.Equal(b.Owners[0].Models, []string{"iruidong/text"}) {
		t.Fatal("grants lost")
	}
	a := b.Owners[0]
	if _, err = b.reveal(command{policy: policy{ID: a.ID, Revision: a.Revision}}); err != nil {
		t.Fatal("credential recovery")
	}
	p, err := b.pool("iruidong", b.catalog()["iruidong"])
	if err != nil || len(p) != 1 || len(p[0].Offered) != 2 || !slices.Equal(p[0].Skip, []int{0}) {
		t.Fatal("key scope lost")
	}
	var used int
	if err = b.db.QueryRow("SELECT used FROM calls WHERE account=?", a.ID).Scan(&used); err != nil || used != 123 {
		t.Fatal("wrong usage after crash")
	}
}
