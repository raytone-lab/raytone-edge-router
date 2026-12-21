package agentapi

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicCatalogOnlyProjectsCapabilitiesFromAuthorizedExactRoutes(t *testing.T) {
	for i := 1; i <= 64; i++ {
		window := 32768 + i*8000
		field := []string{"context_window", "context_length", "max_input_tokens"}[i%3]
		levels := []string{`"supported_reasoning_levels":[{"effort":"low","description":"private"},{"effort":"high"}]`, `"reasoning_levels":["low","high"]`}[i%2]
		upstream := fmt.Sprintf(`{"data":[{"id":"secret/m","context_window":10},{"id":"first/m","context_window":11},{"id":"second/m","context_window":12},{"id":"auto/m","%s":%d,%s,"reasoning":true,"default_reasoning_level":"high","owned_by":"private","base_instructions":"private"},{"id":"first/other","reasoning":false,"context_window":-9,"supported_reasoning_levels":"bad"},{"id":"first/hidden","context_length":777}]}`, field, window, levels)
		w := httptest.NewRecorder()
		models(w, strings.NewReader(upstream), Routes(map[string]bool{"first/m": true, "second/m": true, "first/other": true, "first/hidden": false}))
		var page struct {
			Data []struct {
				ID        string
				Context   int                       `json:"context_window"`
				Levels    []struct{ Effort string } `json:"supported_reasoning_levels"`
				Default   string                    `json:"default_reasoning_level"`
				Reasoning *bool
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Data) != 2 || strings.ContainsAny(w.Body.String(), "/") || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Body.String())
		}
		m, other := page.Data[0], page.Data[1]
		if m.ID != "m" || m.Context != window || len(m.Levels) != 2 || m.Levels[0].Effort != "low" || m.Levels[1].Effort != "high" || m.Default != "high" || m.Reasoning == nil || !*m.Reasoning || other.ID != "other" || other.Context != 0 || len(other.Levels) != 0 || other.Reasoning == nil || *other.Reasoning {
			t.Fatal(w.Body.String())
		}
	}
}
