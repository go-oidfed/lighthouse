package adminapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// setupFederationEndpointApp wires a real storage-backed app for federation
// endpoint admin handlers (routes live at /federation-endpoints/...).
func setupFederationEndpointApp(t *testing.T) (*fiber.App, model.FederationEndpointStore) {
	t.Helper()
	store := newTestStorage(t)
	feStore := storage.NewFederationEndpointStorage(store.DB())
	app := fiber.New()
	registerFederationEndpoints(app, feStore, mockLighthouseController{})
	return app, feStore
}

// TestFederationEndpointsHandlers_Patch verifies the merge-patch behaviour on
// a real endpoint: config is merged into the existing JSON blob, null path
// clears it, and scalar fields update independently.
func TestFederationEndpointsHandlers_Patch(t *testing.T) {
	t.Parallel()
	app, feStore := setupFederationEndpointApp(t)

	body := `{"type":"fetch","path":"/fetch","url":"https://lh.example.org/fetch","config":"{\"a\":{\"b\":1},\"c\":2}"}`
	req := httptest.NewRequest("POST", "/federation-endpoints", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusCreated)

	// Merge config: nested "a" deep-merges, "d" is added, "c" stays.
	req = httptest.NewRequest("PATCH", "/federation-endpoints/fetch", strings.NewReader(`{"config":{"a":{"b":9},"d":3}}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	item, err := feStore.GetByType(model.EndpointTypeFetch)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	for want, cfg := range map[string]string{
		`"a":{"b":9}`: item.Config,
		`"c":2`:       item.Config,
		`"d":3`:       item.Config,
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("merged config %q missing %s", cfg, want)
		}
	}

	// Null config key removal: "c":null must remove c.
	req = httptest.NewRequest("PATCH", "/federation-endpoints/fetch", strings.NewReader(`{"config":{"c":null}}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	item, _ = feStore.GetByType(model.EndpointTypeFetch)
	if strings.Contains(item.Config, `"c"`) {
		t.Errorf("config key removed via null, got %q", item.Config)
	}

	// Null path clears it (route disabled).
	req = httptest.NewRequest("PATCH", "/federation-endpoints/fetch", strings.NewReader(`{"path":null,"auth_enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	item, _ = feStore.GetByType(model.EndpointTypeFetch)
	if item.Path != nil {
		t.Errorf("path must be cleared by null, got %v", *item.Path)
	}
	if !item.AuthEnabled {
		t.Error("auth_enabled must be true after patch")
	}

	// Wrong JSON types for nullable fields → 400 with a field-specific message.
	for _, body := range []string{`{"path":123}`, `{"url":true}`, `{"auth_trust_anchors":[1,2]}`, `{"config":123}`} {
		req = httptest.NewRequest("PATCH", "/federation-endpoints/fetch", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody = doRequest(t, app, req)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("PATCH %s: expected 400, got %d (%s)", body, resp.StatusCode, respBody)
		}
	}

	// PATCH a valid-but-missing type → 404.
	req = httptest.NewRequest("PATCH", "/federation-endpoints/enroll", strings.NewReader(`{"path":"/x"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	assertStatus(t, resp, respBody, http.StatusNotFound)
}

// TestMergeConfigJSON covers the RFC 7386 style merge helper directly.
func TestMergeConfigJSON(t *testing.T) {
	cases := []struct {
		name     string
		existing string
		patch    string
		want     string
	}{
		{"deep-merge", `{"a":{"b":1},"c":2}`, `{"a":{"b":9},"d":3}`, `{"a":{"b":9},"c":2,"d":3}`},
		{"null-removes-key", `{"a":1,"b":2}`, `{"a":null}`, `{"b":2}`},
		{"empty-existing", "", `{"a":1}`, `{"a":1}`},
		{"patch-replaces-nonobject-existing", `"str"`, `{"a":1}`, `{"a":1}`},
		{"nonobject-patch-replaces", `{"a":1}`, `[1,2]`, `[1,2]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := mergeConfigJSON(c.existing, c.patch)
			if err != nil {
				t.Fatalf("mergeConfigJSON: %v", err)
			}
			want := strings.ReplaceAll(c.want, " ", "")
			gotNorm := strings.ReplaceAll(got, " ", "")
			if gotNorm != want {
				t.Errorf("merge = %s, want %s", got, c.want)
			}
		})
	}
}
