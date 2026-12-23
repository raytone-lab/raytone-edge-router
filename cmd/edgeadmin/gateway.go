package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"
)

const gatewayKeyCapacity = agentapi.MaxConcurrent

type gatewayKey struct {
	ID, Name string
	Models   []string
	Limit    struct {
		Period string
		Tokens int
	}
	MaxConcurrency         int
	NoQueue, Disabled, Off bool
}
type result struct {
	Keys   []gatewayKey
	Secret string
}

func decode(r *http.Response, e error, out any) bool {
	if e != nil {
		return false
	}
	defer r.Body.Close()
	return r.StatusCode == 200 && json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(out) == nil
}
func (b *service) manage(ctx context.Context, action string, payload any) (result, bool) {
	var o result
	r, e := gateway.Manage(ctx, b.admin, action, payload)
	ok := decode(r, e, &o)
	return o, ok
}
func (b *service) provision(ctx context.Context, a *owner) bool {
	enabled := a.WiFi && len(a.Models) > 0
	if !enabled && a.GatewayID == "" {
		return true
	}
	for _, m := range a.Models {
		if !slices.Contains(b.models(), m) {
			enabled = false
		}
	}
	if a.GatewayID == "" {
		prev, ok := b.manage(ctx, "", nil)
		if !ok {
			return false
		}
		for _, k := range prev.Keys {
			if k.Name == a.ID {
				return false
			}
		}
		out, ok := b.manage(ctx, "add-key", object{"name": a.ID})
		if !ok || out.Secret == "" {
			return false
		}
		for _, k := range out.Keys {
			if k.Name == a.ID {
				a.GatewayID = k.ID
				a.Secret = out.Secret
			}
		}
		if a.GatewayID == "" || b.save(b.state) != nil {
			return false
		}
	}
	set := func(action string, params object) bool {
		params["key"] = a.GatewayID
		_, ok := b.manage(ctx, action, params)
		return ok
	}
	if !enabled {
		return set("off-key", object{})
	}
	if !set("models-key", object{"models": a.Models}) || !set("limit-key", object{"limit": object{"period": "day", "tokens": a.Limit}}) || !set("concurrency-key", object{"maxConcurrency": gatewayKeyCapacity, "noQueue": true}) || !set("on-key", object{}) {
		return false
	}
	out, ok := b.manage(ctx, "", nil)
	if !ok {
		return false
	}
	for _, k := range out.Keys {
		if k.ID == a.GatewayID {
			slices.Sort(k.Models)
			return !k.Disabled && !k.Off && slices.Equal(k.Models, a.Models) && k.MaxConcurrency == gatewayKeyCapacity && k.NoQueue && k.Limit.Period == "day" && k.Limit.Tokens == a.Limit
		}
	}
	return false
}
func (b *service) models() []string {
	out := []string{}
	for id, models := range b.Providers {
		for _, m := range models {
			out = append(out, id+"/"+m)
		}
	}
	slices.Sort(out)
	return out
}

type keyChange struct {
	Skip     []int
	Ref, Key string
	Off      bool
}
type grantRevocation struct {
	Revision int
	Routes   []string
}

type providerChange struct {
	Preview                      string
	Enabled                      *bool
	Ref, Revision                string
	Keys                         []keyChange
	ID, Name, URL, Protocol, Key string
	Models, Previous             []string
	Remove                       bool
	Revocations                  map[string]grantRevocation
}

func (b *service) catalog() map[string]gateway.Spec {
	out := gateway.Catalog()
	maps.Copy(out, b.Custom)
	for id, spec := range out {
		spec.Models = nil
		out[id] = spec
	}
	return out
}

// A known ID always resolves to its stored endpoint and protocol.
func (c providerChange) endpoint(catalog map[string]gateway.Spec) (gateway.Spec, error) {
	if c.ID != "" {
		spec, known := catalog[c.ID]
		if !known || c.Name != "" || c.Protocol != "" || c.URL != "" {
			return gateway.Spec{}, errors.New("endpoint")
		}
		return spec, nil
	}
	spec := gateway.Spec{Name: strings.TrimSpace(c.Name), Protocol: c.Protocol, URL: strings.TrimRight(strings.TrimSpace(c.URL), "/")}
	for _, other := range catalog {
		if strings.EqualFold(other.Name, spec.Name) {
			return gateway.Spec{}, errors.New("duplicate")
		}
	}
	return spec, nil
}

func (b *service) resolvePool(c providerChange, spec gateway.Spec) (providerPool, providerPool, error) {
	var old providerPool
	if _, ok := b.Providers[c.ID]; ok {
		var err error
		old, err = b.pool(c.ID, spec)
		if err != nil {
			return nil, nil, err
		}
	}
	invalid := errors.New("endpoint")
	if c.Keys == nil {
		if c.Key == "" && len(old) > 0 {
			return old, slices.Clone(old), nil
		}
		if !gateway.ValidKey(c.Key) || strings.Contains(c.Key, ",") {
			return nil, nil, invalid
		}
		return old, providerPool{{Key: c.Key}}, nil
	}
	if c.Key != "" || len(c.Keys) == 0 || len(c.Keys) > 64 {
		return nil, nil, invalid
	}
	if c.Revision != b.poolRevision(c.ID) {
		return nil, nil, errors.New("conflict")
	}
	refs := map[string]poolEntry{}
	for _, k := range old {
		refs[gateway.KeyRef(k.Key)] = k
	}
	var next providerPool
	for _, k := range c.Keys {
		if k.Ref != "" {
			if k.Key != "" || refs[k.Ref].Key == "" {
				return nil, nil, errors.New("conflict")
			}
			k.Key = refs[k.Ref].Key
		}
		entry := refs[gateway.KeyRef(k.Key)]
		if entry.Key != "" && entry.Key != k.Key {
			return nil, nil, invalid
		}
		entry.Key, entry.Off = k.Key, k.Off
		next = append(next, entry)
	}
	if !next.valid() {
		return nil, nil, invalid
	}
	return old, next, nil
}

func (b *service) fetchModels(ctx context.Context, c providerChange) (object, error) {
	if c.Remove || c.Key != "" && !gateway.ValidKey(c.Key) {
		return nil, errors.New("endpoint")
	}
	b.mu.Lock()
	spec, err := c.endpoint(b.catalog())
	_, custom := b.Custom[c.ID]
	var pool providerPool
	if err == nil {
		_, pool, err = b.resolvePool(c, spec)
	}
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if (custom || c.ID == "") && !gateway.ValidCustom(ctx, spec) {
		return nil, errors.New("endpoint")
	}
	return b.discover(ctx, c, spec, pool, gateway.ListModels)
}

// Remove only the exact provider routes that are no longer selected. Never
// transfer a grant to another provider, even for an identically named model.
func (s *state) pruneGrants(id string) []int {
	var affected []int
	s.Owners = slices.Clone(s.Owners)
	for i := range s.Owners {
		a := &s.Owners[i]
		kept := slices.DeleteFunc(slices.Clone(a.Models), func(route string) bool {
			provider, model, _ := strings.Cut(route, "/")
			return provider == id && !slices.Contains(s.Providers[id], model)
		})
		if len(kept) == len(a.Models) {
			continue
		}
		a.Models = kept
		a.Revision++
		affected = append(affected, i)
	}
	return affected
}

// Magpie owns the switch. Never revoke a grant or rewrite a key pool to pause a provider.
func (b *service) routeEnabled(route string) bool {
	id, _, _ := strings.Cut(route, "/")
	return b.providerEnabled == nil || b.providerEnabled[id]
}

func (b *service) refreshSwitches(ctx context.Context) error {
	enabled, err := gateway.ProviderSwitches(ctx, b.admin)
	if err != nil {
		return err
	}
	managed := make(map[string]bool, len(b.Providers))
	for id := range b.Providers {
		if on, ok := enabled[id]; ok {
			managed[id] = on
		}
	}
	b.providerEnabled = managed
	b.switchesRead = time.Now()
	return nil
}

func (b *service) switchProvider(ctx context.Context, c providerChange) (object, error) {
	models, exists := b.Providers[c.ID]
	if !exists || c.Enabled == nil || c.Revision != b.poolRevision(c.ID) || c.Previous == nil || !slices.Equal(c.Previous, models) {
		return nil, errors.New("conflict")
	}
	if err := b.refreshSwitches(ctx); err != nil {
		return nil, err
	}
	on, known := b.providerEnabled[c.ID]
	if !known {
		return nil, errors.New("provider")
	}
	if on != *c.Enabled {
		err := gateway.SetProviderEnabled(ctx, b.admin, c.ID, *c.Enabled)
		// A lost reply can still mean the change was applied. Fail closed for
		// this provider until the periodic read succeeds.
		if b.refreshSwitches(ctx) != nil {
			b.providerEnabled = maps.Clone(b.providerEnabled)
			delete(b.providerEnabled, c.ID)
			b.switchesRead = time.Time{}
			return nil, errors.New("provider")
		}
		if actual, ok := b.providerEnabled[c.ID]; err != nil || !ok || actual != *c.Enabled {
			return nil, errors.New("provider")
		}
	}
	return object{"enabled": *c.Enabled}, nil
}

func (s *state) confirmRevocations(before []owner, affected []int, confirmed map[string]grantRevocation) bool {
	if len(confirmed) != len(affected) {
		return false
	}
	for _, i := range affected {
		a := before[i]
		change, ok := confirmed[a.ID]
		if !ok || change.Revision != a.Revision {
			return false
		}
		var removed []string
		for _, route := range a.Models {
			if !slices.Contains(s.Owners[i].Models, route) {
				removed = append(removed, route)
			}
		}
		slices.Sort(removed)
		slices.Sort(change.Routes)
		if !slices.Equal(removed, change.Routes) {
			return false
		}
	}
	return true
}

func (b *service) provider(ctx context.Context, c providerChange) (object, error) {
	invalid := errors.New("endpoint")
	id := c.ID
	current, existing := b.Providers[id]
	if existing != (c.Previous != nil) || !slices.Equal(current, c.Previous) || c.Remove && !existing {
		return nil, errors.New("conflict")
	}
	spec, err := c.endpoint(b.catalog())
	if err != nil {
		return nil, err
	}
	_, custom := b.Custom[id]
	if id == "" {
		custom = true
		id = "rb-" + token(5)
	}
	var undo func()
	s := b.state
	s.Providers = maps.Clone(b.Providers)
	s.Custom = maps.Clone(b.Custom)
	if s.Custom == nil {
		s.Custom = map[string]gateway.Spec{}
	}
	if existing && c.Revision != b.poolRevision(id) {
		return nil, errors.New("conflict")
	}
	if c.Remove {
		delete(s.Providers, id)
	} else {
		s.Providers[id] = c.Models
	}
	affected := s.pruneGrants(id)
	if !s.confirmRevocations(b.Owners, affected, c.Revocations) {
		return nil, errors.New("conflict")
	}
	if c.Remove {
		if gateway.DeleteProvider(ctx, b.admin, id) != nil {
			return nil, errors.New("provider")
		}
		delete(s.Custom, id)
		s.ProviderKeys = maps.Clone(s.ProviderKeys)
		delete(s.ProviderKeys, id)
	} else {
		if !existing && (len(b.Providers) >= 32 || len(c.Models) == 0) || c.Keys == nil && (!existing || c.Key != "") || !gateway.ValidSelection(c.Models) {
			return nil, invalid
		}
		if custom {
			if !gateway.ValidCustom(ctx, spec) {
				return nil, invalid
			}
			s.Custom[id] = spec
		}
		old, next, err := b.resolvePool(c, spec)
		if err != nil {
			return nil, err
		}
		scopes, err := b.applyScopes(c, spec, next)
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(old, next) {
			if err := b.sealPool(&s, id, spec, next); err != nil {
				return nil, err
			}
		}
		spec.Models = slices.Clone(c.Models)
		slices.Sort(spec.Models)
		undo, err = gateway.ChangePool(ctx, b.admin, id, spec, current, old.enabled(), next.enabled(), scopes)
		if err != nil {
			return nil, errors.New("provider")
		}
		s.Providers[id] = spec.Models
	}
	if err := b.save(s); err != nil {
		if undo != nil {
			undo()
		}
		return nil, err
	}
	b.switchesRead = time.Time{}
	_ = b.refreshSwitches(ctx)
	// Block stale grants immediately. A failed gateway update is retried by reconcile.
	for _, i := range affected {
		delete(b.synced, b.Owners[i].ID)
	}
	for _, i := range affected {
		if ctx.Err() != nil {
			break
		}
		a := &b.Owners[i]
		b.synced[a.ID] = b.provision(ctx, a)
	}
	return object{"ok": true, "id": id}, nil
}

type entry struct {
	ID, CallerKeyID, Origin string
	Seq, In, Out, Status    int
	Original                struct {
		Request string `json:"session_id"`
	} `json:"original_ids"`
}
type page struct {
	Rows []entry
	Next string `json:"next_cursor"`
}

func (b *service) settle(p page) error {
	tx, e := b.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, r := range p.Rows {
		id := r.Original.Request
		if r.Origin != "gateway" || r.ID == "" || id == "" || r.In < 0 || r.Out < 0 || r.Status < 200 {
			continue
		}
		var kid string
		e = tx.QueryRow(`SELECT kid FROM calls WHERE id=?`, id).Scan(&kid)
		if errors.Is(e, sql.ErrNoRows) {
			continue
		}
		if e != nil {
			return e
		}
		if kid != r.CallerKeyID {
			continue
		}
		n := r.In + r.Out
		if n == 0 && r.Status < 400 {
			continue
		}
		result, e := tx.Exec(`INSERT INTO records VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET seq=excluded.seq,tokens=excluded.tokens WHERE seq<excluded.seq AND req=excluded.req`, r.ID, r.Seq, id, n)
		if e != nil {
			return e
		}
		if changed, _ := result.RowsAffected(); changed == 0 {
			continue
		}
		status := "settled"
		if r.Status >= 400 {
			status = "rejected"
		}
		_, e = tx.Exec(`UPDATE calls SET used=(SELECT sum(tokens) FROM records WHERE req=?),reserved=0,status=?,code=? WHERE id=?`, id, status, r.Status, id)
		if e != nil {
			return e
		}
	}
	if _, e = tx.Exec(`UPDATE checkpoint SET cursor=? WHERE id=1`, p.Next); e != nil {
		return e
	}
	return tx.Commit()
}
func (b *service) reconcile() {
	b.reconcileFrom(gateway.Usage)
}

func (b *service) reconcileFrom(usage func(context.Context, string, string) (*http.Response, error)) {
	var cursor string
	if b.db.QueryRow("SELECT cursor FROM checkpoint").Scan(&cursor) != nil {
		b.mu.Lock()
		b.gatewayOK = false
		b.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	var p page
	r, e := usage(ctx, b.admin, cursor)
	ok := decode(r, e, &p) && p.Next != ""
	cancel()
	if ok && (p.Next != cursor || len(p.Rows) > 0) {
		ok = b.settle(p) == nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	ctx, cancel = context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if ok && time.Since(b.switchesRead) >= time.Minute {
		if err := b.refreshSwitches(ctx); err != nil && b.providerEnabled == nil {
			ok = false
		}
	}
	b.gatewayOK = ok
	if ok {
		for i := range b.Owners {
			a := &b.Owners[i]
			if !b.synced[a.ID] {
				b.synced[a.ID] = b.provision(ctx, a)
				break
			}
		}
	}
}
