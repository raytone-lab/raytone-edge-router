package agentapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
)

// A generated 144-bit secret fits both a WPA2 passphrase and a Bearer token.
// The same value is used on every device of this account.
func NewWiFiPassword() (string, Digest, error) {
	var raw [18]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", Digest{}, err
	}
	pass := base64.RawURLEncoding.EncodeToString(raw[:])
	return pass, sha256.Sum256([]byte(pass)), nil
}

// Account is the effective policy for one owner. KeyID identifies the one
// active credential on all APs.
type Account struct {
	ID, KeyID           string
	PasswordDigest      Digest `json:"-"`
	WiFi, ModelsEnabled bool
	Models              map[string]bool
	GatewayKey          string `json:"-"`
}

// Connection comes from a reconciled AP event and station table. An online
// station with no verified IP still counts but cannot call a model.
type Connection struct {
	Device, Session, AP, KeyID string
	Address                    netip.Addr
	SourceVerified             bool
}

// A Snapshot must come from the trusted collector, never the client. Build a
// fresh immutable snapshot after policy changes, reassociation or rotation.
type Snapshot struct {
	ValidUntil time.Time
	Accounts   []Account
	Online     []Connection
}

var errUnverified = errors.New("unverified account or station state")

// Reject ambiguous versions, simultaneous associations and reused sessions.
func (s Snapshot) validate() error {
	if !time.Now().Before(s.ValidUntil) {
		return errUnverified
	}
	ids, keys, digests := map[string]bool{}, map[string]bool{}, map[Digest]bool{}
	for _, a := range s.Accounts {
		if a.ID == "" || a.KeyID == "" || a.PasswordDigest == (Digest{}) || ids[a.ID] || keys[a.KeyID] || digests[a.PasswordDigest] {
			return errUnverified
		}
		ids[a.ID], keys[a.KeyID], digests[a.PasswordDigest] = true, true, true
	}
	devices, sessions, ips := map[string]bool{}, map[string]bool{}, map[netip.Addr]bool{}
	for _, c := range s.Online {
		if c.Device == "" || c.Session == "" || c.AP == "" || devices[c.Device] || sessions[c.Session] {
			return errUnverified
		}
		devices[c.Device], sessions[c.Session] = true, true
		if ip := c.Address.Unmap(); ip.IsValid() {
			if ips[ip] {
				return errUnverified
			}
			ips[ip] = true
		}
	}
	return nil
}

func (s Snapshot) Devices(accountID string) ([]Connection, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	for _, a := range s.Accounts {
		if a.ID != accountID {
			continue
		}
		rows := []Connection{}
		for _, c := range s.Online {
			if c.KeyID == a.KeyID {
				rows = append(rows, c)
			}
		}
		return rows, nil
	}
	return nil, errUnverified
}

// Cleartext is opt-in for the specific LAN listener. Never trust a Host
// header alone or use forwarded headers to infer the local socket.
func NewAccounts(current func(context.Context) (Snapshot, error), lan string) *Handler {
	return newHandler(func(ctx context.Context, peer netip.Addr, d Digest) (Station, Grant) {
		s, err := current(ctx)
		if err != nil || s.validate() != nil {
			return Station{}, Grant{}
		}
		for _, a := range s.Accounts {
			if !a.WiFi || a.PasswordDigest != d {
				continue
			}
			st := s.ForAddress(peer)
			if st.Account == a.ID && st.CredentialVersion == a.KeyID {
				return st, Grant{Binding: st.Binding, Expires: s.ValidUntil}
			}
			// Valid credential on a different network or another owner's session.
			return Station{}, Grant{Binding: Binding{Account: a.ID, CredentialVersion: a.KeyID}, Expires: s.ValidUntil}
		}
		return Station{}, Grant{}
	}, func(r *http.Request, token string) bool {
		if r.TLS == nil {
			addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
			if lan == "" || !ok || addr == nil || !addr.IP.IsPrivate() || addr.String() != lan || r.Host != lan {
				return false
			}
		}
		if len(token) != 24 {
			return false
		}
		_, err := base64.RawURLEncoding.DecodeString(token)
		return err == nil
	})
}

// ForAddress resolves access to the optional information page. Agent
// requests additionally require the account credential.
func (s Snapshot) ForAddress(peer netip.Addr) Station {
	if !peer.Is4() || s.validate() != nil {
		return Station{}
	}
	for _, c := range s.Online {
		if !c.SourceVerified || c.Address.Unmap() != peer {
			continue
		}
		for _, a := range s.Accounts {
			if a.WiFi && a.KeyID == c.KeyID {
				return Station{Binding: Binding{Account: a.ID, CredentialVersion: a.KeyID, Device: c.Device}, Identity: gateway.Identity{Address: peer, Session: c.Session}, Active: true, Enabled: a.ModelsEnabled && len(a.Models) > 0, Models: a.Models, GatewayKey: a.GatewayKey}
			}
		}
	}
	return Station{}
}
