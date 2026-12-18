package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestPrivateModelEndpoint(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Offline LAN endpoints must not depend on DNS.
	for _, endpoint := range []string{"http://192.168.8.20:11434/v1", "https://172.16.33.5:8443", "http://10.21.23.200", "https://192.168.8.22:443/api/v1"} {
		if !ValidCustom(ctx, Spec{Name: "LAN", Protocol: "chat", URL: endpoint}) {
			t.Error("rejected LAN endpoint", endpoint)
		}
	}
	for _, endpoint := range []string{
		"http://192.168.8.1:8080/v1", "https://127.0.0.1", "http://169.254.169.254",
		"http://224.0.0.1", "http://100.64.0.1", "http://8.8.8.8", "http://example.org",
		"http://[::ffff:10.2.3.4]", "http://[10.2.3.4]", "http://10.0.001.5", "http://10.1.2.3:",
		"http://10.1.2.3:0", "http://10.1.2.3:22", "http://10.1.2.3:65536", "http://10.1.2.3:080",
		"http://user@10.1.2.3", "http://10.1.2.3?q", "http://10.1.2.3#x", "http://10.1.2.3/../api",
		"http://10.1.2.3/%2fadmin", "ftp://10.1.2.3",
	} {
		if ValidCustom(ctx, Spec{Name: "LAN", Protocol: "anthropic", URL: endpoint}) {
			t.Error("accepted invalid endpoint", endpoint)
		}
	}
}

type providerTransport func(*http.Request) (*http.Response, error)

func (f providerTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestPreviewAndSave(t *testing.T) {
	prior, preview := admin, discovery
	defer func() { admin, discovery = prior, preview }()
	spec := Catalog()["rb-kimi"]
	const key = "test-provider-key"
	const credential = "test-admin-key"
	ctx := context.Background()
	var requests []string
	const one = `{"id":"first","on":true}`
	const two = `{"id":"org/text","on":true}`
	rows := two + "," + one
	none := "false"
	admin = &http.Client{Transport: providerTransport(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.Path)
		var result string
		switch r.URL.Path {
		case "/v1/magpie/admin/provider/list":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["key"] != key || body["chat"] != spec.URL || len(body) != 3 {
				t.Fatal("unexpected preview fields")
			}
			result = `{"models":[{"id":"org/text"},{"id":"first"},{"id":"first"},{"id":"bad id"},{"id":"test-provider-key"}],"embedIds":["embedding"]}`
		case "/v1/magpie/admin/provider/save":
			var data struct {
				Models   []string
				Key      string
				NoModels bool
			}
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || !slices.Equal(data.Models, spec.Models) || data.Key != "" || data.NoModels != (none == "true") {
				t.Fatal("saved wrong models or changed key")
			}
		case "/v1/magpie/admin/providers":
			result = `{"providers":[{"id":"rb-kimi","noModels":` + none + `,"chat":"` + spec.URL + `","key":{"set":true},"models":[` + rows + `]}]}`
		default:
			t.Fatal("unexpected route")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}
	discovery = admin
	models, err := ListModels(ctx, credential, spec, key)
	if err != nil || len(requests) != 1 || !slices.Equal(models, []string{"first", "org/text"}) {
		t.Fatal(err, requests)
	}
	spec.Models = models
	saveP := func() error { return SaveProvider(ctx, credential, "rb-kimi", spec, "", true) }
	if err = saveP(); err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []string{one, one + "," + two + `,{"id":"extra","on":true}`} {
		rows = wrong
		if saveP() == nil {
			t.Fatal("accepted mismatched provider")
		}
	}
	none = "true"
	rows = ""
	spec.Models = []string{}
	if err = saveP(); err != nil {
		t.Fatal(err)
	}
	spec.Models = nil
	if saveP() == nil {
		t.Fatal("missing selection cleared provider")
	}
}

func TestNativeProviderSwitch(t *testing.T) {
	prior := admin
	defer func() { admin = prior }()
	off := "false"
	admin = &http.Client{Transport: providerTransport(func(r *http.Request) (*http.Response, error) {
		var result string
		switch r.URL.Path {
		case "/v1/magpie/admin/providers":
			result = `{"providers":[{"id":"first","off":` + off + `},{"id":"other","off":false},{"id":"unknown"}]}`
		case "/v1/magpie/admin/provider/on", "/v1/magpie/admin/provider/off":
			var data map[string]string
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&data) != nil || len(data) != 1 || data["id"] != "first" {
				t.Fatal("switch must only send the provider ID")
			}
			if strings.HasSuffix(r.URL.Path, "/off") {
				off = "true"
			} else {
				off = "false"
			}
		default:
			t.Fatal("unexpected provider write")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}
	for _, want := range []bool{false, true} {
		if err := SetProviderEnabled(context.Background(), "test", "first", want); err != nil {
			t.Fatal(err)
		}
		got, err := ProviderSwitches(context.Background(), "test")
		if err != nil || len(got) != 2 || got["first"] != want || !got["other"] {
			t.Fatal(err, got)
		}
	}
}
