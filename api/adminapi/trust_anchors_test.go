package adminapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"
	"gopkg.in/yaml.v3"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// mockLighthouseController is a minimal LighthouseController stub for tests.
type mockLighthouseController struct{}

func (mockLighthouseController) TAJWKSRefresher() *oidfed.TAJWKSRefresher { return nil }
func (mockLighthouseController) SubordinateJWKSRefresher() *oidfed.SubordinateJWKSRefresher {
	return nil
}
func (mockLighthouseController) SyncTrustAnchor(_ string)     {}
func (mockLighthouseController) RemoveTrustAnchor(_ string)   {}
func (mockLighthouseController) ReloadEndpointsFromDB() error { return nil }

// setupTrustAnchorApp creates a Fiber app with the trust anchor admin endpoints
// backed by an in-memory SQLite database.
func setupTrustAnchorApp(t *testing.T) (*fiber.App, model.TrustAnchorStore) {
	t.Helper()
	store := newSubordinateTestStorage(t)
	return setupTrustAnchorAppWithStorage(t, store)
}

func setupTrustAnchorAppWithStorage(t *testing.T, store *storage.Storage) (*fiber.App, model.TrustAnchorStore) {
	t.Helper()
	app := fiber.New()
	taStore := storage.NewTrustAnchorStorage(store.DB())
	registerTrustAnchors(app.Group("/api/v1/admin"), taStore, mockLighthouseController{})
	return app, taStore
}

func TestTrustAnchorGetUpdateDelete(t *testing.T) {
	t.Parallel()

	app, store := setupTrustAnchorApp(t)

	created, err := store.Create(model.AddTrustAnchor{
		EntityID:         "https://ta.example.org",
		EnableJWKSUpdate: true,
		KeyPollInterval:  300,
	})
	if err != nil {
		t.Fatalf("failed to seed trust anchor: %v", err)
	}

	t.Run(
		"GetByNumericID", func(t *testing.T) {
			req := httptest.NewRequest("GET", fmt.Sprintf("/api/v1/admin/trust-anchors/%d", created.ID), http.NoBody)
			resp, body := doRequest(t, app, req)
			requireStatus(t, resp, body, http.StatusOK)

			var ta model.TrustAnchor
			if err := json.Unmarshal(body, &ta); err != nil {
				t.Fatalf("failed to parse response: %v", err)
			}
			if ta.ID != created.ID {
				t.Errorf("expected id %d, got %d", created.ID, ta.ID)
			}
			if ta.EntityID != created.EntityID {
				t.Errorf("expected entity_id %q, got %q", created.EntityID, ta.EntityID)
			}
		},
	)

	t.Run(
		"GetNotFound", func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/v1/admin/trust-anchors/99999", http.NoBody)
			resp, body := doRequest(t, app, req)
			assertStatus(t, resp, body, http.StatusNotFound)
		},
	)

	t.Run(
		"UpdateByNumericID", func(t *testing.T) {
			body := `{"entity_id": "https://updated-ta.example.org", "enable_jwks_update": false, "key_poll_interval": 600}`
			req := httptest.NewRequest("PUT", fmt.Sprintf("/api/v1/admin/trust-anchors/%d", created.ID), strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, respBody := doRequest(t, app, req)
			requireStatus(t, resp, respBody, http.StatusOK)

			updated, err := store.Get(fmt.Sprintf("%d", created.ID))
			if err != nil {
				t.Fatalf("failed to reload trust anchor: %v", err)
			}
			if updated.EntityID != "https://updated-ta.example.org" {
				t.Errorf("expected entity_id renamed, got %q", updated.EntityID)
			}
			if updated.EnableJWKSUpdate {
				t.Errorf("expected EnableJWKSUpdate=false, got true")
			}
			if updated.KeyPollInterval != 600 {
				t.Errorf("expected KeyPollInterval=600, got %d", updated.KeyPollInterval)
			}
		},
	)

	t.Run(
		"UpdateRequiresEntityID", func(t *testing.T) {
			// entity_id is a required identity field on PUT; it is never
			// derived from the path or DB id.
			body := `{"enable_jwks_update": false, "key_poll_interval": 600}`
			req := httptest.NewRequest("PUT", fmt.Sprintf("/api/v1/admin/trust-anchors/%d", created.ID), strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, respBody := doRequest(t, app, req)
			requireStatus(t, resp, respBody, http.StatusBadRequest)
		},
	)

	t.Run(
		"DeleteByNumericID", func(t *testing.T) {
			req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/v1/admin/trust-anchors/%d", created.ID), http.NoBody)
			resp, body := doRequest(t, app, req)
			assertStatus(t, resp, body, http.StatusNoContent)

			if _, err := store.Get(fmt.Sprintf("%d", created.ID)); err == nil {
				t.Errorf("expected trust anchor to be deleted, but Get succeeded")
			}
		},
	)
}

// TestOpenAPIAuthTrustAnchors verifies the OpenAPI document describes endpoint
// auth trust anchors as entity IDs (strings), not integers.
func TestOpenAPIAuthTrustAnchors(t *testing.T) {
	t.Parallel()

	raw, err := assets.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi.yaml: %v", err)
	}

	paths, _ := doc["paths"].(map[string]any)

	// /federation-endpoints/{type}/auth-trust-anchors request body must be string array.
	setPath, _ := paths["/api/v1/admin/federation-endpoints/{type}/auth-trust-anchors"].(map[string]any)
	put, _ := setPath["put"].(map[string]any)
	reqBody, _ := put["requestBody"].(map[string]any)
	content, _ := reqBody["content"].(map[string]any)
	jsonCfg, _ := content["application/json"].(map[string]any)
	schema, _ := jsonCfg["schema"].(map[string]any)
	if schema["type"] != "array" {
		t.Errorf("expected auth-trust-anchors request body type 'array', got %v", schema["type"])
	}
	items, _ := schema["items"].(map[string]any)
	if items["type"] != "string" {
		t.Errorf("expected auth-trust-anchors items type 'string', got %v", items["type"])
	}

	// AddFederationEndpoint must declare auth_trust_anchors as string array.
	schemas, _ := doc["components"].(map[string]any)
	schemas2, _ := schemas["schemas"].(map[string]any)
	afe, _ := schemas2["AddFederationEndpoint"].(map[string]any)
	props, _ := afe["properties"].(map[string]any)
	authTAs, ok := props["auth_trust_anchors"].(map[string]any)
	if !ok {
		t.Fatalf("expected AddFederationEndpoint property 'auth_trust_anchors', got %v", props)
	}
	if authTAs["type"] != "array" {
		t.Errorf("expected AddFederationEndpoint.auth_trust_anchors type 'array', got %v", authTAs["type"])
	}
	afeItems, _ := authTAs["items"].(map[string]any)
	if afeItems["type"] != "string" {
		t.Errorf("expected AddFederationEndpoint.auth_trust_anchors items type 'string', got %v", afeItems["type"])
	}

	// Trust-anchor paths must use {id}, not {entityID}.
	if _, ok := paths["/api/v1/admin/trust-anchors/{id}"]; !ok {
		t.Errorf("expected trust-anchors path with {id}, got none")
	}
	if _, ok := paths["/api/v1/admin/trust-anchors/{entityID}"]; ok {
		t.Errorf("trust-anchors path should not use {entityID}")
	}
}

// taRefresherController is a LighthouseController with a running TA JWKS
// refresher that records the entity IDs removed from the trust anchor
// repository.
type taRefresherController struct {
	mockLighthouseController
	refresher *oidfed.TAJWKSRefresher
	removed   *[]string
}

func (c taRefresherController) TAJWKSRefresher() *oidfed.TAJWKSRefresher { return c.refresher }
func (c taRefresherController) RemoveTrustAnchor(entityID string) {
	*c.removed = append(*c.removed, entityID)
}

// failingDeleteTAStore is a trust anchor store whose Delete fails.
type failingDeleteTAStore struct {
	model.TrustAnchorStore
}

func (failingDeleteTAStore) Delete(string) error { return errors.New("database unavailable") }

func refresherHas(tas oidfed.TrustAnchors, entityID string) bool {
	for _, ta := range tas {
		if ta.EntityID == entityID {
			return true
		}
	}
	return false
}

// TestTrustAnchorDeleteStopsPollingByEntityID deletes a polled trust anchor
// by its numeric ID through the admin API: the refresher and the in-memory
// repository must drop it by its entity ID, and only once the delete
// succeeded.
func TestTrustAnchorDeleteStopsPollingByEntityID(t *testing.T) {
	ta := httptest.NewServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "not serving", http.StatusServiceUnavailable)
			},
		),
	)
	t.Cleanup(ta.Close)

	store := newSubordinateTestStorage(t)
	taStore := storage.NewTrustAnchorStorage(store.DB())
	tas := oidfed.TrustAnchors{}
	refresher, err := oidfed.NewTAJWKSRefresher(&tas, storage.NewDBJWKStorage(taStore))
	if err != nil {
		t.Fatal(err)
	}
	if err = refresher.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(refresher.Stop)
	var removed []string
	ctrl := taRefresherController{refresher: refresher, removed: &removed}

	created, err := taStore.Create(model.AddTrustAnchor{EntityID: ta.URL, EnableJWKSUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	// The initial poll fails (the server answers 503); the trust anchor is
	// registered anyway.
	_ = refresher.Add(&oidfed.TrustAnchor{EntityID: ta.URL, EnableJWKSUpdate: true})
	if !refresherHas(tas, ta.URL) {
		t.Fatal("trust anchor not registered in the refresher")
	}

	id := fmt.Sprint(created.ID)

	// A failed delete keeps the trust anchor polled and in the repository.
	failing := fiber.New()
	registerTrustAnchors(failing.Group("/api/v1/admin"), failingDeleteTAStore{taStore}, ctrl)
	resp, body := doRequest(t, failing, httptest.NewRequest("DELETE", "/api/v1/admin/trust-anchors/"+id, http.NoBody))
	requireStatus(t, resp, body, http.StatusInternalServerError)
	if !refresherHas(tas, ta.URL) {
		t.Error("a failed delete stopped polling the trust anchor")
	}
	if len(removed) != 0 {
		t.Errorf("a failed delete removed %v from the repository", removed)
	}

	// Deleting by numeric ID drops it by its entity ID.
	app := fiber.New()
	registerTrustAnchors(app.Group("/api/v1/admin"), taStore, ctrl)
	resp, body = doRequest(t, app, httptest.NewRequest("DELETE", "/api/v1/admin/trust-anchors/"+id, http.NoBody))
	requireStatus(t, resp, body, http.StatusNoContent)
	if refresherHas(tas, ta.URL) {
		t.Error("deleting by numeric ID left the trust anchor polled")
	}
	if len(removed) != 1 || removed[0] != ta.URL {
		t.Errorf("removed from the repository: %v, want [%s]", removed, ta.URL)
	}
}
