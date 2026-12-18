package gateway

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

//go:embed catalog.json
var catalogue []byte

type Selection struct{ Model, Key string }
type Spec struct {
	Family   string   `json:"family,omitempty"`
	Variant  string   `json:"variant,omitempty"`
	Name     string   `json:"name"`
	Protocol string   `json:"protocol"`
	URL      string   `json:"url"`
	Models   []string `json:"models,omitempty"`
}

func Catalog() map[string]Spec {
	var out map[string]Spec
	if json.Unmarshal(catalogue, &out) != nil {
		panic("invalid embedded catalog")
	}
	return out
}

var modelName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:+-]*(/[a-zA-Z0-9][a-zA-Z0-9._:+-]*)*$`)
var hostName = regexp.MustCompile(`^([a-zA-Z0-9][-a-zA-Z0-9]*\.)+[a-zA-Z]{2,63}$`)
var basePath = regexp.MustCompile(`^(/[a-zA-Z0-9_-][a-zA-Z0-9._-]*)*$`)

func ValidModel(model string) bool { return len(model) <= 120 && modelName.MatchString(model) }

func ValidCustom(ctx context.Context, s Spec) bool {
	if s.Protocol != "chat" && s.Protocol != "anthropic" || s.Name == "" || len([]rune(s.Name)) > 48 || strings.IndexFunc(s.Name, unicode.IsControl) >= 0 || len(s.URL) > 400 {
		return false
	}
	u, e := url.Parse(s.URL)
	if e != nil || u.User != nil || !basePath.MatchString(u.Path) || s.URL != u.Scheme+"://"+u.Host+u.Path {
		return false
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		return validLANEndpoint(u, ip)
	}
	if u.Scheme != "https" || !hostName.MatchString(u.Host) {
		return false
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Host)
	if e != nil || len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("198.18.0.0/15").Contains(ip) {
			return false
		}
	}
	return true
}

// An administrator can explicitly select a private model server. Never
// resolve a hostname into this exception, even when upstream DNS is down.
func validLANEndpoint(u *url.URL, ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsPrivate() || ip.String() == "192.168.8.1" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if u.Host != ip.String() {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || u.Host != ip.String()+":"+strconv.FormatUint(port, 10) || (port < 1024 && port != 80 && port != 443) {
			return false
		}
	}
	local, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range local {
		prefix, err := netip.ParsePrefix(addr.String())
		if err != nil || !prefix.Contains(ip) {
			continue
		}
		if prefix.Addr() == ip {
			return false
		}
		if prefix.Bits() < 31 {
			network := prefix.Masked().Addr()
			if ip == network || !prefix.Contains(ip.Next()) {
				return false
			}
		}
	}
	return true
}

func ValidKey(key string) bool {
	return len(key) >= 10 && len(key) <= 1024 && strings.IndexFunc(key, func(c rune) bool { return c < 33 || c > 126 }) < 0
}

// SyncProviders creates a fresh, isolated set. Only the router admin's templates can
// choose an endpoint/protocol. No caller-supplied URL, flags or forwarding headers.
func SyncProviders(ctx context.Context, credential string, selected map[string]Selection) ([]string, error) {
	catalog := Catalog()
	invalid := errors.New("invalid provider selection")
	if credential == "" || len(selected) == 0 {
		return nil, invalid
	}
	var models []string
	for id, selection := range selected {
		spec, ok := catalog[id]
		if !ok || !slices.Contains(spec.Models, selection.Model) || !ValidKey(selection.Key) {
			return nil, invalid
		}
		spec.Models = []string{selection.Model}
		catalog[id] = spec
		models = append(models, id+"/"+selection.Model)
	}
	slices.Sort(models)
	return models, save(ctx, credential, catalog, selected, false)
}

// ListModels previews the unsaved form. The provider/models endpoint updates
// saved picks, so it must never be used to populate the add/edit dialog.
func ListModels(ctx context.Context, credential string, spec Spec, key string) ([]string, error) {
	failure := errors.New("discovery")
	if credential == "" || !ValidKey(key) || (spec.Protocol != "chat" && spec.Protocol != "anthropic") {
		return nil, failure
	}
	body := map[string]string{"name": spec.Name, spec.Protocol: spec.URL, "key": key}
	r, err := send(ctx, discovery, "/magpie/admin/provider/list", credential, body, nil)
	if err != nil {
		return nil, failure
	}
	defer r.Body.Close()
	var list struct {
		Models             []struct{ ID string }
		Truncated, HasMore bool
	}
	if r.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&list) != nil || list.Truncated || list.HasMore {
		return nil, failure
	}
	ids := []string{}
	for _, m := range list.Models {
		if ValidModel(m.ID) && !strings.Contains(m.ID, key) && !strings.Contains(m.ID, credential) {
			ids = append(ids, m.ID)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 || len(ids) > MaxProviderModels {
		return nil, failure
	}
	return ids, nil
}

const MaxProviderModels = 256

func ValidSelection(models []string) bool {
	if models == nil || len(models) > MaxProviderModels {
		return false
	}
	seen := map[string]bool{}
	for _, m := range models {
		if !ValidModel(m) || seen[m] {
			return false
		}
		seen[m] = true
	}
	return true
}
func SaveProvider(ctx context.Context, credential, id string, spec Spec, key string, existing bool) error {
	if credential == "" || id == "" || spec.Protocol != "chat" && spec.Protocol != "anthropic" || !ValidSelection(spec.Models) || !ValidKey(key) && !(existing && key == "") {
		return errors.New("invalid provider")
	}
	return save(ctx, credential, map[string]Spec{id: spec}, map[string]Selection{id: {Key: key}}, existing)
}
func save(ctx context.Context, credential string, catalog map[string]Spec, selected map[string]Selection, existing bool) error {
	for id, sel := range selected {
		spec := catalog[id]
		body := map[string]any{"id": id, "name": spec.Name, "key": sel.Key, spec.Protocol: spec.URL, "models": spec.Models, "noModels": len(spec.Models) == 0, "new": !existing, "icon": "generic"}
		r, err := send(ctx, admin, "/magpie/admin/provider/save", credential, body, nil)
		if err != nil {
			return errors.New("provider save unavailable")
		}
		r.Body.Close()
		if r.StatusCode != http.StatusOK {
			return errors.New("provider save " + id + " " + http.StatusText(r.StatusCode))
		}
	}
	r, err := send(ctx, admin, "/magpie/admin/providers", credential, nil, nil)
	if err != nil {
		return errors.New("providers unavailable")
	}
	defer r.Body.Close()
	var list struct {
		Providers []struct {
			ID, Chat, Anthropic string
			NoModels            bool
			Key                 struct{ Set bool }
			Models              []struct {
				ID string
				On bool
			}
		}
	}
	if r.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&list) != nil {
		return errors.New("provider list")
	}
	verified := map[string]bool{}
	for _, p := range list.Providers {
		_, ok := selected[p.ID]
		if !ok {
			continue
		}
		spec := catalog[p.ID]
		if p.NoModels != (len(spec.Models) == 0) || !p.Key.Set || (spec.Protocol == "chat" && p.Chat != spec.URL) || (spec.Protocol == "anthropic" && p.Anthropic != spec.URL) {
			return errors.New("provider readback " + p.ID)
		}
		enabled := []string{}
		for _, m := range p.Models {
			if m.On {
				enabled = append(enabled, m.ID)
			}
		}
		slices.Sort(enabled)
		if !slices.Equal(enabled, slices.Sorted(slices.Values(spec.Models))) {
			return errors.New("model readback " + p.ID)
		}
		verified[p.ID] = true
	}
	if len(verified) != len(selected) {
		return errors.New("model readback")
	}
	return nil
}

func DeleteProvider(ctx context.Context, credential, id string) error {
	if credential == "" || id == "" {
		return errors.New("invalid provider")
	}
	r, e := send(ctx, admin, "/magpie/admin/provider/delete", credential, map[string]string{"id": id}, nil)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return errors.New("provider delete")
	}
	return nil
}

// ProviderSwitches reads only routing state. Keys and model selections are
// independent of this flag, including while a provider is paused.
func ProviderSwitches(ctx context.Context, credential string) (map[string]bool, error) {
	r, err := send(ctx, admin, "/magpie/admin/providers", credential, nil, nil)
	if err != nil {
		return nil, errPool
	}
	defer r.Body.Close()
	var list struct {
		Providers []struct {
			ID  string
			Off *bool
		}
	}
	if r.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&list) != nil || list.Providers == nil {
		return nil, errPool
	}
	enabled := map[string]bool{}
	for _, p := range list.Providers {
		if p.Off != nil && p.ID != "" {
			enabled[p.ID] = !*p.Off
		}
	}
	return enabled, nil
}

func SetProviderEnabled(ctx context.Context, credential, id string, enabled bool) error {
	if credential == "" || id == "" {
		return errPool
	}
	action := "off"
	if enabled {
		action = "on"
	}
	r, err := send(ctx, admin, "/magpie/admin/provider/"+action, credential, map[string]string{"id": id}, nil)
	if err != nil {
		return errPool
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return errPool
	}
	return nil
}
