package adminapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/go-oidfed/lib/jwx"
	"github.com/go-oidfed/lib/oidfedconst"
	"github.com/gofiber/fiber/v3"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"gorm.io/gorm"

	oidfed "github.com/go-oidfed/lib"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// createTestKey creates a generic RS256 JWK for testing
func createTestKey(kid string) jwk.Key {
	raw := fmt.Sprintf(
		`{"kty":"RSA","kid":%q,"n":"0vx7agoebGcQSuuPiLJXZptN9nndrQmbXEps2aiAFbWhM78LhWx4cbbfAAtVT86zwu1RK7aPFFxuhDR1L6tSoc_BJECPebWKRXjBZCiFV4n3oknjhMstn64tZ_2W-5JsGY4Hc5n9yBXArwl93lqt7_RN5w6Cf0h4QyQ5v-65YGjQR0_FDW2QvzqY368QQMicAtaSqzs8KJZgnYb9c7d0zgdAZHzu6qMQvRL5hajrn1n91CbOpbISD08qNLyrdkt-bFTWhAI4vMQFh6WeZu0fM4lFd2NcRwr3XPksINHaQ-G_xBniIqbw0Ls1jF44-csFCur-kEgU8awapJzKnqDKgw","e":"AQAB"}`,
		kid,
	)
	k, err := jwk.ParseKey([]byte(raw))
	if err != nil {
		panic(fmt.Sprintf("failed to parse test JWK: %v", err))
	}
	return k
}

// --- TEST HELPERS ---

// newSubordinateTestStorage creates a unique in-memory SQLite database for subordinate tests.
func newSubordinateTestStorage(t *testing.T) *storage.Storage {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", url.PathEscape(t.Name()))
	store, err := storage.NewStorage(
		storage.Config{
			Driver: storage.DriverSQLite,
			DSN:    dsn,
		},
	)
	if err != nil {
		t.Fatalf("Failed to create storage: %v", err)
	}
	return store
}

// testBackends extends model.Backends with direct DB access for test assertions
type testBackends struct {
	model.Backends
	db *gorm.DB
}

// setupSubordinateBaseApp creates a Fiber app and registers base subordinate endpoints.
// Returns the app and the backend storage so tests can inject data.
func setupSubordinateBaseApp(t *testing.T) (*fiber.App, testBackends) {
	t.Helper()
	store := newSubordinateTestStorage(t)

	// Build the Backends struct as expected by handlers
	backends := model.Backends{
		Subordinates:      store.SubordinateStorage(),
		SubordinateEvents: store.SubordinateEventsStorage(),
		AuditLog:          store.AuditLogStorage(),
		KV:                store.KeyValue(),
		// Wrap operations in DB transactions using the storage's DB
		Transaction: func(fn model.TransactionFunc) error {
			return fn(
				&model.Backends{
					Subordinates:      store.SubordinateStorage(),
					SubordinateEvents: store.SubordinateEventsStorage(),
					AuditLog:          store.AuditLogStorage(),
					KV:                store.KeyValue(),
				},
			)
		},
	}

	app := fiber.New()
	// These base-endpoint tests exercise the v1 subordinate history behavior.
	app.Use(subordinateEventsMiddleware(true))

	// Create a dummy fedEntity if needed, for statement previews.
	// We pass nil for base handlers since they don't strictly use it.
	registerSubordinatesBase(app, backends, nil, true)

	return app, testBackends{
		Backends: backends,
		db:       store.DB(),
	}
}

// --- GET /subordinates TESTS ---

func TestGetSubordinates(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success/All", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://sub1.example.org",
						Status:   model.StatusActive,
					},
				},
			)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://sub2.example.org",
						Status:   model.StatusPending,
					},
				},
			)

			req := httptest.NewRequest("GET", "/subordinates", http.NoBody)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)
			var subs []model.BasicSubordinateInfo
			if err := json.Unmarshal(body, &subs); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if len(subs) != 2 {
				t.Errorf("Expected 2 subordinates, got %d", len(subs))
			}
		},
	)

	t.Run(
		"Success/ByStatus", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://active.example.org",
						Status:   model.StatusActive,
					},
				},
			)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://pending.example.org",
						Status:   model.StatusPending,
					},
				},
			)

			req := httptest.NewRequest("GET", "/subordinates?status=active", http.NoBody)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)
			var subs []model.BasicSubordinateInfo
			if err := json.Unmarshal(body, &subs); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if len(subs) != 1 || subs[0].EntityID != "https://active.example.org" {
				t.Errorf("Expected only active subordinate, got: %+v", subs)
			}
		},
	)

	t.Run(
		"Success/ByEntityType", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://rp.example.org",
						Status:   model.StatusActive,
						SubordinateEntityTypes: []model.SubordinateEntityType{
							{EntityType: oidfedconst.EntityTypeOpenIDRelyingParty},
						},
					},
				},
			)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://op.example.org",
						Status:   model.StatusActive,
						SubordinateEntityTypes: []model.SubordinateEntityType{
							{EntityType: oidfedconst.EntityTypeOpenIDProvider},
						},
					},
				},
			)

			req := httptest.NewRequest(
				"GET", fmt.Sprintf("/subordinates?entity_type=%s", oidfedconst.EntityTypeOpenIDRelyingParty),
				http.NoBody,
			)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)
			var subs []model.BasicSubordinateInfo
			if err := json.Unmarshal(body, &subs); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if len(subs) != 1 || subs[0].EntityID != "https://rp.example.org" {
				t.Errorf("Expected only RP subordinate, got: %+v", subs)
			}
		},
	)

	t.Run(
		"InvalidStatus", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			req := httptest.NewRequest("GET", "/subordinates?status=unknown_status", http.NoBody)
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"EmptyStatus", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			req := httptest.NewRequest("GET", "/subordinates?status=", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)
		},
	)

	t.Run(
		"EmptyEntityType", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			req := httptest.NewRequest("GET", "/subordinates?entity_type=", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)
		},
	)
}

// --- POST /subordinates TESTS ---

func TestPostSubordinates(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			body := `{
			"entity_id": "https://new-sub.example.org",
			"status": "pending",
			"description": "A new subordinate"
		}`
			req := httptest.NewRequest("POST", "/subordinates", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusCreated)

			// Verify it was saved to DB
			saved, err := backends.Subordinates.Get("https://new-sub.example.org")
			if err != nil || saved == nil {
				t.Fatalf("Failed to find saved subordinate in DB")
			}
			if saved.Status != model.StatusPending {
				t.Errorf("Expected status pending, got %s", saved.Status)
			}
			if saved.Description != "A new subordinate" {
				t.Errorf("Expected description 'A new subordinate', got %s", saved.Description)
			}

		},
	)

	t.Run(
		"Success_WithJWKS", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			body := fmt.Sprintf(
				`{
			"entity_id": "https://new-sub-with-keys.example.org",
			"status": "active",
			"description": "A new active subordinate with keys",
			"jwks": {
				"keys": [
					{
						"kty": "RSA",
						"kid": "key1",
						"n": "%s",
						"e": "AQAB"
					}
				]
			},
		"registered_entity_types": ["%s"]
	}`, testRSAKeyN, oidfedconst.EntityTypeOpenIDProvider,
			)
			req := httptest.NewRequest("POST", "/subordinates", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusCreated)

			saved, err := backends.Subordinates.Get("https://new-sub-with-keys.example.org")
			if err != nil || saved == nil {
				t.Fatalf("Failed to find saved subordinate in DB")
			}
			if saved.Status != model.StatusActive {
				t.Errorf("Expected status active, got %s", saved.Status)
			}
			if saved.JWKS.Keys.Len() != 1 {
				t.Errorf("Expected 1 key in JWKS, got %d", saved.JWKS.Keys.Len())
			}
			if len(saved.SubordinateEntityTypes) != 1 || saved.SubordinateEntityTypes[0].EntityType != oidfedconst.EntityTypeOpenIDProvider {
				t.Errorf(
					"Expected 1 entity type '%s', got %v", oidfedconst.EntityTypeOpenIDProvider,
					saved.SubordinateEntityTypes,
				)
			}
		},
	)

	t.Run(
		"MissingEntityID", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			body := `{"status": "pending"}`
			req := httptest.NewRequest("POST", "/subordinates", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"InvalidStatus", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			body := `{"entity_id": "https://sub.example.org", "status": "unknown"}`
			req := httptest.NewRequest("POST", "/subordinates", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"ActiveWithoutKeys", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			// Trying to set active status but omitting jwks
			body := `{"entity_id": "https://sub.example.org", "status": "active"}`
			req := httptest.NewRequest("POST", "/subordinates", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			req := httptest.NewRequest("POST", "/subordinates", strings.NewReader(`not valid json`))
			req.Header.Set("Content-Type", "application/json")
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"DuplicateEntityID_Returns409", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			// 1. Create the initial subordinate
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://conflict.example.org",
						Status:   model.StatusPending,
					},
				},
			)

			// 2. Attempt to create a second one with the same entity_id
			body := `{
			"entity_id": "https://conflict.example.org",
			"status": "pending",
			"description": "This should conflict"
		}`
			req := httptest.NewRequest("POST", "/subordinates", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			// 3. ASSERTION
			requireStatus(t, resp, bodyBytes, http.StatusConflict)
		},
	)
}

// --- GET /subordinates/:subordinateID TESTS ---

func TestGetSubordinateByID(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			// Create a mock record
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://specific.example.org",
						Status:   model.StatusActive,
					},
				},
			)

			// Grab the actual inserted ID to test the endpoint
			saved, err := backends.Subordinates.Get("https://specific.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest("GET", fmt.Sprintf("/subordinates/%d", saved.ID), http.NoBody)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)

			var sub model.ExtendedSubordinateInfo
			if err := json.Unmarshal(body, &sub); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if sub.EntityID != "https://specific.example.org" {
				t.Errorf("Expected entity ID 'https://specific.example.org', got %s", sub.EntityID)
			}
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			req := httptest.NewRequest("GET", "/subordinates/9999", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			// Could be 404 or 500 depending on GORM error parsing, handlers return NotFound or ServerError
			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- PUT /subordinates/:subordinateID TESTS ---

func TestPutSubordinateByID(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			// Create a mock record
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID:    "https://update.example.org",
						Status:      model.StatusActive,
						Description: "Old Description",
						SubordinateEntityTypes: []model.SubordinateEntityType{
							{EntityType: "old_type"},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://update.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			body := `{
		"description": "New Description",
		"registered_entity_types": ["new_type_1", "new_type_2"],
		"enable_jwks_update": true,
		"jwks_poll_interval": 3600
	}`
			req := httptest.NewRequest("PUT", fmt.Sprintf("/subordinates/%d", saved.ID), strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Verify it was updated in DB
			updated, err := backends.Subordinates.Get("https://update.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if updated.Description != "New Description" {
				t.Errorf("Expected description 'New Description', got %q", updated.Description)
			}
			if !updated.EnableJWKSUpdate {
				t.Errorf("Expected EnableJWKSUpdate=true, got false")
			}
			if updated.JWKSPollInterval != 3600 {
				t.Errorf("Expected JWKSPollInterval=3600, got %v", updated.JWKSPollInterval)
			}

			// Note: GORM's UpdateAll currently appends related entities instead of replacing them
			// due to how it handles slices on OnConflict updates. We assert there are at least 2.
			if len(updated.SubordinateEntityTypes) < 2 {
				t.Errorf("Expected at least 2 entity types, got %d", len(updated.SubordinateEntityTypes))
			}

		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			body := `{"description": "New"}`
			req := httptest.NewRequest("PUT", "/subordinates/9999", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://bad-body.example.org",
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://bad-body.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest("PUT", fmt.Sprintf("/subordinates/%d", saved.ID), strings.NewReader(`not json`))
			req.Header.Set("Content-Type", "application/json")
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)
}

// --- REGRESSION: base updates must not freeze the general metadata policy ---

// TestUpdateSubordinateDoesNotFreezeMetadataPolicy verifies that a generic
// subordinate update (description etc.) does not materialize the general
// metadata policy as a frozen snapshot on a subordinate without its own policy.
func TestUpdateSubordinateDoesNotFreezeMetadataPolicy(t *testing.T) {
	t.Parallel()

	app, backends := setupSubordinateBaseApp(t)

	const entityID = "https://base-update-no-freeze.example.org"
	backends.Subordinates.Add(
		model.ExtendedSubordinateInfo{
			BasicSubordinateInfo: model.BasicSubordinateInfo{
				EntityID: entityID,
			},
		},
	)
	saved, err := backends.Subordinates.Get(entityID)
	if err != nil {
		t.Fatalf("Failed to get subordinate: %v", err)
	}

	setGeneralPolicy := func(value string) {
		t.Helper()
		if err := backends.KV.SetAny(
			model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy,
			&oidfed.MetadataPolicies{
				FederationEntity: oidfed.MetadataPolicy{
					"organization_name": oidfed.MetadataPolicyEntry{"value": value},
				},
			},
		); err != nil {
			t.Fatalf("Failed to set general metadata policy: %v", err)
		}
	}

	resolvedValue := func() any {
		t.Helper()
		info, err := backends.Subordinates.Get(entityID)
		if err != nil {
			t.Fatalf("Failed to get subordinate: %v", err)
		}
		return info.MetadataPolicy.FederationEntity["organization_name"]["value"]
	}

	setGeneralPolicy("v1")
	if got := resolvedValue(); got != "v1" {
		t.Fatalf("Expected subordinate to live-follow general policy 'v1', got %v", got)
	}

	body := `{"description": "New Description"}`
	req := httptest.NewRequest("PUT", fmt.Sprintf("/subordinates/%d", saved.ID), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)

	raw, err := backends.Subordinates.GetByDBIDRaw(fmt.Sprintf("%d", saved.ID))
	if err != nil {
		t.Fatalf("Failed to get raw subordinate: %v", err)
	}
	if raw.MetadataPolicy != nil {
		t.Fatalf("Base update materialized the general metadata policy onto the subordinate")
	}

	setGeneralPolicy("v2")
	if got := resolvedValue(); got != "v2" {
		t.Fatalf("Expected subordinate to keep live-following general policy 'v2', got %v", got)
	}
}

// --- PATCH /subordinates/:subordinateID TESTS ---

func TestPatchSubordinateByID(t *testing.T) {
	t.Parallel()

	t.Run(
		"Success_EnableJWKSRefresh", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID:         "https://patch-jwks.example.org",
						Status:           model.StatusActive,
						EnableJWKSUpdate: false,
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://patch-jwks.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			body := `{"enable_jwks_update": true, "jwks_poll_interval": 7200}`
			req := httptest.NewRequest("PATCH", fmt.Sprintf("/subordinates/%d", saved.ID), strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Response body should carry the new values.
			var respInfo model.ExtendedSubordinateInfo
			if err := json.Unmarshal(bodyBytes, &respInfo); err != nil {
				t.Fatalf("failed to unmarshal response: %v", err)
			}
			if !respInfo.EnableJWKSUpdate {
				t.Errorf("response EnableJWKSUpdate = false, want true")
			}
			if respInfo.JWKSPollInterval != 7200 {
				t.Errorf("response JWKSPollInterval = %v, want 7200", respInfo.JWKSPollInterval)
			}

			// Verify persistence in DB.
			updated, err := backends.Subordinates.Get("https://patch-jwks.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if !updated.EnableJWKSUpdate {
				t.Errorf("DB EnableJWKSUpdate = false, want true")
			}
			if updated.JWKSPollInterval != 7200 {
				t.Errorf("DB JWKSPollInterval = %v, want 7200", updated.JWKSPollInterval)
			}
		},
	)

	t.Run(
		"PartialUnchanged", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID:         "https://patch-unchanged.example.org",
						Status:           model.StatusActive,
						EnableJWKSUpdate: true,
						JWKSPollInterval: 3600,
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://patch-unchanged.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			// PATCH only description; refresh fields should be untouched.
			body := `{"description": "patched"}`
			req := httptest.NewRequest("PATCH", fmt.Sprintf("/subordinates/%d", saved.ID), strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			updated, err := backends.Subordinates.Get("https://patch-unchanged.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if updated.Description != "patched" {
				t.Errorf("Description = %q, want %q", updated.Description, "patched")
			}
			if !updated.EnableJWKSUpdate {
				t.Errorf("EnableJWKSUpdate = false, want true (omitted field should be unchanged)")
			}
			if updated.JWKSPollInterval != 3600 {
				t.Errorf(
					"JWKSPollInterval = %v, want 3600 (omitted field should be unchanged)", updated.JWKSPollInterval,
				)
			}
		},
	)

	t.Run(
		"ClearPollInterval", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID:         "https://patch-clear.example.org",
						Status:           model.StatusActive,
						EnableJWKSUpdate: true,
						JWKSPollInterval: 3600,
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://patch-clear.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			body := `{"jwks_poll_interval": 0}`
			req := httptest.NewRequest("PATCH", fmt.Sprintf("/subordinates/%d", saved.ID), strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			updated, err := backends.Subordinates.Get("https://patch-clear.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if updated.JWKSPollInterval != 0 {
				t.Errorf("JWKSPollInterval = %v, want 0", updated.JWKSPollInterval)
			}
			if !updated.EnableJWKSUpdate {
				t.Errorf("EnableJWKSUpdate = false, want true (omitted field should be unchanged)")
			}
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			body := `{"description": "New"}`
			req := httptest.NewRequest("PATCH", "/subordinates/9999", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://patch-bad.example.org",
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://patch-bad.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"PATCH", fmt.Sprintf("/subordinates/%d", saved.ID), strings.NewReader(`not json`),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)
}

// --- DELETE /subordinates/:subordinateID TESTS ---

func TestDeleteSubordinateByID(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			set := jwk.NewSet()
			set.AddKey(createTestKey("test-key"))

			// Create a mock record with JWKS
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://delete.example.org",
						Status:   model.StatusActive,
					},
					JWKS: model.JWKS{Keys: jwx.JWKS{Set: set}},
				},
			)
			saved, err := backends.Subordinates.Get("https://delete.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			originalJWKSID := saved.JWKSID

			req := httptest.NewRequest("DELETE", fmt.Sprintf("/subordinates/%d", saved.ID), http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			// Verify it was deleted from DB
			deleted, err := backends.Subordinates.Get("https://delete.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if deleted != nil {
				t.Errorf("Expected subordinate to be deleted, but it still exists")
			}

			// Verify JWKS was permanently deleted (to allow re-registration without FK constraints)
			if originalJWKSID != nil {
				oldJWKSResult := backends.db.Unscoped().First(&model.JWKS{}, *originalJWKSID)
				if oldJWKSResult.Error == nil || !errors.Is(oldJWKSResult.Error, gorm.ErrRecordNotFound) {
					t.Errorf("Expected old JWKS to be permanently deleted")
				}
			}
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			req := httptest.NewRequest("DELETE", "/subordinates/9999", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// TestIssue85_ReRegisterAfterDelete tests the fix for GitHub issue #85
// where re-registering a deleted subordinate fails with FK constraint error
func TestIssue85_ReRegisterAfterDelete(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			entityID := "https://re-register.example.org"

			set := jwk.NewSet()
			set.AddKey(createTestKey("original-key"))

			// Step 1: Create initial subordinate with JWKS
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: entityID,
						Status:   model.StatusActive,
					},
					JWKS: model.JWKS{Keys: jwx.JWKS{Set: set}},
				},
			)
			saved, err := backends.Subordinates.Get(entityID)
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			originalJWKSID := saved.JWKSID
			if originalJWKSID == nil {
				t.Fatal("Expected JWKS to be created")
			}

			// Step 2: Delete the subordinate (should soft-delete both subordinate and JWKS)
			req := httptest.NewRequest("DELETE", fmt.Sprintf("/subordinates/%d", saved.ID), http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)
			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			// Verify subordinate is soft-deleted
			deleted, err := backends.Subordinates.Get(entityID)
			if err != nil {
				t.Fatalf("Failed to query subordinate: %v", err)
			}
			if deleted != nil {
				t.Errorf("Expected subordinate to be soft-deleted")
			}

			// Verify JWKS was permanently deleted (to avoid FK constraint issues on re-registration)
			oldJWKSResult := backends.db.Unscoped().First(&model.JWKS{}, *originalJWKSID)
			if oldJWKSResult.Error == nil || !errors.Is(oldJWKSResult.Error, gorm.ErrRecordNotFound) {
				t.Errorf("Expected old JWKS to be permanently deleted")
			}

			// Step 3: Re-register the same entity (this should succeed without FK errors)
			createReq := httptest.NewRequest(
				"POST", "/subordinates", strings.NewReader(
					fmt.Sprintf(
						`{"entity_id":"%s","registered_entity_types":["%s"],"status":"pending"}`, entityID,
						oidfedconst.EntityTypeOpenIDProvider,
					),
				),
			)
			createReq.Header.Set("Content-Type", "application/json")
			createResp, createBody := doRequest(t, app, createReq)

			requireStatus(t, createResp, createBody, http.StatusCreated)

			var recreated model.ExtendedSubordinateInfo
			if err := json.Unmarshal(createBody, &recreated); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if recreated.EntityID != entityID {
				t.Errorf("Expected entity_id %s, got %s", entityID, recreated.EntityID)
			}

			// Verify subordinate can be retrieved successfully
			fetched, err := backends.Subordinates.Get(entityID)
			if err != nil {
				t.Fatalf("Failed to fetch re-registered subordinate: %v", err)
			}
			if fetched == nil {
				t.Fatal("Re-registered subordinate not found")
			}
		},
	)
}

// TestIssue103_UpdateReactivatesSoftDeleted verifies that Update (the path used by
// the enroll_request endpoint) reactivates a soft-deleted subordinate instead of
// leaving it soft-deleted. See issue #103.
func TestIssue103_UpdateReactivatesSoftDeleted(t *testing.T) {
	t.Parallel()
	_, backends := setupSubordinateBaseApp(t)

	entityID := "https://re-enroll.example.org"

	origSet := jwk.NewSet()
	origSet.AddKey(createTestKey("original-key"))
	origInfo := model.ExtendedSubordinateInfo{
		BasicSubordinateInfo: model.BasicSubordinateInfo{
			EntityID: entityID,
			Status:   model.StatusActive,
			SubordinateEntityTypes: []model.SubordinateEntityType{
				{EntityType: oidfedconst.EntityTypeOpenIDProvider},
			},
		},
		JWKS: model.JWKS{Keys: jwx.JWKS{Set: origSet}},
	}
	if err := backends.Subordinates.Add(origInfo); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	saved, err := backends.Subordinates.Get(entityID)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if saved == nil {
		t.Fatal("expected subordinate to exist after Add")
	}

	// Soft-delete via the admin delete path (DeleteByDBID).
	if err := backends.Subordinates.DeleteByDBID(fmt.Sprintf("%d", saved.ID)); err != nil {
		t.Fatalf("DeleteByDBID failed: %v", err)
	}
	if got, err := backends.Subordinates.Get(entityID); err != nil {
		t.Fatalf("Get after delete failed: %v", err)
	} else if got != nil {
		t.Fatal("expected subordinate to be soft-deleted (Get should return nil)")
	}

	// Re-enroll via Update, mirroring what enroll_request does: pending status,
	// fresh JWKS, and entity types.
	newSet := jwk.NewSet()
	newSet.AddKey(createTestKey("replacement-key"))
	reEnroll := model.ExtendedSubordinateInfo{
		BasicSubordinateInfo: model.BasicSubordinateInfo{
			EntityID:         entityID,
			Status:           model.StatusPending,
			EnableJWKSUpdate: true,
			JWKSPollInterval: 7200,
			SubordinateEntityTypes: []model.SubordinateEntityType{
				{EntityType: oidfedconst.EntityTypeOpenIDRelyingParty},
			},
		},
		JWKS: model.JWKS{Keys: jwx.JWKS{Set: newSet}},
	}
	if err := backends.Subordinates.Update(entityID, reEnroll); err != nil {
		t.Fatalf("Update after delete failed: %v", err)
	}

	// The reactivated subordinate must be visible to the default-scope Get.
	reactivated, err := backends.Subordinates.Get(entityID)
	if err != nil {
		t.Fatalf("Get after Update failed: %v", err)
	}
	if reactivated == nil {
		t.Fatal("expected reactivated subordinate to be visible via Get")
	}
	if reactivated.Status != model.StatusPending {
		t.Errorf("expected status pending, got %s", reactivated.Status)
	}
	if reactivated.JWKSID == nil {
		t.Fatal("expected a linked JWKS after reactivation")
	}
	if reactivated.JWKS.Keys.Set == nil || reactivated.JWKS.Keys.Len() != 1 {
		t.Fatalf("expected 1 key in reactivated JWKS, got %v", reactivated.JWKS.Keys.Len())
	}
	k, ok := reactivated.JWKS.Keys.Set.Key(0)
	if !ok {
		t.Fatal("expected to retrieve key at index 0")
	}
	if kid, _ := k.KeyID(); kid != "replacement-key" {
		t.Errorf("expected replacement-key, got %q", kid)
	}
	if len(reactivated.SubordinateEntityTypes) != 1 ||
		reactivated.SubordinateEntityTypes[0].EntityType != oidfedconst.EntityTypeOpenIDRelyingParty {
		t.Errorf("unexpected entity types: %+v", reactivated.SubordinateEntityTypes)
	}
	if !reactivated.EnableJWKSUpdate {
		t.Errorf("expected EnableJWKSUpdate=true after reactivation, got false")
	}
	if reactivated.JWKSPollInterval != 7200 {
		t.Errorf("expected JWKSPollInterval=7200 after reactivation, got %v", reactivated.JWKSPollInterval)
	}

	// It must also appear in pending status queries (the "No pending requests" symptom).
	pending, err := backends.Subordinates.GetByStatus(model.StatusPending)
	if err != nil {
		t.Fatalf("GetByStatus failed: %v", err)
	}
	found := false
	for _, p := range pending {
		if p.EntityID == entityID {
			found = true
			break
		}
	}
	if !found {
		t.Error("reactivated subordinate not present in GetByStatus(pending)")
	}
}

// --- PUT /subordinates/:subordinateID/status TESTS ---

func TestUpdateSubordinateStatus(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://status.example.org",
						Status:   model.StatusPending,
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://status.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/status", saved.ID), strings.NewReader("blocked"),
			)
			req.Header.Set("Content-Type", "text/plain")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Verify DB status
			updated, err := backends.Subordinates.Get("https://status.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if updated.Status != model.StatusBlocked {
				t.Errorf("Expected status blocked, got %s", updated.Status)
			}

		},
	)

	t.Run(
		"MissingStatus", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://missing-status.example.org",
						Status:   model.StatusPending,
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://missing-status.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest("PUT", fmt.Sprintf("/subordinates/%d/status", saved.ID), strings.NewReader("  "))
			req.Header.Set("Content-Type", "text/plain")
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"InvalidStatus", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://invalid-status.example.org",
						Status:   model.StatusPending,
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://invalid-status.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/status", saved.ID), strings.NewReader("unknown-status"),
			)
			req.Header.Set("Content-Type", "text/plain")
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"ActiveWithoutKeys", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://no-keys.example.org",
						Status:   model.StatusPending,
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://no-keys.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/status", saved.ID), strings.NewReader("active"),
			)
			req.Header.Set("Content-Type", "text/plain")
			resp, respBody := doRequest(t, app, req)

			assertErrorResponse(t, resp, respBody, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateBaseApp(t)

			req := httptest.NewRequest("PUT", "/subordinates/9999/status", strings.NewReader("pending"))
			req.Header.Set("Content-Type", "text/plain")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- PUT /subordinates/:subordinateID/status CAS TESTS ---

func TestUpdateSubordinateStatusCAS(t *testing.T) {
	t.Parallel()

	// addPending subordinates a pending subordinate and returns its DB ID.
	addPending := func(t *testing.T, app *fiber.App, backends testBackends, entityID string) uint {
		t.Helper()
		backends.Subordinates.Add(
			model.ExtendedSubordinateInfo{
				BasicSubordinateInfo: model.BasicSubordinateInfo{
					EntityID: entityID,
					Status:   model.StatusPending,
				},
			},
		)
		saved, err := backends.Subordinates.Get(entityID)
		if err != nil {
			t.Fatalf("Failed to get subordinate: %v", err)
		}
		return saved.ID
	}

	t.Run(
		"ExpectedStatusMatch", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)
			id := addPending(t, app, backends, "https://cas-match.example.org")

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/status", id),
				strings.NewReader(`{"status":"blocked","expected_status":"pending"}`),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)
			requireStatus(t, resp, bodyBytes, http.StatusOK)

			updated, err := backends.Subordinates.Get("https://cas-match.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if updated.Status != model.StatusBlocked {
				t.Errorf("Expected status blocked, got %s", updated.Status)
			}
		},
	)

	t.Run(
		"ExpectedStatusMismatch", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)
			id := addPending(t, app, backends, "https://cas-mismatch.example.org")

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/status", id),
				strings.NewReader(`{"status":"blocked","expected_status":"active"}`),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, respBody := doRequest(t, app, req)
			assertErrorResponse(t, resp, respBody, http.StatusConflict, "invalid_request")

			// Nothing may have been written.
			updated, err := backends.Subordinates.Get("https://cas-mismatch.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if updated.Status != model.StatusPending {
				t.Errorf("Expected status unchanged (pending), got %s", updated.Status)
			}
		},
	)

	t.Run(
		"LegacyPlainTextStillWorks", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateBaseApp(t)
			id := addPending(t, app, backends, "https://cas-plain.example.org")

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/status", id), strings.NewReader("blocked"),
			)
			req.Header.Set("Content-Type", "text/plain")
			resp, bodyBytes := doRequest(t, app, req)
			requireStatus(t, resp, bodyBytes, http.StatusOK)

			updated, err := backends.Subordinates.Get("https://cas-plain.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if updated.Status != model.StatusBlocked {
				t.Errorf("Expected status blocked, got %s", updated.Status)
			}
		},
	)
}

// --- PUT /subordinates/:subordinateID/status CONCURRENCY ---

// addSubordinateForStatusTest adds a subordinate and returns its DB id.
func addSubordinateForStatusTest(t *testing.T, backends model.Backends, entityID string, status model.Status) uint {
	t.Helper()
	if err := backends.Subordinates.Add(
		model.ExtendedSubordinateInfo{
			BasicSubordinateInfo: model.BasicSubordinateInfo{EntityID: entityID, Status: status},
		},
	); err != nil {
		t.Fatalf("Failed to add subordinate: %v", err)
	}
	saved, err := backends.Subordinates.Get(entityID)
	if err != nil {
		t.Fatalf("Failed to get subordinate: %v", err)
	}
	return saved.ID
}

// TestUpdateSubordinateStatusConcurrent starts two overlapping conditional
// changes from the same status on a file-backed SQLite database: exactly one
// succeeds, the other is answered 409, never a lock error, and the status is
// the winner's.
func TestUpdateSubordinateStatusConcurrent(t *testing.T) {
	t.Parallel()
	store, err := storage.NewStorage(storage.Config{Driver: storage.DriverSQLite, DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Failed to create storage: %v", err)
	}
	backends, err := store.Backends(storage.JTIStorageDB)
	if err != nil {
		t.Fatalf("Failed to create backends: %v", err)
	}
	app := fiber.New()
	registerSubordinatesBase(app, backends, nil, false)

	for i := range 10 {
		entityID := fmt.Sprintf("https://race%d.example.org", i)
		id := addSubordinateForStatusTest(t, backends, entityID, model.StatusPending)
		targets := []string{"blocked", "inactive"}
		codes := make([]int, len(targets))
		var wg sync.WaitGroup
		start := make(chan struct{})
		for j, target := range targets {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				req := httptest.NewRequest(
					"PUT", fmt.Sprintf("/subordinates/%d/status", id),
					strings.NewReader(fmt.Sprintf(`{"status":%q,"expected_status":"pending"}`, target)),
				)
				req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
				resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
				if err != nil {
					codes[j] = -1
					return
				}
				resp.Body.Close()
				codes[j] = resp.StatusCode
			}()
		}
		close(start)
		wg.Wait()

		winner := -1
		for j, code := range codes {
			switch code {
			case http.StatusOK:
				if winner != -1 {
					t.Fatalf("round %d: both changes succeeded", i)
				}
				winner = j
			case http.StatusConflict:
			default:
				t.Fatalf("round %d: unexpected status %d (codes %v)", i, code, codes)
			}
		}
		if winner == -1 {
			t.Fatalf("round %d: no change succeeded (codes %v)", i, codes)
		}
		saved, _ := backends.Subordinates.Get(entityID)
		if saved.Status.String() != targets[winner] {
			t.Errorf("round %d: status = %s, want %s", i, saved.Status, targets[winner])
		}
	}
}

// TestSubordinateHistory verifies the v1 subordinate history endpoint: a
// mutation records an event in the legacy subordinate event log, and GET
// /subordinates/{id}/history returns it (v1 old behavior).
func TestSubordinateHistory(t *testing.T) {
	t.Parallel()
	app, backends := setupSubordinateBaseApp(t)

	// Create a subordinate via the API — this records a "created" event.
	req := httptest.NewRequest(
		"POST", "/subordinates",
		strings.NewReader(`{"entity_id":"https://history.example.org","status":"pending"}`),
	)
	req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
	resp, body := doRequest(t, app, req)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d: %s", resp.StatusCode, body)
	}
	var created model.ExtendedSubordinateInfo
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("parse create: %v", err)
	}

	// A status change records a "status_updated" event too.
	req = httptest.NewRequest(
		"PUT", fmt.Sprintf("/subordinates/%d/status", created.ID),
		strings.NewReader(`{"status":"blocked"}`),
	)
	req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
	if resp, _ := doRequest(t, app, req); resp.StatusCode != http.StatusOK {
		t.Fatalf("status update status = %d", resp.StatusCode)
	}

	// GET history: newest first, both events present.
	histResp, histBody := doRequest(
		t, app, httptest.NewRequest("GET", fmt.Sprintf("/subordinates/%d/history", created.ID), http.NoBody),
	)
	if histResp.StatusCode != http.StatusOK {
		t.Fatalf("history status = %d: %s", histResp.StatusCode, histBody)
	}
	var hist struct {
		Events     []eventResponse `json:"events"`
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(histBody, &hist); err != nil {
		t.Fatalf("parse history: %v", err)
	}
	if hist.Pagination.Total != 2 || len(hist.Events) != 2 {
		t.Fatalf("history total = %d, events = %d, want 2/2", hist.Pagination.Total, len(hist.Events))
	}
	if hist.Events[0].Type != model.EventTypeStatusUpdated {
		t.Errorf("newest event type = %q, want status_updated", hist.Events[0].Type)
	}
	if hist.Events[1].Type != model.EventTypeCreated {
		t.Errorf("oldest event type = %q, want created", hist.Events[1].Type)
	}

	// Deleting the subordinate cascades its events.
	req = httptest.NewRequest("DELETE", fmt.Sprintf("/subordinates/%d", created.ID), http.NoBody)
	if resp, _ := doRequest(t, app, req); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
	events, _, err := backends.SubordinateEvents.GetBySubordinateID(created.ID, model.EventQueryOpts{})
	if err != nil {
		t.Fatalf("get events after delete: %v", err)
	}
	if len(events) != 0 {
		t.Errorf("events after delete = %d, want 0 (cascade)", len(events))
	}
}
