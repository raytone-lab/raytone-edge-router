package main

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

// Preview results stay in RAM. The browser submits only the excluded indexes
// within each key's sorted list. Never trust a client-supplied list of offers.
type modelPreview struct {
	token, endpoint, revision string
	until                     time.Time
	offers                    map[string][]string
}

type listModels func(context.Context, string, gateway.Spec, string) ([]string, error)

func (b *service) discover(ctx context.Context, c providerChange, spec gateway.Spec, pool providerPool, list listModels) (object, error) {
	offers := make([][]string, len(pool))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 3)
	for i, row := range pool {
		if row.Off {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			ids, err := list(ctx, b.admin, spec, row.Key)
			if err == nil && len(ids) > 0 && gateway.ValidSelection(ids) {
				offers[i] = ids
			}
		}()
	}
	wg.Wait()
	counts := make([]int, len(pool))
	seen := map[string]int{}
	draft := modelPreview{endpoint: string(providerScope(c.ID, spec)), revision: c.Revision, offers: map[string][]string{}}
	complete := true
	for i, row := range pool {
		if row.Off {
			counts[i] = -2
			continue
		}
		if len(offers[i]) == 0 {
			counts[i] = -1
			complete = false
			continue
		}
		counts[i] = len(offers[i])
		draft.offers[gateway.KeyRef(row.Key)] = offers[i]
		for _, m := range offers[i] {
			seen[m]++
		}
	}
	if complete {
		draft.token = token(16)
		draft.until = time.Now().Add(20 * time.Minute)
		b.mu.Lock()
		if len(b.previews) >= 4 {
			b.previews = slices.Delete(b.previews, 0, 1)
		}
		b.previews = append(b.previews, draft)
		b.mu.Unlock()
	}
	return object{"models": slices.Sorted(maps.Keys(seen)), "counts": counts, "coverage": seen, "offers": offers, "preview": draft.token}, nil
}

func (b *service) applyScopes(c providerChange, spec gateway.Spec, pool providerPool) (gateway.Scopes, error) {
	invalid := errors.New("discovery")
	var offers map[string][]string
	if c.Preview != "" {
		for _, p := range b.previews {
			if p.token == c.Preview && p.revision == c.Revision && p.endpoint == string(providerScope(c.ID, spec)) && time.Now().Before(p.until) {
				offers = p.offers
				break
			}
		}
		if offers == nil {
			return nil, invalid
		}
	}
	scopes := gateway.Scopes{}
	covered := map[string]bool{}
	for i := range pool {
		k := &pool[i]
		ref := gateway.KeyRef(k.Key)
		if offers != nil && offers[ref] != nil {
			// Skip indexes are relative to the particular sorted response.
			// Keep exclusions by ID if a caller omits the new indexes.
			if (c.Keys == nil || c.Keys[i].Skip == nil) && len(k.Skip) != 0 {
				excluded := map[string]bool{}
				for _, j := range k.Skip {
					if j < 0 || j >= len(k.Offered) {
						return nil, invalid
					}
					excluded[k.Offered[j]] = true
				}
				k.Skip = nil
				for j, m := range offers[ref] {
					if excluded[m] {
						k.Skip = append(k.Skip, j)
					}
				}
			}
			k.Offered = offers[ref]
		}
		if !k.Off && (len(k.Offered) == 0 || offers != nil && offers[ref] == nil) {
			return nil, invalid
		}
		if c.Keys != nil && c.Keys[i].Skip != nil {
			k.Skip = append([]int(nil), c.Keys[i].Skip...)
		}
		skip := map[int]bool{}
		for _, j := range k.Skip {
			if j < 0 || j >= len(k.Offered) || skip[j] {
				return nil, invalid
			}
			skip[j] = true
		}
		if k.Off {
			continue
		}
		for j, m := range k.Offered {
			if !skip[j] {
				scopes[ref] = append(scopes[ref], m)
				covered[m] = true
			}
		}
		// An empty allow list means unrestricted access in the gateway.
		if len(scopes[ref]) == 0 {
			return nil, invalid
		}
	}
	for _, m := range c.Models {
		if !covered[m] {
			return nil, invalid
		}
	}
	return scopes, nil
}
