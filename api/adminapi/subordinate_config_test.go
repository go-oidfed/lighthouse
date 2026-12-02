package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage"
)

// TestSubordinateConfigAggregate exercises the v2 /subordinates/config
// aggregate: GET assembles the per-piece settings, PUT replaces holistically
// (round-tripping with the granular general routes), PATCH merge-updates, and
// DELETE resets to defaults.
func TestSubordinateConfigAggregate(t *testing.T) {
	t.Parallel()
	app := setupV1V2App(t)
	base := "/api/admin/v2/subordinates/config"

	// Fresh: defaults.
	resp, body := doRequest(t, app, httptest.NewRequest("GET", base, nil))
	requireStatus(t, resp, body, http.StatusOK)
	var got subordinateConfig
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse GET: %v", err)
	}
	if want := int64(storage.DefaultSubordinateStatementLifetime.Seconds()); got.Lifetime != want {
		t.Errorf("default lifetime = %d, want %d", got.Lifetime, want)
	}
	if len(got.AdditionalClaims) != 0 || len(got.Crit) != 0 || got.Constraints != nil || got.MetadataPolicy.OpenIDProvider != nil || len(got.MetadataPolicy.Extra) != 0 {
		t.Errorf("default config must be empty besides lifetime: %+v", got)
	}

	// PUT: full replacement.
	putBody := `{"lifetime":1200,"additional_claims":{"org_name":"ACME","scope":["openid","email"]},"crit":["org_name"],"constraints":{"max_path_length":2,"allowed_entity_types":["openid_provider"]},"metadata_policy":{"openid_provider":{"sub":{"value":"abc"}}}}`
	req := httptest.NewRequest("PUT", base, strings.NewReader(putBody))
	req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
	resp, body = doRequest(t, app, req)
	requireStatus(t, resp, body, http.StatusOK)
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse PUT: %v", err)
	}
	if got.Lifetime != 1200 {
		t.Errorf("PUT lifetime = %d, want 1200", got.Lifetime)
	}
	if got.AdditionalClaims["org_name"] != "ACME" {
		t.Errorf("PUT additional_claims.org_name = %v", got.AdditionalClaims["org_name"])
	}
	if len(got.Crit) != 1 || got.Crit[0] != "org_name" {
		t.Errorf("PUT crit = %v, want [org_name]", got.Crit)
	}
	if got.Constraints == nil || got.Constraints.MaxPathLength == nil || *got.Constraints.MaxPathLength != 2 {
		t.Errorf("PUT constraints = %+v, want max_path_length 2", got.Constraints)
	}
	if got.MetadataPolicy.OpenIDProvider == nil {
		t.Errorf("PUT metadata_policy.openid_provider must be set")
	}

	// Round-trip with the granular general routes (same KV storage).
	resp, body = doRequest(t, app, httptest.NewRequest("GET", "/api/v1/admin/subordinates/lifetime", nil))
	requireStatus(t, resp, body, http.StatusOK)
	if string(body) != "1200" {
		t.Errorf("granular lifetime = %s, want 1200", body)
	}
	resp, body = doRequest(t, app, httptest.NewRequest("GET", "/api/v1/admin/subordinates/additional-claims", nil))
	requireStatus(t, resp, body, http.StatusOK)
	var rows []generalAdditionalClaim
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatalf("parse granular additional-claims: %v", err)
	}
	if len(rows) != 2 {
		t.Errorf("granular additional-claims count = %d, want 2", len(rows))
	}
	resp, body = doRequest(t, app, httptest.NewRequest("GET", "/api/v1/admin/subordinates/constraints", nil))
	requireStatus(t, resp, body, http.StatusOK)
	var cs oidfed.ConstraintSpecification
	if err := json.Unmarshal(body, &cs); err != nil {
		t.Fatalf("parse granular constraints: %v", err)
	}
	if cs.MaxPathLength == nil || *cs.MaxPathLength != 2 {
		t.Errorf("granular constraints max_path_length = %+v, want 2", cs.MaxPathLength)
	}

	// PATCH: merge metadata_policy (add claim), keep lifetime.
	patchBody := `{"metadata_policy":{"openid_provider":{"display_name":{"value":"ACME Inc"}}}}`
	req = httptest.NewRequest("PATCH", base, strings.NewReader(patchBody))
	req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
	resp, body = doRequest(t, app, req)
	requireStatus(t, resp, body, http.StatusOK)
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse PATCH: %v", err)
	}
	op := got.MetadataPolicy.OpenIDProvider
	if _, ok := op["sub"]; !ok {
		t.Errorf("PATCH metadata_policy lost sub (must merge), got %s", body)
	}
	if _, ok := op["display_name"]; !ok {
		t.Errorf("PATCH metadata_policy missing display_name")
	}
	if got.Lifetime != 1200 {
		t.Errorf("PATCH lifetime = %d, want 1200 (unchanged)", got.Lifetime)
	}

	// DELETE: reset to defaults (fresh var: json.Unmarshal("{}") into a reused
	// populated map does not clear it).
	resp, body = doRequest(t, app, httptest.NewRequest("DELETE", base, nil))
	requireStatus(t, resp, body, http.StatusNoContent)
	resp, body = doRequest(t, app, httptest.NewRequest("GET", base, nil))
	requireStatus(t, resp, body, http.StatusOK)
	var gotAfter subordinateConfig
	if err := json.Unmarshal(body, &gotAfter); err != nil {
		t.Fatalf("parse GET after delete: %v", err)
	}
	if want := int64(storage.DefaultSubordinateStatementLifetime.Seconds()); gotAfter.Lifetime != want {
		t.Errorf("post-delete lifetime = %d, want %d", gotAfter.Lifetime, want)
	}
	if len(gotAfter.AdditionalClaims) != 0 || gotAfter.Constraints != nil || gotAfter.MetadataPolicy.OpenIDProvider != nil || len(gotAfter.MetadataPolicy.Extra) != 0 {
		t.Errorf("post-delete config must be defaults: %+v", gotAfter)
	}
}
