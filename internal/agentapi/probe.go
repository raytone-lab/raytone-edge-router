package agentapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
)

// IssueProbeToken creates a credential for an isolated diagnostic session.
func IssueProbeToken() (string, Digest, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", Digest{}, err
	}
	token := "rb_" + base64.RawURLEncoding.EncodeToString(raw[:])
	return token, sha256.Sum256([]byte(token)), nil
}

// NewProbe accepts diagnostic tokens only. Use NewAccounts for Wi-Fi users.
func NewProbe(lookup Lookup) *Handler {
	return newHandler(lookup, func(_ *http.Request, token string) bool {
		return len(token) == 46 && strings.HasPrefix(token, "rb_")
	})
}
