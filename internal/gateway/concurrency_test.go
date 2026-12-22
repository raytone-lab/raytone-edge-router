package gateway

import (
	"net/http"
	"testing"
)

func TestModelConnectionCapacity(t *testing.T) {
	for name, c := range map[string]*http.Client{"inference": inference, "completions": completions} {
		transport := c.Transport.(*http.Transport)
		if transport.MaxConnsPerHost != 8 || transport.MaxIdleConnsPerHost != 8 {
			t.Errorf("%s connections %d, idle %d", name, transport.MaxConnsPerHost, transport.MaxIdleConnsPerHost)
		}
	}
}
