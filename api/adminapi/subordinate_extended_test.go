package adminapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// createTestSubordinate POSTs a pending subordinate and returns its DB id.
func createTestSubordinate(t *testing.T, app *fiber.App, entityID string) uint {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/admin/v2/subordinates", strings.NewReader(
		fmt.Sprintf(`{"entity_id":%q,"status":"pending"}`, entityID),
	))
	req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
	resp, body := doRequest(t, app, req)
	requireStatus(t, resp, body, http.StatusCreated)
	var created model.ExtendedSubordinateInfo
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("parse create response: %v", err)
	}
	if created.ID == 0 {
		t.Fatalf("created subordinate must have an id: %s", body)
	}
	return created.ID
}

// asMap decodes a JSON response body into a plain map for assertion.
func asMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("parse response as map: %v (body %s)", err, body)
	}
	return m
}

// TestSubordinateExtendedPutPatch exercises the iteration-4 extended
// subordinate write model: PATCH /subordinates/{id} and
// PUT /subordinates/{id} persist additional_claims + crit, metadata,
// metadata_policy, constraints and jwks (round-tripping with the granular
// routes), with PATCH RFC 7386 merge + null-clearing and PUT full-replacement
// semantics.
func TestSubordinateExtendedPutPatch(t *testing.T) {
	t.Parallel()
	app := setupV1V2App(t)
	subID := createTestSubordinate(t, app, "https://extended.example.org")
	base := fmt.Sprintf("/api/admin/v2/subordinates/%d", subID)
	// Granular per-sub additional-claims route is v1-only (4d); the aggregate
	// writes still round-trip with it.
	v1base := fmt.Sprintf("/api/v1/admin/subordinates/%d", subID)

	patch := func(body string) []byte {
		t.Helper()
		req := httptest.NewRequest("PATCH", base, strings.NewReader(body))
		req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
		resp, rb := doRequest(t, app, req)
		requireStatus(t, resp, rb, http.StatusOK)
		return rb
	}

	// PATCH: set metadata, metadata_policy, constraints, additional_claims+crit.
	rb := patch(`{"additional_claims":{"org_name":"ACME","scope":["openid"]},"crit":["org_name"],"metadata":{"federation_entity":{"federation_fetch_endpoint":"https://sub.example.org/fetch"}},"metadata_policy":{"openid_provider":{"sub":{"value":"abc"}}},"constraints":{"max_path_length":3}}`)
	m := asMap(t, rb)
	ac, _ := m["additional_claims"].(map[string]any)
	if ac == nil || ac["org_name"] != "ACME" {
		t.Errorf("PATCH additional_claims = %v, want org_name ACME", m["additional_claims"])
	}
	fe, _ := m["metadata"].(map[string]any)["federation_entity"].(map[string]any)
	if fe == nil || fe["federation_fetch_endpoint"] != "https://sub.example.org/fetch" {
		t.Errorf("PATCH metadata.fetch_endpoint wrong: %v", m["metadata"])
	}
	cs, _ := m["constraints"].(map[string]any)
	if cs == nil || cs["max_path_length"] != float64(3) {
		t.Errorf("PATCH constraints.max_path_length wrong: %v", m["constraints"])
	}
	mp, _ := m["metadata_policy"].(map[string]any)
	if mp == nil || mp["openid_provider"] == nil {
		t.Errorf("PATCH metadata_policy.openid_provider missing")
	}

	// crit + claims round-trip via the granular route.
	resp, body := doRequest(t, app, httptest.NewRequest("GET", v1base+"/additional-claims", nil))
	requireStatus(t, resp, body, http.StatusOK)
	var claimRows []model.SubordinateAdditionalClaim
	if err := json.Unmarshal(body, &claimRows); err != nil {
		t.Fatalf("parse granular claims: %v", err)
	}
	if len(claimRows) != 2 {
		t.Errorf("granular claim count = %d, want 2", len(claimRows))
	}
	foundCrit := false
	for _, r := range claimRows {
		if r.Claim == "org_name" && r.Crit {
			foundCrit = true
		}
	}
	if !foundCrit {
		t.Errorf("granular claims must mark org_name critical: %+v", claimRows)
	}

	// PATCH metadata merge: reserved objects merge recursively.
	rb = patch(`{"metadata":{"federation_entity":{"federation_list_endpoint":"https://sub.example.org/list"}}}`)
	m = asMap(t, rb)
	fe = m["metadata"].(map[string]any)["federation_entity"].(map[string]any)
	if fe["federation_fetch_endpoint"] != "https://sub.example.org/fetch" {
		t.Errorf("metadata merge lost fetch_endpoint, got %v", fe)
	}
	if fe["federation_list_endpoint"] != "https://sub.example.org/list" {
		t.Errorf("metadata merge list_endpoint = %v", fe["federation_list_endpoint"])
	}

	// PATCH additional_claims:null clears them.
	patch(`{"additional_claims":null,"crit":null}`)
	resp, body = doRequest(t, app, httptest.NewRequest("GET", v1base+"/additional-claims", nil))
	requireStatus(t, resp, body, http.StatusOK)
	var cleared []model.SubordinateAdditionalClaim
	if err := json.Unmarshal(body, &cleared); err != nil {
		t.Fatalf("parse cleared claims: %v", err)
	}
	if len(cleared) != 0 {
		t.Errorf("PATCH additional_claims:null must clear claims, got %+v", cleared)
	}

	// PUT: full replacement — omitted fields reset to defaults, jwks persists.
	req := httptest.NewRequest("PUT", base, strings.NewReader(
		`{"description":"replaced","additional_claims":{"scope":["openid"]},"metadata":{"federation_entity":{"federation_fetch_endpoint":"https://sub.example.org/fetch"}},"jwks":{"keys":[{"kty":"RSA","kid":"k1","n":"0vx7","e":"AQAB"}]}}`))
	req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
	resp, body = doRequest(t, app, req)
	requireStatus(t, resp, body, http.StatusOK)
	m = asMap(t, body)
	if m["description"] != "replaced" {
		t.Errorf("PUT description = %v, want replaced", m["description"])
	}
	if m["metadata_policy"] != nil {
		t.Errorf("PUT omitted metadata_policy must reset, got %v", m["metadata_policy"])
	}
	if m["constraints"] != nil {
		t.Errorf("PUT omitted constraints must reset, got %v", m["constraints"])
	}
	ac, _ = m["additional_claims"].(map[string]any)
	if len(ac) != 1 || ac["scope"] == nil {
		t.Errorf("PUT additional_claims = %v, want only scope", m["additional_claims"])
	}
	fe = m["metadata"].(map[string]any)["federation_entity"].(map[string]any)
	if fe == nil || fe["federation_fetch_endpoint"] != "https://sub.example.org/fetch" {
		t.Errorf("PUT metadata.fetch_endpoint wrong: %v", m["metadata"])
	}
	jwks, _ := m["jwks"].(map[string]any)
	if jwks == nil {
		t.Errorf("PUT jwks must be present, got %v", m["jwks"])
	}
}
