package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	"maps"
	"os"
	"slices"
	"strings"
)

var errPassword = errors.New("credential")

// The wrapping key lives outside SQLite in the service's private work directory.
// Never replace a missing key if any account already has an encrypted password.
func (b *service) passwordCipher() (cipher.AEAD, error) {
	path := b.keyPath
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if len(b.ProviderKeys) > 0 {
			return nil, errPassword
		}
		for _, a := range b.Owners {
			if len(a.Sealed) > 0 {
				return nil, errPassword
			}
		}
		key := make([]byte, 32)
		rand.Read(key)
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, errPassword
		}
		_, e = f.Write(key)
		if e == nil {
			e = f.Sync()
		}
		if f.Close() != nil || e != nil {
			return nil, errPassword
		}
		info, err = os.Lstat(path)
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != 32 {
		return nil, errPassword
	}
	key, err := os.ReadFile(path)
	if err != nil || len(key) != 32 {
		return nil, errPassword
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errPassword
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (a *owner) contextID() []byte { return []byte(a.ID + "/" + a.KeyID) }
func (b *service) seal(a *owner, pass string) error {
	if len(pass) != 24 || sha256.Sum256([]byte(pass)) != a.Digest {
		return errPassword
	}
	g, err := b.passwordCipher()
	if err != nil {
		return err
	}
	a.Sealed = g.Seal(nil, nil, []byte(pass), a.contextID())
	return nil
}

// Called only by the authenticated management HTTPS handler, never by status.
func (b *service) reveal(c command) (object, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.account(c.ID)
	if a == nil || a.Revision != c.Revision {
		return nil, errors.New("conflict")
	}
	if len(a.Sealed) == 0 {
		return nil, errPassword
	}
	g, err := b.passwordCipher()
	if err != nil {
		return nil, err
	}
	pass, err := g.Open(nil, nil, a.Sealed, a.contextID())
	if err != nil || sha256.Sum256(pass) != a.Digest {
		return nil, errPassword
	}
	return object{"pass": string(pass)}, nil
}

// Private control socket only. A known password may fill a missing ciphertext,
// but cannot change credentials, permissions, sessions or wireless material.
func (b *service) restorePassword(c command) error {
	s := b.state
	s.Owners = slices.Clone(s.Owners)
	for i := range s.Owners {
		a := &s.Owners[i]
		if a.ID == c.ID && a.Revision == c.Revision && len(a.Sealed) == 0 {
			if err := b.seal(a, c.Pass); err != nil {
				return err
			}
			return b.save(s)
		}
	}
	return errors.New("conflict")
}

// Bind a saved credential to a provider and its immutable endpoint. The same
// wrapping key protects wireless passwords with a distinct associated-data format.
func providerScope(id string, spec gateway.Spec) []byte {
	return []byte("provider\x00" + id + "\x00" + spec.Protocol + "\x00" + spec.URL)
}

type poolEntry struct {
	Offered []string `json:"Offered,omitempty"`
	Skip    []int    `json:"Skip,omitempty"`
	Key     string
	Off     bool
}
type providerPool []poolEntry

func (p providerPool) enabled() []string {
	var keys []string
	for _, e := range p {
		if !e.Off {
			keys = append(keys, e.Key)
		}
	}
	return keys
}
func (p providerPool) valid() bool {
	if len(p) == 0 || len(p) > 64 || p[0].Off {
		return false
	}
	refs := map[string]bool{}
	for _, row := range p {
		ref := gateway.KeyRef(row.Key)
		if !gateway.ValidKey(row.Key) || strings.Contains(row.Key, ",") || refs[ref] {
			return false
		}
		refs[ref] = true
	}
	return true
}
func (b *service) sealPool(s *state, id string, spec gateway.Spec, p providerPool) error {
	if !p.valid() {
		return errPassword
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return errPassword
	}
	g, err := b.passwordCipher()
	if err != nil {
		return err
	}
	s.ProviderKeys = maps.Clone(s.ProviderKeys)
	if s.ProviderKeys == nil {
		s.ProviderKeys = map[string][]byte{}
	}
	s.ProviderKeys[id] = g.Seal(nil, nil, append([]byte{0}, raw...), providerScope(id, spec))
	return nil
}
func (b *service) pool(id string, spec gateway.Spec) (providerPool, error) {
	if _, ok := b.Providers[id]; !ok || len(b.ProviderKeys[id]) == 0 {
		return nil, errPassword
	}
	g, err := b.passwordCipher()
	if err != nil {
		return nil, err
	}
	raw, err := g.Open(nil, nil, b.ProviderKeys[id], providerScope(id, spec))
	if err != nil || len(raw) == 0 {
		return nil, errPassword
	}
	var rows providerPool
	if raw[0] != 0 {
		rows = providerPool{{Key: string(raw)}}
	} else if json.Unmarshal(raw[1:], &rows) != nil {
		return nil, errPassword
	}
	if !rows.valid() {
		return nil, errPassword
	}
	return rows, nil
}
func (b *service) poolRevision(id string) string {
	if len(b.ProviderKeys[id]) == 0 {
		return ""
	}
	sum := sha256.Sum256(b.ProviderKeys[id])
	return hex.EncodeToString(sum[:12])
}
func (b *service) poolViews() map[string]object {
	out := map[string]object{}
	catalog := b.catalog()
	for id := range b.ProviderKeys {
		p, err := b.pool(id, catalog[id])
		if err != nil {
			continue
		}
		rows := []object{}
		for _, k := range p {
			n := 4
			if len(k.Key) < 16 {
				n = 2
			}
			rows = append(rows, object{"ref": gateway.KeyRef(k.Key), "mask": k.Key[:n] + "••••••••" + k.Key[len(k.Key)-n:], "off": k.Off, "offered": k.Offered, "skip": k.Skip})
		}
		out[id] = object{"revision": b.poolRevision(id), "rows": rows}
	}
	return out
}
func (b *service) revealProvider(c providerChange) (object, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, err := b.pool(c.ID, b.catalog()[c.ID])
	if err != nil {
		return nil, err
	}
	for _, k := range p {
		if c.Ref == gateway.KeyRef(k.Key) || c.Ref == "" && len(p) == 1 {
			return object{"key": k.Key}, nil
		}
	}
	return nil, errors.New("conflict")
}

// Private control socket only. An import may only fill a missing entry for
// a configured provider, never replace a key or change the destination.
func (b *service) restoreProvider(c providerChange) error {
	spec, known := b.catalog()[c.ID]
	if _, ok := b.Providers[c.ID]; !known || !ok || len(b.ProviderKeys[c.ID]) != 0 || spec.Protocol != c.Protocol || spec.URL != c.URL {
		return errors.New("conflict")
	}
	s := b.state
	if err := b.sealPool(&s, c.ID, spec, providerPool{{Key: c.Key}}); err != nil {
		return err
	}
	return b.save(s)
}
