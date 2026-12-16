package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"testing"
)

// Exercise the pinned admin API contract without changing a live key pool.
func TestAccountModelSync(t *testing.T) {
	prior := admin
	defer func() { admin = prior }()
	keys := []string{"test-alpha-key", "test-bravo-key"}
	a, b := KeyRef(keys[0]), KeyRef(keys[1])
	spec := Catalog()["rb-kimi"]
	spec.Models = []string{"shared"}
	want := Scopes{a: {"alpha", "shared"}, b: {"bravo", "shared"}}
	for _, mode := range []string{"success", "partial-write", "bad-readback"} {
		t.Run(mode, func(t *testing.T) {
			current := Scopes{a: {"shared"}}
			writes := 0
			admin = &http.Client{Transport: providerTransport(func(r *http.Request) (*http.Response, error) {
				status := 200
				var data bytes.Buffer
				switch r.URL.Path {
				case "/v1/magpie/admin/providers":
					p := map[string]any{"id": "rb-kimi", "chat": spec.URL, "accountModels": current,
						"keyList": []upstreamKey{{ID: a, Active: true, On: true}, {ID: b, On: true}},
						"models":  []map[string]any{{"id": "shared", "on": true}}}
					if err := json.NewEncoder(&data).Encode(map[string]any{"providers": []any{p}}); err != nil {
						t.Fatal(err)
					}
				case "/v1/magpie/admin/provider/accountmodels":
					writes++
					var in struct {
						ID, Account    string
						Allow, Offered []string
					}
					if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&in) != nil || in.ID != "rb-kimi" || want[in.Account] == nil || in.Allow == nil {
						t.Fatal("wrong key or request shape")
					}
					if writes <= 2 && (!slices.Equal(in.Allow, want[in.Account]) || !slices.Equal(in.Offered, []string{"alpha", "bravo", "shared"})) {
						t.Fatal("missing key restriction or sibling model")
					}
					if len(in.Allow) == 0 {
						delete(current, in.Account)
					} else {
						current[in.Account] = in.Allow
					}
					if writes == 2 && mode == "partial-write" {
						status = 500
					}
					if writes == 2 && mode == "bad-readback" {
						delete(current, a)
					}
				default:
					t.Fatal("unexpected provider mutation", r.URL.Path)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(&data)}, nil
			})}
			undo, err := ChangePool(context.Background(), "test-admin-key", "rb-kimi", spec, spec.Models, keys, keys, want)
			if mode == "success" {
				if err != nil || undo == nil || !reflect.DeepEqual(current, want) {
					t.Fatal("not applied")
				}
				undo()
			} else if err == nil || undo != nil {
				t.Fatal("accepted failed change")
			}
			if !reflect.DeepEqual(current, Scopes{a: {"shared"}}) || writes != 4 {
				t.Fatal("previous restrictions not restored")
			}
		})
	}
}
