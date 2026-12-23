package main

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"testing"
)

func TestProviderRevocationSets(t *testing.T) {
	const id = "rb-deepseek"
	models := modelList{"text", "lab/text"}
	for grants := range 16 {
		for selection := range 4 {
			before := state{Providers: map[string]modelList{id: models}}
			var selected modelList
			for j, m := range models {
				if selection&(1<<j) != 0 {
					selected = append(selected, m)
				}
			}
			confirmed := map[string]grantRevocation{}
			var want []owner
			for i, name := range []string{"a", "b"} {
				a := policy{ID: name, Revision: i + 1, Models: []string{"other/text", "rb-deepseek2/lab/text"}}
				kept := slices.Clone(a.Models)
				var removed []string
				for j, m := range models {
					if grants&(1<<(2*i+j)) == 0 {
						continue
					}
					route := id + "/" + m
					a.Models = append(a.Models, route)
					if selection&(1<<j) == 0 {
						removed = append(removed, route)
					} else {
						kept = append(kept, route)
					}
				}
				before.Owners = append(before.Owners, owner{policy: a})
				if len(removed) > 0 {
					confirmed[name] = grantRevocation{a.Revision, removed}
					a.Revision++
				}
				a.Models = kept
				want = append(want, owner{policy: a})
			}
			next := before
			next.Providers = map[string]modelList{id: selected}
			affected := next.pruneGrants(id)
			if !reflect.DeepEqual(next.Owners, want) || !next.confirmRevocations(before.Owners, affected, confirmed) {
				t.Fatalf("grants %d selection %d", grants, selection)
			}
			bad := maps.Clone(confirmed)
			bad["extra"] = grantRevocation{}
			cases := []map[string]grantRevocation{bad}
			for key, entry := range confirmed {
				missing := maps.Clone(confirmed)
				delete(missing, key)
				cases = append(cases, missing)
				for _, wrong := range []grantRevocation{{entry.Revision + 1, entry.Routes}, {entry.Revision, []string{"other/text"}}, {entry.Revision, []string{entry.Routes[0], entry.Routes[0]}}} {
					stale := maps.Clone(confirmed)
					stale[key] = wrong
					cases = append(cases, stale)
				}
			}
			for _, invalid := range cases {
				b := service{state: before}
				b.Owners = slices.Clone(before.Owners)
				b.Providers = maps.Clone(before.Providers)
				c := providerChange{ID: id, Previous: models, Models: selected, Remove: selection == 0, Revocations: invalid}
				if _, err := b.provider(context.Background(), c); err == nil || err.Error() != "conflict" || !reflect.DeepEqual(b.state, before) {
					t.Fatalf("grants %d selection %d confirmation %v: %v", grants, selection, invalid, err)
				}
			}
		}
	}
}
