package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// KeyRef is the identifier returned by the pinned gateway in keyList.
func KeyRef(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:5])
}

// Scopes maps gateway key IDs to the models allowed on that key.
type Scopes map[string][]string

type upstreamKey struct {
	Allow      []string `json:"-"`
	ID         string
	Active, On bool
}

var errPool = errors.New("provider")

func readPool(ctx context.Context, auth, id string, spec Spec) (map[string]upstreamKey, error) {
	r, err := send(ctx, admin, "/magpie/admin/providers", auth, nil, nil)
	if err != nil {
		return nil, errPool
	}
	defer r.Body.Close()
	var list struct {
		Providers []struct {
			ID, Chat, Anthropic string
			KeyList             []upstreamKey
			AccountModels       Scopes
			Models              []struct {
				ID string
				On bool
			}
			NoModels bool
		}
	}
	if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&list) != nil {
		return nil, errPool
	}
	for _, p := range list.Providers {
		if p.ID != id {
			continue
		}
		if spec.Protocol == "chat" && p.Chat != spec.URL || spec.Protocol == "anthropic" && p.Anthropic != spec.URL {
			return nil, errPool
		}
		if spec.Models != nil {
			var selected []string
			for _, m := range p.Models {
				if m.On {
					selected = append(selected, m.ID)
				}
			}
			slices.Sort(selected)
			if !slices.Equal(selected, spec.Models) || p.NoModels != (len(selected) == 0) {
				return nil, errPool
			}
		}
		result := map[string]upstreamKey{}
		for _, k := range p.KeyList {
			k.Allow = p.AccountModels[strings.ToLower(k.ID)]
			slices.Sort(k.Allow)
			result[k.ID] = k
		}
		if len(result) != len(p.KeyList) || len(result) == 0 {
			return nil, errPool
		}
		return result, nil
	}
	return nil, errPool
}

// Only enabled keys leave the vault. Import before switching the preferred
// key, then retire obsolete keys. Never remove an unknown upstream account.
func syncPool(ctx context.Context, auth, id string, spec Spec, old, desired []string) error {
	if auth == "" || id == "" || len(desired) == 0 {
		return errPool
	}
	allowed := map[string]bool{}
	wanted := map[string]bool{}
	for _, key := range old {
		allowed[KeyRef(key)] = true
	}
	for _, key := range desired {
		if !ValidKey(key) || strings.Contains(key, ",") || wanted[KeyRef(key)] {
			return errPool
		}
		wanted[KeyRef(key)] = true
	}
	apply := func(action string, body map[string]any) error {
		body["id"] = id
		r, err := send(ctx, admin, "/magpie/admin/keys/"+action, auth, body, nil)
		if err != nil {
			return errPool
		}
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK {
			return errPool
		}
		return nil
	}
	noPicks := spec
	noPicks.Models = nil
	got, err := readPool(ctx, auth, id, noPicks)
	if err != nil {
		return err
	}
	var drop, add []string
	for ref, k := range got {
		if !k.On || !wanted[ref] && !allowed[ref] {
			return errPool
		}
		if !wanted[ref] {
			drop = append(drop, ref)
		}
	}
	for _, key := range desired {
		if _, ok := got[KeyRef(key)]; !ok {
			add = append(add, key)
		}
	}
	if len(add) > 0 && apply("import", map[string]any{"key": strings.Join(add, "\n")}) != nil {
		return errPool
	}
	primary := KeyRef(desired[0])
	if !got[primary].Active && apply("use", map[string]any{"ref": primary}) != nil {
		return errPool
	}
	if len(drop) > 0 && apply("remove-many", map[string]any{"refs": drop}) != nil {
		return errPool
	}
	got, err = readPool(ctx, auth, id, spec)
	if err != nil || len(got) != len(desired) {
		return errPool
	}
	for ref := range wanted {
		k := got[ref]
		if !k.On || k.Active != (ref == primary) {
			return errPool
		}
	}
	return nil
}

// Repeat the complete candidate set for every account. The gateway can
// otherwise treat a missing model as newly offered and retry it on this key.
func writeScopes(ctx context.Context, auth, id string, spec Spec, scopes Scopes) error {
	union := map[string]bool{}
	for _, m := range spec.Models {
		union[m] = true
	}
	for _, ms := range scopes {
		for _, m := range ms {
			union[m] = true
		}
	}
	offered := slices.Sorted(maps.Keys(union))
	for _, ref := range slices.Sorted(maps.Keys(scopes)) {
		allow := scopes[ref]
		if allow == nil {
			allow = []string{}
		} // restoring an unrestricted original
		body := map[string]any{"id": id, "account": ref, "allow": allow, "offered": offered}
		r, err := send(ctx, admin, "/magpie/admin/provider/accountmodels", auth, body, nil)
		if err != nil {
			return errPool
		}
		r.Body.Close()
		if r.StatusCode != http.StatusOK {
			return errPool
		}
	}
	got, err := readPool(ctx, auth, id, spec)
	if err != nil || len(got) != len(scopes) {
		return errPool
	}
	for ref, want := range scopes {
		k, ok := got[ref]
		if !ok || !slices.Equal(k.Allow, want) {
			return errPool
		}
	}
	return nil
}

// ChangePool returns a compensation for a local persistence failure.
func ChangePool(ctx context.Context, auth, id string, spec Spec, priorModels, old, desired []string, scopes Scopes) (func(), error) {
	existing := priorModels != nil
	if len(desired) == 0 || existing && len(old) == 0 {
		return nil, errPool
	}
	if len(scopes) != len(desired) {
		return nil, errPool
	}
	for _, key := range desired {
		ms := scopes[KeyRef(key)]
		if len(ms) == 0 || !ValidSelection(ms) || !slices.IsSorted(ms) {
			return nil, errPool
		}
	}
	original := spec
	original.Models = priorModels
	prior := Scopes{}
	if existing {
		got, err := readPool(ctx, auth, id, original)
		if err != nil || len(got) != len(old) {
			return nil, errPool
		}
		for _, key := range old {
			ref := KeyRef(key)
			k, ok := got[ref]
			if !ok {
				return nil, errPool
			}
			prior[ref] = k.Allow
		}
	}
	touched := false
	rollback := func() {
		undo, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if !existing {
			_ = DeleteProvider(undo, auth, id)
			return
		}
		if !slices.Equal(priorModels, spec.Models) {
			_ = SaveProvider(undo, auth, id, original, "", true)
		}
		if !slices.Equal(old, desired) {
			_ = syncPool(undo, auth, id, original, desired, old)
		}
		if touched || !slices.Equal(old, desired) {
			_ = writeScopes(undo, auth, id, original, prior)
		}
	}
	if !existing {
		if err := SaveProvider(ctx, auth, id, spec, desired[0], false); err != nil {
			return nil, err
		}
	} else if !slices.Equal(spec.Models, priorModels) {
		if err := SaveProvider(ctx, auth, id, spec, "", true); err != nil {
			rollback()
			return nil, err
		}
	}
	if err := syncPool(ctx, auth, id, spec, old, desired); err != nil {
		rollback()
		return nil, err
	}
	touched = true
	if err := writeScopes(ctx, auth, id, spec, scopes); err != nil {
		rollback()
		return nil, err
	}
	return rollback, nil
}
