package adminapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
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
func (mockLighthouseController) CanIssueTrustMarks() bool     { return false }

// setupTrustAnchorApp creates a Fiber app with the trust anchor admin endpoints
// backed by an in-memory SQLite database. The audit capture middleware is
// mounted and the audit store returned so tests can assert audit entries.
func setupTrustAnchorApp(t *testing.T) (*fiber.App, model.TrustAnchorStore, model.AdminEventStore) {
	t.Helper()
	store := newSubordinateTestStorage(t)
	return setupTrustAnchorAppWithStorage(t, store)
}

func setupTrustAnchorAppWithStorage(
	t *testing.T, store *storage.Storage,
) (*fiber.App, model.TrustAnchorStore, model.AdminEventStore) {
	t.Helper()
	app := fiber.New()
	auditLog := store.AuditLogStorage()
	app.Use(auditMiddleware(auditLog))
	taStore := storage.NewTrustAnchorStorage(store.DB())
	registerTrustAnchors(app.Group("/api/v1/admin"), taStore, mockLighthouseController{}, false)
	return app, taStore, auditLog
}

// TestTrustAnchorAuditData verifies the real trust anchor handlers provide
// data_before/data_after for create/update/delete via the request context.
func TestTrustAnchorAuditData(t *testing.T) {
	t.Parallel()
	app, _, auditLog := setupTrustAnchorApp(t)

	created := auditSeedTA(t, app, "https://audit-ta-a.example.org")

	putReq := httptest.NewRequest(
		"PUT", fmt.Sprintf("/api/v1/admin/trust-anchors/%d", created.ID),
		strings.NewReader(`{"entity_id":"https://audit-ta-b.example.org"}`),
	)
	putReq.Header.Set("Content-Type", "application/json")
	if resp, respBody := doRequest(t, app, putReq); resp.StatusCode != http.StatusOK {
		t.Fatalf("put status = %d: %s", resp.StatusCode, respBody)
	}
	if resp, respBody := doRequest(
		t, app,
		httptest.NewRequest("DELETE", fmt.Sprintf("/api/v1/admin/trust-anchors/%d", created.ID), http.NoBody),
	); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d: %s", resp.StatusCode, respBody)
	}

	resType := "trust_anchor"
	events, _, err := auditLog.List(model.AuditLogQueryOpts{ResourceType: &resType})
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	// Newest first: deleted, replaced (the seed create is also present).
	if len(events) < 2 {
		t.Fatalf("audit entries = %d, want >= 2", len(events))
	}
	deleted := events[0]
	if deleted.Type != model.EventTypeDeleted {
		t.Errorf("delete entry type = %q, want deleted", deleted.Type)
	}
	var before map[string]any
	if err := json.Unmarshal(deleted.DataBefore, &before); err != nil {
		t.Fatalf("delete data_before: %v", err)
	}
	if before["entity_id"] != "https://audit-ta-b.example.org" {
		t.Errorf("delete data_before.entity_id = %v", before["entity_id"])
	}
	if len(deleted.DataAfter) != 0 {
		t.Errorf("delete data_after must be empty, got %s", deleted.DataAfter)
	}

	replaced := events[1]
	if replaced.Type != model.EventTypeReplaced {
		t.Errorf("replace entry type = %q, want replaced", replaced.Type)
	}
	var rb, ra map[string]any
	if err := json.Unmarshal(replaced.DataBefore, &rb); err != nil {
		t.Fatalf("replace data_before: %v", err)
	}
	if rb["entity_id"] != "https://audit-ta-a.example.org" {
		t.Errorf("replace data_before.entity_id = %v", rb["entity_id"])
	}
	if err := json.Unmarshal(replaced.DataAfter, &ra); err != nil {
		t.Fatalf("replace data_after: %v", err)
	}
	if ra["entity_id"] != "https://audit-ta-b.example.org" {
		t.Errorf("replace data_after.entity_id = %v", ra["entity_id"])
	}
}

// auditSeedTA creates a trust anchor via the admin API and returns it.
func auditSeedTA(t *testing.T, app *fiber.App, entityID string) *model.TrustAnchor {
	t.Helper()
	body := fmt.Sprintf(`{"entity_id":%q}`, entityID)
	req := httptest.NewRequest("POST", "/api/v1/admin/trust-anchors", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d: %s", resp.StatusCode, respBody)
	}
	var ta model.TrustAnchor
	if err := json.Unmarshal(respBody, &ta); err != nil {
		t.Fatalf("parse: %v", err)
	}
	return &ta
}

func TestTrustAnchorGetUpdateDelete(t *testing.T) {
	t.Parallel()

	app, store, _ := setupTrustAnchorApp(t)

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

// TestTrustAnchorPatch verifies PATCH partially updates a trust anchor
// (merge-patch): only provided fields change, and it resolves by numeric ID.
func TestTrustAnchorPatch(t *testing.T) {
	t.Parallel()
	app, trustAnchors, _ := setupTrustAnchorApp(t)

	// Seed via the API.
	body := `{"entity_id":"https://ta-patch.example.org","enable_jwks_update":true,"key_poll_interval":600}`
	req := httptest.NewRequest("POST", "/api/v1/admin/trust-anchors", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusCreated)
	var seeded model.TrustAnchor
	if err := json.Unmarshal(respBody, &seeded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	id := strconv.FormatUint(uint64(seeded.ID), 10)

	// PATCH only key_poll_interval.
	req = httptest.NewRequest("PATCH", "/api/v1/admin/trust-anchors/"+id, strings.NewReader(`{"key_poll_interval":300}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	var got model.TrustAnchor
	if err := json.Unmarshal(respBody, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.KeyPollInterval != 300 {
		t.Errorf("key_poll_interval = %d, want 300", got.KeyPollInterval)
	}
	if !got.EnableJWKSUpdate {
		t.Error("enable_jwks_update must stay true (untouched by patch)")
	}
	if got.EntityID != "https://ta-patch.example.org" {
		t.Errorf("entity_id must be unchanged, got %q", got.EntityID)
	}

	// PATCH enable_jwks_update=false.
	req = httptest.NewRequest("PATCH", "/api/v1/admin/trust-anchors/"+id, strings.NewReader(`{"enable_jwks_update":false}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	if err := json.Unmarshal(respBody, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.EnableJWKSUpdate {
		t.Error("enable_jwks_update = true, want false")
	}
	if got.KeyPollInterval != 300 {
		t.Errorf("key_poll_interval must stay 300 (untouched), got %d", got.KeyPollInterval)
	}

	// PATCH on a missing TA → 404.
	req = httptest.NewRequest("PATCH", "/api/v1/admin/trust-anchors/999999", strings.NewReader(`{"key_poll_interval":1}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	assertStatus(t, resp, respBody, http.StatusNotFound)

	// jwks merge-patch: set a jwks, then null clears it.
	jwksBody := `{"jwks":{"keys":[{"kty":"RSA","n":"` + testRSAKeyN + `","e":"AQAB","kid":"ta-k"}]}}`
	req = httptest.NewRequest("PATCH", "/api/v1/admin/trust-anchors/"+id, strings.NewReader(jwksBody))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	if err := json.Unmarshal(respBody, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	stored, err := trustAnchors.Get("https://ta-patch.example.org")
	if err != nil {
		t.Fatalf("get TA: %v", err)
	}
	if stored.JWKSID == nil || stored.JWKS.Keys.Set == nil || stored.JWKS.Keys.Len() != 1 {
		t.Error("jwks must be persisted after PATCH with jwks")
	}
	if got.JWKS.Keys.Set == nil || got.JWKS.Keys.Len() != 1 {
		t.Error("response jwks must be present after PATCH with jwks")
	}
	req = httptest.NewRequest("PATCH", "/api/v1/admin/trust-anchors/"+id, strings.NewReader(`{"jwks":null}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	var cleared model.TrustAnchor
	if err := json.Unmarshal(respBody, &cleared); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	clearedStored, err := trustAnchors.Get("https://ta-patch.example.org")
	if err != nil {
		t.Fatalf("get TA: %v", err)
	}
	if clearedStored.JWKSID != nil {
		t.Errorf("jwks must be cleared by null, got jwks_id %v in storage", *clearedStored.JWKSID)
	}
}

// setupTrustAnchorAppV1 is like setupTrustAnchorApp but registers the legacy
// (v1) API, where PATCH must not rename entity_id.
func setupTrustAnchorAppV1(t *testing.T) (*fiber.App, model.TrustAnchorStore) {
	t.Helper()
	store := newSubordinateTestStorage(t)
	app := fiber.New()
	auditLog := store.AuditLogStorage()
	app.Use(auditMiddleware(auditLog))
	taStore := storage.NewTrustAnchorStorage(store.DB())
	registerTrustAnchors(app.Group("/api/v1/admin"), taStore, mockLighthouseController{}, true)
	return app, taStore
}

func seedTrustAnchor(t *testing.T, app *fiber.App, entityID string) uint {
	t.Helper()
	body := `{"entity_id":"` + entityID + `"}`
	req := httptest.NewRequest("POST", "/api/v1/admin/trust-anchors", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusCreated)
	var ta model.TrustAnchor
	if err := json.Unmarshal(respBody, &ta); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return ta.ID
}

// TestTrustAnchorPatchRenameV2 verifies PATCH entity_id renames the trust
// anchor on the v2 API.
func TestTrustAnchorPatchRenameV2(t *testing.T) {
	t.Parallel()
	app, _, _ := setupTrustAnchorApp(t)
	id := seedTrustAnchor(t, app, "https://ta-rename.example.org")

	req := httptest.NewRequest("PATCH", "/api/v1/admin/trust-anchors/"+strconv.FormatUint(uint64(id), 10), strings.NewReader(`{"entity_id":"https://ta-renamed.example.org"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	var got model.TrustAnchor
	if err := json.Unmarshal(respBody, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.EntityID != "https://ta-renamed.example.org" {
		t.Errorf("entity_id = %q, want renamed value", got.EntityID)
	}
}

// TestTrustAnchorPatchRenameConflictV2 verifies that renaming onto an existing
// entity_id yields a 409.
func TestTrustAnchorPatchRenameConflictV2(t *testing.T) {
	t.Parallel()
	app, _, _ := setupTrustAnchorApp(t)
	a := seedTrustAnchor(t, app, "https://ta-a.example.org")
	seedTrustAnchor(t, app, "https://ta-b.example.org")

	req := httptest.NewRequest("PATCH", "/api/v1/admin/trust-anchors/"+strconv.FormatUint(uint64(a), 10), strings.NewReader(`{"entity_id":"https://ta-b.example.org"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	assertStatus(t, resp, respBody, http.StatusConflict)
}

// TestTrustAnchorPatchRenameIgnoredOnV1 verifies the v1 API ignores entity_id
// in a PATCH body (renaming still requires PUT).
func TestTrustAnchorPatchRenameIgnoredOnV1(t *testing.T) {
	t.Parallel()
	app, _ := setupTrustAnchorAppV1(t)
	id := seedTrustAnchor(t, app, "https://ta-v1.example.org")

	req := httptest.NewRequest("PATCH", "/api/v1/admin/trust-anchors/"+strconv.FormatUint(uint64(id), 10), strings.NewReader(`{"entity_id":"https://ta-v1-renamed.example.org"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	var got model.TrustAnchor
	if err := json.Unmarshal(respBody, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.EntityID != "https://ta-v1.example.org" {
		t.Errorf("entity_id changed on v1 PATCH: got %q, want unchanged", got.EntityID)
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
	registerTrustAnchors(failing.Group("/api/v1/admin"), failingDeleteTAStore{taStore}, ctrl, false)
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
	registerTrustAnchors(app.Group("/api/v1/admin"), taStore, ctrl, false)
	resp, body = doRequest(t, app, httptest.NewRequest("DELETE", "/api/v1/admin/trust-anchors/"+id, http.NoBody))
	requireStatus(t, resp, body, http.StatusNoContent)
	if refresherHas(tas, ta.URL) {
		t.Error("deleting by numeric ID left the trust anchor polled")
	}
	if len(removed) != 1 || removed[0] != ta.URL {
		t.Errorf("removed from the repository: %v, want [%s]", removed, ta.URL)
	}
}
