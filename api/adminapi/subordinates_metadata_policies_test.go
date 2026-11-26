package adminapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lib/oidfedconst"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// setupSubordinateMetadataPoliciesApp creates a Fiber app and registers metadata policies endpoints.
func setupSubordinateMetadataPoliciesApp(t *testing.T) (*fiber.App, model.Backends) {
	t.Helper()
	store := newSubordinateTestStorage(t)

	backends := model.Backends{
		Subordinates:      store.SubordinateStorage(),
		SubordinateEvents: store.SubordinateEventsStorage(),
		KV:                store.KeyValue(),
		Transaction: func(fn model.TransactionFunc) error {
			return fn(
				&model.Backends{
					Subordinates:      store.SubordinateStorage(),
					SubordinateEvents: store.SubordinateEventsStorage(),
					KV:                store.KeyValue(),
				},
			)
		},
	}

	app := fiber.New()
	registerSubordinateMetadataPolicies(app, "/subordinates/:subordinateID/metadata-policies", backends)
	return app, backends
}

func requireMetadataPolicies(t *testing.T, policies *oidfed.MetadataPolicies) *oidfed.MetadataPolicies {
	t.Helper()
	if policies == nil {
		t.Fatalf("Expected MetadataPolicy to be saved in DB, got nil")
	}
	return policies
}

func requireFirstStringInAnySliceValue(t *testing.T, value any, name string) string {
	t.Helper()

	values, ok := value.([]any)
	if !ok {
		t.Fatalf("Expected %s to be []any, got %T", name, value)
	}
	if len(values) == 0 {
		t.Fatalf("Expected %s to contain at least one value", name)
	}

	first, ok := values[0].(string)
	if !ok {
		t.Fatalf("Expected first %s value to be string, got %T", name, values[0])
	}

	return first
}

// --- GET /subordinates/:subordinateID/metadata-policies TESTS ---

func TestGetSubordinateMetadataPolicies(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success/WithPolicies", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			policy := &oidfed.MetadataPolicies{
				RelyingParty: oidfed.MetadataPolicy{
					"contacts": oidfed.MetadataPolicyEntry{
						"add": []any{"admin@example.org"},
					},
				},
			}

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://has-policy.example.org",
					},
					MetadataPolicy: policy,
				},
			)
			saved, err := backends.Subordinates.Get("https://has-policy.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest("GET", fmt.Sprintf("/subordinates/%d/metadata-policies", saved.ID), http.NoBody)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)

			var result oidfed.MetadataPolicies
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if result.RelyingParty == nil {
				t.Fatalf("Expected RelyingParty policy to be set")
			}
			contacts, ok := result.RelyingParty["contacts"]
			if !ok || contacts["add"] == nil {
				t.Errorf("Failed to retrieve correctly unmarshaled policy: %+v", result)
			}
		},
	)

	t.Run(
		"NoPolicies", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://no-policy.example.org",
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://no-policy.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest("GET", fmt.Sprintf("/subordinates/%d/metadata-policies", saved.ID), http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateMetadataPoliciesApp(t)

			req := httptest.NewRequest("GET", "/subordinates/9999/metadata-policies", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- PUT /subordinates/:subordinateID/metadata-policies TESTS ---

func TestPutSubordinateMetadataPolicies(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://put-policy.example.org",
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://put-policy.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			body := fmt.Sprintf(
				`{
			"%s": {
				"contacts": {
					"add": ["new-admin@example.org"]
				}
			}
		}`, oidfedconst.EntityTypeOpenIDRelyingParty,
			)

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/metadata-policies", saved.ID), strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Verify DB update
			updated, err := backends.Subordinates.Get("https://put-policy.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			rpPol := requireMetadataPolicies(t, updated.MetadataPolicy).RelyingParty
			contacts, ok := rpPol["contacts"]
			if !ok {
				t.Fatalf("Expected 'contacts' claim in policy")
			}
			if first := requireFirstStringInAnySliceValue(
				t, contacts["add"], "\"contacts\" add operator",
			); first != "new-admin@example.org" {
				t.Errorf("Expected 'new-admin@example.org' in Add policy, got: %q", first)
			}

			// Verify Event logging
			events, _, err := backends.SubordinateEvents.GetBySubordinateID(saved.ID, model.EventQueryOpts{})
			if err != nil {
				t.Fatalf("Failed to get events: %v", err)
			}
			found := false
			for _, e := range events {
				if e.Type == model.EventTypePolicyUpdated {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("Expected PolicyUpdated event to be logged")
			}
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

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

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/metadata-policies", saved.ID), strings.NewReader("bad json"),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusBadRequest)
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateMetadataPoliciesApp(t)

			req := httptest.NewRequest("PUT", "/subordinates/9999/metadata-policies", strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- POST /subordinates/:subordinateID/metadata-policies TESTS ---

func TestPostSubordinateMetadataPolicies(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success/CopyFromGeneral", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			// Seed a global policy in KV
			globalPolicy := &oidfed.MetadataPolicies{
				OpenIDProvider: oidfed.MetadataPolicy{
					"issuer": oidfed.MetadataPolicyEntry{
						"value": "https://global.op.example.org",
					},
				},
			}
			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, globalPolicy,
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			// Create a mock record with no policy
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://post-policy.example.org",
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://post-policy.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest("POST", fmt.Sprintf("/subordinates/%d/metadata-policies", saved.ID), http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusCreated)

			// Verify DB update copied the global policy
			updated, err := backends.Subordinates.Get("https://post-policy.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			opPol := requireMetadataPolicies(t, updated.MetadataPolicy).OpenIDProvider
			if opPol == nil {
				t.Errorf("Expected OpenIDProvider policy to exist")
			}

			issuer, ok := opPol["issuer"]
			if !ok || issuer["value"] != "https://global.op.example.org" {
				t.Errorf("Failed to retrieve correctly copied policy: %+v", updated.MetadataPolicy)
			}

			// Verify Event logging
			events, _, err := backends.SubordinateEvents.GetBySubordinateID(saved.ID, model.EventQueryOpts{})
			if err != nil {
				t.Fatalf("Failed to get events: %v", err)
			}
			found := false
			for _, e := range events {
				if e.Type == model.EventTypePolicyUpdated {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("Expected PolicyUpdated event to be logged")
			}
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateMetadataPoliciesApp(t)

			req := httptest.NewRequest("POST", "/subordinates/9999/metadata-policies", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- DELETE /subordinates/:subordinateID/metadata-policies TESTS ---

func TestDeleteSubordinateMetadataPolicies(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			// Create a mock record with an existing policy
			initialPolicy := &oidfed.MetadataPolicies{
				RelyingParty: oidfed.MetadataPolicy{
					"contacts": oidfed.MetadataPolicyEntry{
						"add": []any{"old@example.org"},
					},
				},
			}
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://delete-policy.example.org",
					},
					MetadataPolicy: initialPolicy,
				},
			)
			saved, err := backends.Subordinates.Get("https://delete-policy.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"DELETE", fmt.Sprintf("/subordinates/%d/metadata-policies", saved.ID), http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			// Verify DB update (policy should be nil)
			updated, err := backends.Subordinates.Get("https://delete-policy.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			if updated.MetadataPolicy != nil {
				t.Fatalf("Expected MetadataPolicy to be nil after deletion")
			}

			// Verify Event logging
			events, _, err := backends.SubordinateEvents.GetBySubordinateID(saved.ID, model.EventQueryOpts{})
			if err != nil {
				t.Fatalf("Failed to get events: %v", err)
			}
			found := false
			for _, e := range events {
				if e.Type == model.EventTypePolicyDeleted {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("Expected PolicyDeleted event to be logged")
			}
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateMetadataPoliciesApp(t)

			req := httptest.NewRequest("DELETE", "/subordinates/9999/metadata-policies", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- GET /subordinates/:subordinateID/metadata-policies/:entityType TESTS ---

func TestGetSubordinateMetadataPolicyByEntityType(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			policy := &oidfed.MetadataPolicies{
				RelyingParty: oidfed.MetadataPolicy{
					"contacts": oidfed.MetadataPolicyEntry{
						"add": []any{"admin@example.org"},
					},
				},
			}

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://entity-type-get.example.org",
					},
					MetadataPolicy: policy,
				},
			)
			saved, err := backends.Subordinates.Get("https://entity-type-get.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"GET", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party", saved.ID), http.NoBody,
			)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)

			var result oidfed.MetadataPolicy
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if contacts, ok := result["contacts"]; !ok || contacts["add"] == nil {
				t.Errorf("Failed to retrieve entity type policy: %+v", result)
			}
		},
	)

	t.Run(
		"NotFound/Subordinate", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateMetadataPoliciesApp(t)
			req := httptest.NewRequest("GET", "/subordinates/9999/metadata-policies/openid_relying_party", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)
			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)

	t.Run(
		"NotFound/EntityType", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://missing-type.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{},
				},
			)
			saved, err := backends.Subordinates.Get("https://missing-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"GET", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_provider", saved.ID), http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- PUT /subordinates/:subordinateID/metadata-policies/:entityType TESTS ---

func TestPutSubordinateMetadataPolicyByEntityType(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://put-type.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"old_claim": oidfed.MetadataPolicyEntry{"value": "old"},
						},
						OpenIDProvider: oidfed.MetadataPolicy{
							"untouched": oidfed.MetadataPolicyEntry{"value": "safe"},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://put-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			body := `{
			"new_claim": {
				"value": "new"
			}
		}`

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party", saved.ID),
				strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Verify DB update
			updated, err := backends.Subordinates.Get("https://put-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			policies := requireMetadataPolicies(t, updated.MetadataPolicy)
			rpPol := policies.RelyingParty
			opPol := policies.OpenIDProvider

			// Verify OP was untouched
			if opPol["untouched"] == nil {
				t.Fatal("Expected OpenIDProvider policy to remain untouched")
			}
			if opPol["untouched"]["value"] != "safe" {
				t.Errorf("Expected untouched policy value 'safe', got %v", opPol["untouched"]["value"])
			}

			// Verify RP was entirely replaced
			if rpPol["old_claim"] != nil {
				t.Errorf("Expected old RP claim to be replaced and deleted")
			}
			if newClaim, ok := rpPol["new_claim"]; !ok || newClaim["value"] != "new" {
				t.Errorf("Expected new RP claim to be set")
			}
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://bad-body-put-type.example.org",
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://bad-body-put-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party", saved.ID),
				strings.NewReader("bad json"),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusBadRequest)
		},
	)
}

// --- POST /subordinates/:subordinateID/metadata-policies/:entityType TESTS ---

func TestPostSubordinateMetadataPolicyByEntityType(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success/Merge", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://post-type.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"existing_claim": oidfed.MetadataPolicyEntry{"value": "kept"},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://post-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			body := `{
			"new_claim": {
				"add": ["merged"]
			}
		}`

			req := httptest.NewRequest(
				"POST", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party", saved.ID),
				strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Verify DB update merged the policies
			updated, err := backends.Subordinates.Get("https://post-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			rpPol := requireMetadataPolicies(t, updated.MetadataPolicy).RelyingParty

			// Old claim should still exist
			if existing, ok := rpPol["existing_claim"]; !ok || existing["value"] != "kept" {
				t.Errorf("Expected existing claim to be kept during merge")
			}

			// New claim should be added
			if newClaim, ok := rpPol["new_claim"]; !ok || newClaim["add"] == nil {
				t.Errorf("Expected new claim to be merged in")
			}
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://bad-body-post-type.example.org",
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://bad-body-post-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"POST", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party", saved.ID),
				strings.NewReader("bad json"),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusBadRequest)
		},
	)
}

// --- DELETE /subordinates/:subordinateID/metadata-policies/:entityType TESTS ---

func TestDeleteSubordinateMetadataPolicyByEntityType(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://delete-type.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"contacts": oidfed.MetadataPolicyEntry{"value": "delete-me"},
						},
						OpenIDProvider: oidfed.MetadataPolicy{
							"issuer": oidfed.MetadataPolicyEntry{"value": "keep-me"},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://delete-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"DELETE", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party", saved.ID), http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			// Verify DB update
			updated, err := backends.Subordinates.Get("https://delete-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			policies := requireMetadataPolicies(t, updated.MetadataPolicy)

			if policies.RelyingParty != nil {
				t.Errorf("Expected RelyingParty to be entirely deleted")
			}
			if policies.OpenIDProvider == nil {
				t.Fatal("Expected OpenIDProvider to be safely kept")
			}
			if policies.OpenIDProvider["issuer"] == nil || policies.OpenIDProvider["issuer"]["value"] != "keep-me" {
				t.Errorf("Expected OpenIDProvider issuer value 'keep-me', got %v", policies.OpenIDProvider)
			}
		},
	)

	t.Run(
		"NotFound/Subordinate", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateMetadataPoliciesApp(t)
			req := httptest.NewRequest(
				"DELETE", "/subordinates/9999/metadata-policies/openid_relying_party", http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)
			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)

	t.Run(
		"NotFound/EntityType", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://missing-delete-type.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{},
				},
			)
			saved, err := backends.Subordinates.Get("https://missing-delete-type.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"DELETE", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_provider", saved.ID), http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNoContent)
		},
	)
}

// --- REGRESSION: metadata-policy writes must not freeze general values ---

// TestSubordinateMetadataPolicyWriteDoesNotFreezeGeneralConstraints verifies
// that a subordinate-specific metadata policy write persists only what was
// explicitly set and does not materialize general constraints (or unrelated
// general metadata policy entity types) as a frozen snapshot on the
// subordinate. See bug: constraints writes silently freezing metadata policy.
func TestSubordinateMetadataPolicyWriteDoesNotFreezeGeneralConstraints(t *testing.T) {
	t.Parallel()

	app, backends := setupSubordinateMetadataPoliciesApp(t)

	const entityID = "https://mp-no-freeze.example.org"
	backends.Subordinates.Add(
		model.ExtendedSubordinateInfo{
			BasicSubordinateInfo: model.BasicSubordinateInfo{EntityID: entityID},
		},
	)
	saved, err := backends.Subordinates.Get(entityID)
	if err != nil {
		t.Fatalf("Failed to get subordinate: %v", err)
	}

	setGeneralConstraints := func(types []string) {
		t.Helper()
		if err := backends.KV.SetAny(
			model.KeyValueScopeSubordinateStatement, model.KeyValueKeyConstraints,
			&oidfed.ConstraintSpecification{AllowedEntityTypes: types},
		); err != nil {
			t.Fatalf("Failed to set general constraints: %v", err)
		}
	}

	setGeneralConstraints([]string{"openid_provider"})

	// Write a subordinate-specific metadata policy for one entity type.
	body := `{"organization_name": {"value": "sub-org"}}`
	req := httptest.NewRequest(
		"PUT", fmt.Sprintf("/subordinates/%d/metadata-policies/federation_entity", saved.ID),
		strings.NewReader(body),
	)
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)

	// The write must not have materialized the general constraints onto the subordinate.
	raw, err := backends.Subordinates.GetByDBIDRaw(fmt.Sprintf("%d", saved.ID))
	if err != nil {
		t.Fatalf("Failed to get raw subordinate: %v", err)
	}
	if raw.Constraints != nil {
		t.Fatalf("Metadata policy write materialized the general constraints onto the subordinate")
	}

	// The stored policy must contain only the entity type that was explicitly set.
	mp := requireMetadataPolicies(t, raw.MetadataPolicy)
	if mp.OpenIDProvider != nil {
		t.Fatalf("Metadata policy write snapshot an unrelated general entity type onto the subordinate")
	}
	if mp.FederationEntity == nil || mp.FederationEntity["organization_name"]["value"] != "sub-org" {
		t.Fatalf("Expected federation_entity policy to be stored, got %+v", mp)
	}

	// Changing the general constraints must still live-follow for the subordinate.
	setGeneralConstraints([]string{"oauth_client"})
	resolved, err := backends.Subordinates.Get(entityID)
	if err != nil {
		t.Fatalf("Failed to get subordinate: %v", err)
	}
	if resolved.Constraints == nil ||
		len(resolved.Constraints.AllowedEntityTypes) != 1 ||
		resolved.Constraints.AllowedEntityTypes[0] != "oauth_client" {
		t.Fatalf("Expected subordinate to keep live-following general constraints, got %+v", resolved.Constraints)
	}
}

// --- GET /subordinates/:subordinateID/metadata-policies/:entityType/:claim TESTS ---

func TestGetSubordinateMetadataPolicyByClaim(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://claim-get.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"contacts": oidfed.MetadataPolicyEntry{
								"add": []any{"admin@example.org"},
							},
							"other": oidfed.MetadataPolicyEntry{"value": "ignored"},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://claim-get.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"GET", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts", saved.ID),
				http.NoBody,
			)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)

			var result oidfed.MetadataPolicyEntry
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			addVal, ok := result["add"]
			if !ok {
				t.Fatalf("Expected add operator in claim policy")
			}
			if first := requireFirstStringInAnySliceValue(t, addVal, "\"add\" operator"); first != "admin@example.org" {
				t.Errorf("Failed to retrieve claim policy correctly: %+v", result)
			}
		},
	)

	t.Run(
		"NotFound/Claim", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://missing-claim.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{}, // exists but empty
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://missing-claim.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"GET", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/missing", saved.ID),
				http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- PUT /subordinates/:subordinateID/metadata-policies/:entityType/:claim TESTS ---

func TestPutSubordinateMetadataPolicyByClaim(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://put-claim.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"contacts": oidfed.MetadataPolicyEntry{
								"add": []any{"old@example.org"},
							},
							"safe_claim": oidfed.MetadataPolicyEntry{"value": "untouched"},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://put-claim.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			body := `{
			"value": "new_direct_value"
		}`

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts", saved.ID),
				strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Verify DB update
			updated, err := backends.Subordinates.Get("https://put-claim.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			rpPol := requireMetadataPolicies(t, updated.MetadataPolicy).RelyingParty

			if rpPol["safe_claim"] == nil {
				t.Fatal("Expected other claims to remain untouched")
			}
			if rpPol["safe_claim"]["value"] != "untouched" {
				t.Errorf("Expected safe_claim value 'untouched', got %v", rpPol["safe_claim"]["value"])
			}

			contacts := rpPol["contacts"]
			if contacts["add"] != nil {
				t.Errorf("Expected old operator add to be wiped by PUT replacement")
			}
			if contacts["value"] != "new_direct_value" {
				t.Errorf("Expected new operator value to be set")
			}
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://bad-body-put-claim.example.org",
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://bad-body-put-claim.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts", saved.ID),
				strings.NewReader("bad json"),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusBadRequest)
		},
	)
}

// --- POST /subordinates/:subordinateID/metadata-policies/:entityType/:claim TESTS ---

func TestPostSubordinateMetadataPolicyByClaim(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success/Merge", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://post-claim.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"contacts": oidfed.MetadataPolicyEntry{
								"add": []any{"old@example.org"},
							},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://post-claim.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			body := `{
			"value": "merged_value"
		}`

			req := httptest.NewRequest(
				"POST", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts", saved.ID),
				strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Verify DB update
			updated, err := backends.Subordinates.Get("https://post-claim.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			contacts := requireMetadataPolicies(t, updated.MetadataPolicy).RelyingParty["contacts"]

			// POST merges, so both operators should exist in this specific claim
			if first := requireFirstStringInAnySliceValue(
				t, contacts["add"], "\"contacts\" add operator",
			); first != "old@example.org" {
				t.Errorf("Expected old \"add\" operator to be kept")
			}
			if contacts["value"] != "merged_value" {
				t.Errorf("Expected new \"value\" operator to be merged in")
			}
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, _ := setupSubordinateMetadataPoliciesApp(t)
			req := httptest.NewRequest(
				"POST", "/subordinates/1/metadata-policies/openid_relying_party/contacts", strings.NewReader("bad json"),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)
			assertStatus(t, resp, bodyBytes, http.StatusBadRequest)
		},
	)
}

// --- DELETE /subordinates/:subordinateID/metadata-policies/:entityType/:claim TESTS ---

func TestDeleteSubordinateMetadataPolicyByClaim(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://delete-claim.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"delete_me": oidfed.MetadataPolicyEntry{"value": "bye"},
							"keep_me":   oidfed.MetadataPolicyEntry{"value": "staying"},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://delete-claim.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"DELETE", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/delete_me", saved.ID),
				http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			// Verify DB update
			updated, err := backends.Subordinates.Get("https://delete-claim.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			rpPol := updated.MetadataPolicy.RelyingParty

			if _, ok := rpPol["delete_me"]; ok {
				t.Errorf("Expected claim \"delete_me\" to be deleted")
			}
			if _, ok := rpPol["keep_me"]; !ok {
				t.Errorf("Expected claim \"keep_me\" to be retained safely")
			}
		},
	)

	t.Run(
		"NotFound/Claim", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://missing-delete-claim.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://missing-delete-claim.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"DELETE", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/not_here", saved.ID),
				http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- GET /subordinates/:subordinateID/metadata-policies/:entityType/:claim/:operator TESTS ---

func TestGetSubordinateMetadataPolicyByOperator(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://operator-get.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"contacts": oidfed.MetadataPolicyEntry{
								"add": []any{"admin@example.org"},
							},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://operator-get.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"GET", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts/add", saved.ID),
				http.NoBody,
			)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)

			var result []any
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if first := requireFirstStringInAnySliceValue(t, result, "operator policy"); first != "admin@example.org" {
				t.Errorf("Failed to retrieve operator policy correctly: %+v", result)
			}
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://missing-operator.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"contacts": oidfed.MetadataPolicyEntry{},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://missing-operator.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"GET", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts/add", saved.ID),
				http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// --- PUT & POST /subordinates/:subordinateID/metadata-policies/:entityType/:claim/:operator TESTS ---

func TestPutSubordinateMetadataPolicyByOperator(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://put-operator.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"contacts": oidfed.MetadataPolicyEntry{
								"add":   []any{"old@example.org"},
								"value": "untouched",
							},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://put-operator.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			body := `["new@example.org"]`

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts/add", saved.ID),
				strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Verify DB update
			updated, err := backends.Subordinates.Get("https://put-operator.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			contacts := requireMetadataPolicies(t, updated.MetadataPolicy).RelyingParty["contacts"]

			if contacts["value"] != "untouched" {
				t.Errorf("Expected sibling operators to remain safely untouched")
			}

			if first := requireFirstStringInAnySliceValue(
				t, contacts["add"], "\"contacts\" add operator",
			); first != "new@example.org" {
				t.Errorf("Expected operator data to be fully replaced")
			}
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://bad-body-put-op.example.org",
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://bad-body-put-op.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"PUT", fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts/add", saved.ID),
				strings.NewReader("bad json"),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusBadRequest)
		},
	)
}

// --- DELETE /subordinates/:subordinateID/metadata-policies/:entityType/:claim/:operator TESTS ---

func TestDeleteSubordinateMetadataPolicyByOperator(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)

			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://delete-operator.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"contacts": oidfed.MetadataPolicyEntry{
								"delete_me": "gone",
								"keep_me":   "staying",
							},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://delete-operator.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"DELETE",
				fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts/delete_me", saved.ID),
				http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			// Verify DB update
			updated, err := backends.Subordinates.Get("https://delete-operator.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}
			contacts := requireMetadataPolicies(t, updated.MetadataPolicy).RelyingParty["contacts"]

			if _, ok := contacts["delete_me"]; ok {
				t.Errorf("Expected operator delete_me to be deleted")
			}
			if _, ok := contacts["keep_me"]; !ok {
				t.Errorf("Expected operator keep_me to be safely retained")
			}
		},
	)

	t.Run(
		"NotFound", func(t *testing.T) {
			t.Parallel()
			app, backends := setupSubordinateMetadataPoliciesApp(t)
			backends.Subordinates.Add(
				model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: "https://missing-delete-op.example.org",
					},
					MetadataPolicy: &oidfed.MetadataPolicies{
						RelyingParty: oidfed.MetadataPolicy{
							"contacts": oidfed.MetadataPolicyEntry{},
						},
					},
				},
			)
			saved, err := backends.Subordinates.Get("https://missing-delete-op.example.org")
			if err != nil {
				t.Fatalf("Failed to get subordinate: %v", err)
			}

			req := httptest.NewRequest(
				"DELETE",
				fmt.Sprintf("/subordinates/%d/metadata-policies/openid_relying_party/contacts/not_here", saved.ID),
				http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusNotFound)
		},
	)
}

// ============================================================================
// GENERAL METADATA POLICIES TESTS
// ============================================================================

// setupGeneralMetadataPoliciesApp creates a Fiber app and registers general metadata policies endpoints.
func setupGeneralMetadataPoliciesApp(t *testing.T) (*fiber.App, model.Backends) {
	t.Helper()
	store := newSubordinateTestStorage(t)

	backends := model.Backends{
		KV: store.KeyValue(),
	}

	app := fiber.New()
	registerGeneralMetadataPolicies(app, "/subordinates/metadata-policies", backends.KV)
	return app, backends
}

// --- GET & PUT /subordinates/metadata-policies TESTS ---

func TestGetGeneralMetadataPolicies(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success/WithPolicies", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			policy := &oidfed.MetadataPolicies{
				RelyingParty: oidfed.MetadataPolicy{
					"contacts": oidfed.MetadataPolicyEntry{
						"add": []any{"global-admin@example.org"},
					},
				},
			}
			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, policy,
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			req := httptest.NewRequest("GET", "/subordinates/metadata-policies", http.NoBody)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)

			var result oidfed.MetadataPolicies
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if result.RelyingParty == nil {
				t.Fatalf("Expected RelyingParty policy to be set")
			}
			contacts, ok := result.RelyingParty["contacts"]
			if !ok {
				t.Fatalf("Expected contacts claim in policy")
			}
			if first := requireFirstStringInAnySliceValue(
				t, contacts["add"], "\"contacts\" add operator",
			); first != "global-admin@example.org" {
				t.Errorf("Failed to retrieve correctly unmarshaled policy: %+v", result)
			}
		},
	)

	t.Run(
		"NoPolicies", func(t *testing.T) {
			t.Parallel()
			app, _ := setupGeneralMetadataPoliciesApp(t)

			req := httptest.NewRequest("GET", "/subordinates/metadata-policies", http.NoBody)
			resp, body := doRequest(t, app, req)

			// General policies behave differently than subordinate-specific policies.
			// If no global policy is found in KV, the store returns an empty MetadataPolicies struct,
			// and the handler returns 200 OK with `{}`, not a 404.
			assertStatus(t, resp, body, http.StatusOK)

			if string(body) != "{}" {
				t.Errorf("Expected empty JSON object '{}', got %s", string(body))
			}
		},
	)
}

func TestPutGeneralMetadataPolicies(t *testing.T) {
	t.Parallel()
	t.Run(
		"Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			body := fmt.Sprintf(
				`{
			"%s": {
				"contacts": {
					"add": ["new-global-admin@example.org"]
				}
			}
		}`, oidfedconst.EntityTypeOpenIDRelyingParty,
			)

			req := httptest.NewRequest("PUT", "/subordinates/metadata-policies", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			// Verify DB update
			var updated oidfed.MetadataPolicies
			found, err := backends.KV.GetAs(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &updated,
			)
			if err != nil {
				t.Fatalf("Failed to get KV value: %v", err)
			}
			if !found {
				t.Fatalf("Expected MetadataPolicy to be saved in KV")
			}

			rpPol := updated.RelyingParty
			contacts, ok := rpPol["contacts"]
			if !ok {
				t.Fatalf("Expected 'contacts' claim in policy")
			}
			if first := requireFirstStringInAnySliceValue(
				t, contacts["add"], "\"contacts\" add operator",
			); first != "new-global-admin@example.org" {
				t.Errorf("Expected 'new-global-admin@example.org' in Add policy, got: %q", first)
			}
		},
	)

	t.Run(
		"InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, _ := setupGeneralMetadataPoliciesApp(t)

			req := httptest.NewRequest("PUT", "/subordinates/metadata-policies", strings.NewReader("bad json"))
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			assertStatus(t, resp, bodyBytes, http.StatusBadRequest)
		},
	)
}

// --- /subordinates/metadata-policies/:entityType TESTS ---

func TestGeneralMetadataPolicyByEntityType(t *testing.T) {
	t.Parallel()
	t.Run(
		"GET Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			policy := &oidfed.MetadataPolicies{
				RelyingParty: oidfed.MetadataPolicy{
					"contacts": oidfed.MetadataPolicyEntry{
						"add": []any{"admin@example.org"},
					},
				},
			}
			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, policy,
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			req := httptest.NewRequest("GET", "/subordinates/metadata-policies/openid_relying_party", http.NoBody)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)

			var result oidfed.MetadataPolicy
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if contacts, ok := result["contacts"]; !ok || contacts["add"] == nil {
				t.Errorf("Failed to retrieve entity type policy: %+v", result)
			}
		},
	)

	t.Run(
		"PUT Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"old_claim": oidfed.MetadataPolicyEntry{"value": "old"},
					},
					OpenIDProvider: oidfed.MetadataPolicy{
						"untouched": oidfed.MetadataPolicyEntry{"value": "safe"},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			body := `{"new_claim": {"value": "new"}}`
			req := httptest.NewRequest(
				"PUT", "/subordinates/metadata-policies/openid_relying_party", strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			var updated oidfed.MetadataPolicies
			if _, err := backends.KV.GetAs(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &updated,
			); err != nil {
				t.Fatalf("Failed to get KV value: %v", err)
			}
			rpPol := updated.RelyingParty
			opPol := updated.OpenIDProvider

			if opPol["untouched"] == nil {
				t.Errorf("Expected OpenIDProvider policy to remain untouched")
			}
			if rpPol["old_claim"] != nil {
				t.Errorf("Expected old RP claim to be replaced")
			}
			if newClaim, ok := rpPol["new_claim"]; !ok || newClaim["value"] != "new" {
				t.Errorf("Expected new RP claim to be set")
			}
		},
	)

	t.Run(
		"POST Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"existing_claim": oidfed.MetadataPolicyEntry{"value": "kept"},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			body := `{"new_claim": {"add": ["merged"]}}`
			req := httptest.NewRequest(
				"POST", "/subordinates/metadata-policies/openid_relying_party", strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			var updated oidfed.MetadataPolicies
			if _, err := backends.KV.GetAs(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &updated,
			); err != nil {
				t.Fatalf("Failed to get KV value: %v", err)
			}
			rpPol := updated.RelyingParty

			if existing, ok := rpPol["existing_claim"]; !ok || existing["value"] != "kept" {
				t.Errorf("Expected existing claim to be kept")
			}
			if newClaim, ok := rpPol["new_claim"]; !ok || newClaim["add"] == nil {
				t.Errorf("Expected new claim to be merged in")
			}
		},
	)

	t.Run(
		"DELETE Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"contacts": oidfed.MetadataPolicyEntry{"value": "delete-me"},
					},
					OpenIDProvider: oidfed.MetadataPolicy{
						"issuer": oidfed.MetadataPolicyEntry{"value": "keep-me"},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			req := httptest.NewRequest("DELETE", "/subordinates/metadata-policies/openid_relying_party", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			var updated oidfed.MetadataPolicies
			if _, err := backends.KV.GetAs(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &updated,
			); err != nil {
				t.Fatalf("Failed to get KV value: %v", err)
			}
			if updated.RelyingParty != nil {
				t.Errorf("Expected RelyingParty to be deleted")
			}
			if updated.OpenIDProvider == nil {
				t.Fatal("Expected OpenIDProvider to be kept")
			}
			if updated.OpenIDProvider["issuer"] == nil || updated.OpenIDProvider["issuer"]["value"] != "keep-me" {
				t.Errorf("Expected OpenIDProvider issuer value 'keep-me', got %v", updated.OpenIDProvider)
			}
		},
	)
}

// --- /subordinates/metadata-policies/:entityType/:claim TESTS ---

func TestGeneralMetadataPolicyByClaim(t *testing.T) {
	t.Parallel()
	t.Run(
		"GET Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"contacts": oidfed.MetadataPolicyEntry{
							"add": []any{"admin@example.org"},
						},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			req := httptest.NewRequest(
				"GET", "/subordinates/metadata-policies/openid_relying_party/contacts", http.NoBody,
			)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)

			var result oidfed.MetadataPolicyEntry
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			addVal, ok := result["add"]
			if !ok {
				t.Fatalf("Expected add operator in claim policy")
			}
			if first := requireFirstStringInAnySliceValue(t, addVal, "\"add\" operator"); first != "admin@example.org" {
				t.Errorf("Failed to retrieve claim policy: %+v", result)
			}
		},
	)

	t.Run(
		"PUT Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"contacts": oidfed.MetadataPolicyEntry{
							"add": []any{"old@example.org"},
						},
						"safe_claim": oidfed.MetadataPolicyEntry{"value": "untouched"},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			body := `{"value": "new_direct_value"}`
			req := httptest.NewRequest(
				"PUT", "/subordinates/metadata-policies/openid_relying_party/contacts", strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			var updated oidfed.MetadataPolicies
			if _, err := backends.KV.GetAs(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &updated,
			); err != nil {
				t.Fatalf("Failed to get KV value: %v", err)
			}
			rpPol := updated.RelyingParty
			contacts := rpPol["contacts"]

			if contacts["add"] != nil {
				t.Errorf("Expected old operator add to be wiped")
			}
			if contacts["value"] != "new_direct_value" {
				t.Errorf("Expected new operator value to be set")
			}
		},
	)

	t.Run(
		"POST Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"contacts": oidfed.MetadataPolicyEntry{
							"add": []any{"old@example.org"},
						},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			body := `{"value": "merged_value"}`
			req := httptest.NewRequest(
				"POST", "/subordinates/metadata-policies/openid_relying_party/contacts", strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			var updated oidfed.MetadataPolicies
			if _, err := backends.KV.GetAs(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &updated,
			); err != nil {
				t.Fatalf("Failed to get KV value: %v", err)
			}
			contacts := updated.RelyingParty["contacts"]

			if contacts["add"] == nil {
				t.Errorf("Expected old operator to be kept")
			}
			if contacts["value"] != "merged_value" {
				t.Errorf("Expected new operator to be merged in")
			}
		},
	)

	t.Run(
		"DELETE Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"delete_me": oidfed.MetadataPolicyEntry{"value": "bye"},
						"keep_me":   oidfed.MetadataPolicyEntry{"value": "staying"},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			req := httptest.NewRequest(
				"DELETE", "/subordinates/metadata-policies/openid_relying_party/delete_me", http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			var updated oidfed.MetadataPolicies
			if _, err := backends.KV.GetAs(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &updated,
			); err != nil {
				t.Fatalf("Failed to get KV value: %v", err)
			}
			rpPol := updated.RelyingParty

			if _, ok := rpPol["delete_me"]; ok {
				t.Errorf("Expected claim 'delete_me' to be deleted")
			}
			if _, ok := rpPol["keep_me"]; !ok {
				t.Errorf("Expected claim 'keep_me' to be retained")
			}
		},
	)
}

// --- /subordinates/metadata-policies/:entityType/:claim/:operator TESTS ---

func TestGeneralMetadataPolicyByOperator(t *testing.T) {
	t.Parallel()
	t.Run(
		"GET Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"contacts": oidfed.MetadataPolicyEntry{
							"add": []any{"admin@example.org"},
						},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			req := httptest.NewRequest(
				"GET", "/subordinates/metadata-policies/openid_relying_party/contacts/add", http.NoBody,
			)
			resp, body := doRequest(t, app, req)

			requireStatus(t, resp, body, http.StatusOK)

			var result []any
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if first := requireFirstStringInAnySliceValue(t, result, "operator policy"); first != "admin@example.org" {
				t.Errorf("Failed to retrieve operator policy: %+v", result)
			}
		},
	)

	t.Run(
		"PUT Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"contacts": oidfed.MetadataPolicyEntry{
							"add":   []any{"old@example.org"},
							"value": "untouched",
						},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			body := `["new@example.org"]`
			req := httptest.NewRequest(
				"PUT", "/subordinates/metadata-policies/openid_relying_party/contacts/add", strings.NewReader(body),
			)
			req.Header.Set("Content-Type", "application/json")
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusOK)

			var updated oidfed.MetadataPolicies
			if _, err := backends.KV.GetAs(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &updated,
			); err != nil {
				t.Fatalf("Failed to get KV value: %v", err)
			}
			contacts := updated.RelyingParty["contacts"]

			if contacts["value"] != "untouched" {
				t.Errorf("Expected sibling operators to remain untouched")
			}
			if first := requireFirstStringInAnySliceValue(
				t, contacts["add"], "\"contacts\" add operator",
			); first != "new@example.org" {
				t.Errorf("Expected operator data to be fully replaced")
			}
		},
	)

	t.Run(
		"DELETE Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupGeneralMetadataPoliciesApp(t)

			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &oidfed.MetadataPolicies{
					RelyingParty: oidfed.MetadataPolicy{
						"contacts": oidfed.MetadataPolicyEntry{
							"delete_me": "gone",
							"keep_me":   "staying",
						},
					},
				},
			); err != nil {
				t.Fatalf("Failed to set KV value: %v", err)
			}

			req := httptest.NewRequest(
				"DELETE", "/subordinates/metadata-policies/openid_relying_party/contacts/delete_me", http.NoBody,
			)
			resp, bodyBytes := doRequest(t, app, req)

			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			var updated oidfed.MetadataPolicies
			if _, err := backends.KV.GetAs(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &updated,
			); err != nil {
				t.Fatalf("Failed to get KV value: %v", err)
			}
			contacts := updated.RelyingParty["contacts"]

			if _, ok := contacts["delete_me"]; ok {
				t.Errorf("Expected operator delete_me to be deleted")
			}
			if _, ok := contacts["keep_me"]; !ok {
				t.Errorf("Expected operator keep_me to be safely retained")
			}
		},
	)
}

// --- /subordinates/metadata-policy-crit TESTS ---

func setupMetadataPolicyCritApp(t *testing.T) (*fiber.App, model.Backends) {
	t.Helper()
	store := newSubordinateTestStorage(t)
	backends := model.Backends{
		KV: store.KeyValue(),
	}
	app := fiber.New()
	registerSubordinateMetadataPolicyCrit(app, backends.KV)
	return app, backends
}

func TestMetadataPolicyCrit(t *testing.T) {
	t.Parallel()

	t.Run(
		"GET Success/Empty", func(t *testing.T) {
			t.Parallel()
			app, _ := setupMetadataPolicyCritApp(t)

			req := httptest.NewRequest("GET", "/subordinates/metadata-policy-crit", http.NoBody)
			resp, body := doRequest(t, app, req)
			requireStatus(t, resp, body, http.StatusOK)

			var operators []string
			if err := json.Unmarshal(body, &operators); err != nil {
				t.Fatalf("Failed to unmarshal response: %v", err)
			}
			if len(operators) != 0 {
				t.Errorf("Expected empty operators list, got %v", operators)
			}
		},
	)

	t.Run(
		"PUT and GET Success", func(t *testing.T) {
			t.Parallel()
			app, _ := setupMetadataPolicyCritApp(t)

			// PUT a list of operators
			putBody := `["value","add","subset_of"]`
			req := httptest.NewRequest("PUT", "/subordinates/metadata-policy-crit", strings.NewReader(putBody))
			req.Header.Set("Content-Type", "application/json")
			resp, body := doRequest(t, app, req)
			requireStatus(t, resp, body, http.StatusOK)

			var putResult []string
			if err := json.Unmarshal(body, &putResult); err != nil {
				t.Fatalf("Failed to unmarshal PUT response: %v", err)
			}
			if len(putResult) != 3 {
				t.Errorf("Expected 3 operators, got %d", len(putResult))
			}

			// Verify GET returns the same list
			req = httptest.NewRequest("GET", "/subordinates/metadata-policy-crit", http.NoBody)
			resp, body = doRequest(t, app, req)
			requireStatus(t, resp, body, http.StatusOK)

			var getResult []string
			if err := json.Unmarshal(body, &getResult); err != nil {
				t.Fatalf("Failed to unmarshal GET response: %v", err)
			}
			if len(getResult) != 3 || getResult[0] != "value" {
				t.Errorf("Expected [value add subset_of], got %v", getResult)
			}
		},
	)

	t.Run(
		"PUT InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, _ := setupMetadataPolicyCritApp(t)

			req := httptest.NewRequest("PUT", "/subordinates/metadata-policy-crit", strings.NewReader(`not-json`))
			req.Header.Set("Content-Type", "application/json")
			resp, body := doRequest(t, app, req)
			assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"POST Success", func(t *testing.T) {
			t.Parallel()
			app, _ := setupMetadataPolicyCritApp(t)

			req := httptest.NewRequest("POST", "/subordinates/metadata-policy-crit", strings.NewReader(`"value"`))
			req.Header.Set("Content-Type", "application/json")
			resp, body := doRequest(t, app, req)
			requireStatus(t, resp, body, http.StatusCreated)

			var result string
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("Failed to unmarshal response: %v", err)
			}
			if result != "value" {
				t.Errorf("Expected 'value', got %q", result)
			}
		},
	)

	t.Run(
		"POST Duplicate/Conflict", func(t *testing.T) {
			t.Parallel()
			app, backends := setupMetadataPolicyCritApp(t)

			// Seed an existing operator
			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicyCrit, []string{"value"},
			); err != nil {
				t.Fatalf("Failed to seed: %v", err)
			}

			// POST duplicate
			req := httptest.NewRequest("POST", "/subordinates/metadata-policy-crit", strings.NewReader(`"value"`))
			req.Header.Set("Content-Type", "application/json")
			resp, body := doRequest(t, app, req)
			assertErrorResponse(t, resp, body, http.StatusConflict, "invalid_request")
		},
	)

	t.Run(
		"POST InvalidBody", func(t *testing.T) {
			t.Parallel()
			app, _ := setupMetadataPolicyCritApp(t)

			req := httptest.NewRequest("POST", "/subordinates/metadata-policy-crit", strings.NewReader(`{not-json`))
			req.Header.Set("Content-Type", "application/json")
			resp, body := doRequest(t, app, req)
			assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
		},
	)

	t.Run(
		"DELETE Success", func(t *testing.T) {
			t.Parallel()
			app, backends := setupMetadataPolicyCritApp(t)

			// Seed
			if err := backends.KV.SetAny(
				model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicyCrit, []string{
					"value",
					"add",
				},
			); err != nil {
				t.Fatalf("Failed to seed: %v", err)
			}

			req := httptest.NewRequest("DELETE", "/subordinates/metadata-policy-crit/value", http.NoBody)
			resp, bodyBytes := doRequest(t, app, req)
			requireStatus(t, resp, bodyBytes, http.StatusNoContent)

			// Verify only "add" remains
			req = httptest.NewRequest("GET", "/subordinates/metadata-policy-crit", http.NoBody)
			resp, body := doRequest(t, app, req)
			requireStatus(t, resp, body, http.StatusOK)

			var remaining []string
			if err := json.Unmarshal(body, &remaining); err != nil {
				t.Fatalf("Failed to unmarshal: %v", err)
			}
			if len(remaining) != 1 || remaining[0] != "add" {
				t.Errorf("Expected [add], got %v", remaining)
			}
		},
	)

	t.Run(
		"DELETE NotFound", func(t *testing.T) {
			t.Parallel()
			app, _ := setupMetadataPolicyCritApp(t)

			req := httptest.NewRequest("DELETE", "/subordinates/metadata-policy-crit/nonexistent", http.NoBody)
			resp, body := doRequest(t, app, req)
			assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
		},
	)
}

// --- filterUsedPolicyOperators TESTS ---

func TestFilterUsedPolicyOperators(t *testing.T) {
	t.Parallel()

	t.Run(
		"NilPolicy", func(t *testing.T) {
			t.Parallel()
			result := filterUsedPolicyOperators(nil, []oidfed.PolicyOperatorName{"value"})
			if result != nil {
				t.Errorf("Expected nil for nil policy, got %v", result)
			}
		},
	)

	t.Run(
		"EmptyCrit", func(t *testing.T) {
			t.Parallel()
			mp := &oidfed.MetadataPolicies{
				OpenIDProvider: oidfed.MetadataPolicy{
					"issuer": oidfed.MetadataPolicyEntry{"value": "x"},
				},
			}
			result := filterUsedPolicyOperators(mp, nil)
			if result != nil {
				t.Errorf("Expected nil for empty crit, got %v", result)
			}
		},
	)

	t.Run(
		"FiltersToUsedOnly", func(t *testing.T) {
			t.Parallel()
			mp := &oidfed.MetadataPolicies{
				OpenIDProvider: oidfed.MetadataPolicy{
					"issuer": oidfed.MetadataPolicyEntry{"value": "x"},
				},
				RelyingParty: oidfed.MetadataPolicy{
					"contacts": oidfed.MetadataPolicyEntry{"add": []any{"a@b.com"}},
				},
			}
			crit := []oidfed.PolicyOperatorName{
				"value",
				"add",
				"subset_of",
			}
			result := filterUsedPolicyOperators(mp, crit)

			if len(result) != 2 {
				t.Fatalf("Expected 2 filtered operators, got %d: %v", len(result), result)
			}
			// Should preserve order from configuredCrit
			if result[0] != "value" || result[1] != "add" {
				t.Errorf("Expected [value add], got %v", result)
			}
		},
	)

	t.Run(
		"NoneUsed", func(t *testing.T) {
			t.Parallel()
			mp := &oidfed.MetadataPolicies{
				OpenIDProvider: oidfed.MetadataPolicy{
					"issuer": oidfed.MetadataPolicyEntry{"value": "x"},
				},
			}
			crit := []oidfed.PolicyOperatorName{
				"subset_of",
				"superset_of",
			}
			result := filterUsedPolicyOperators(mp, crit)
			if result != nil {
				t.Errorf("Expected nil when no operators match, got %v", result)
			}
		},
	)

	t.Run(
		"ExtraEntityTypes", func(t *testing.T) {
			t.Parallel()
			mp := &oidfed.MetadataPolicies{
				Extra: map[string]oidfed.MetadataPolicy{
					"custom_type": {
						"custom_claim": oidfed.MetadataPolicyEntry{"essential": true},
					},
				},
			}
			crit := []oidfed.PolicyOperatorName{
				"essential",
				"value",
			}
			result := filterUsedPolicyOperators(mp, crit)
			if len(result) != 1 || result[0] != "essential" {
				t.Errorf("Expected [essential], got %v", result)
			}
		},
	)
}
