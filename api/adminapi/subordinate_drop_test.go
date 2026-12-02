package adminapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestV2DropsGranularRoutes verifies iteration-4d: the granular per-piece
// routes the v2 spec omits are absent on the v2 mount (404) while v1 keeps
// them, and the v2 aggregate config surfaces (and per-sub jwks PUT) remain.
func TestV2DropsGranularRoutes(t *testing.T) {
	t.Parallel()
	app := setupV1V2App(t)
	subID := createTestSubordinate(t, app, "https://drop.example.org")
	id := fmt.Sprintf("%d", subID)

	// Removed on v2 → not served as their intended resource. Most fall
	// through to 404; GET /{id}/jwks is 405 (the path exists for PUT/POST).
	for _, path := range []string{
		"/api/admin/v2/entity-configuration/lifetime",
		"/api/admin/v2/entity-configuration/metadata",
		"/api/admin/v2/entity-configuration/additional-claims",
		"/api/admin/v2/entity-configuration/additional-claims/1",
		"/api/admin/v2/subordinates/lifetime",
		"/api/admin/v2/subordinates/constraints",
		"/api/admin/v2/subordinates/metadata-policy",
		"/api/admin/v2/subordinates/additional-claims",
		"/api/admin/v2/subordinates/" + id + "/additional-claims",
		"/api/admin/v2/subordinates/" + id + "/jwks",
	} {
		resp, body := doRequest(t, app, httptest.NewRequest("GET", path, nil))
		if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("v2 GET %s = %d (want 404/405), body %s", path, resp.StatusCode, body)
		}
	}

	// v1 keeps them (general sub routes register with a trailing slash).
	for _, path := range []string{
		"/api/v1/admin/entity-configuration/lifetime",
		"/api/v1/admin/entity-configuration/metadata",
		"/api/v1/admin/entity-configuration/additional-claims",
		"/api/v1/admin/subordinates/lifetime",
		"/api/v1/admin/subordinates/metadata-policies/",
		"/api/v1/admin/subordinates/additional-claims/",
		"/api/v1/admin/subordinates/" + id + "/additional-claims/",
		"/api/v1/admin/subordinates/" + id + "/jwks/",
	} {
		resp, body := doRequest(t, app, httptest.NewRequest("GET", path, nil))
		if resp.StatusCode == http.StatusNotFound {
			t.Errorf("v1 GET %s must not be dropped (404); body %s", path, body)
		}
	}

	// v2 aggregate surfaces remain.
	for _, path := range []string{
		"/api/admin/v2/entity-configuration/config",
		"/api/admin/v2/subordinates/config",
	} {
		resp, _ := doRequest(t, app, httptest.NewRequest("GET", path, nil))
		if resp.StatusCode != http.StatusOK {
			t.Errorf("v2 GET %s must remain (aggregate), status %d", path, resp.StatusCode)
		}
	}

	// v2 keeps the per-sub jwks PUT.
	req := httptest.NewRequest("PUT", "/api/admin/v2/subordinates/"+id+"/jwks",
		strings.NewReader(`{"keys":[{"kty":"RSA","kid":"k","n":"0vx7agoebGcQSuuPiLJXZptN9nndrQmbXEps2aiAFbWhM78LhWx4cbbfAAtVT86zwu1RK7aPFFxuhDR1L6tSoc_BJECPebWKRXjBZCiFV4n3oknjhMstn64tZ_2W-5JsGY4Hc5n9yBXArwl93lqt7_RN5w6Cf0h4QyQ5v-65YGjQR0_FDW2QvzqY368QQMicAtaSqzs8KJZgnYb9c7d0zgdAZHzu6qMQvRL5hajrn1n91CbOpbISD08qNLyrdkt-bFTWhAI4vMQFh6WeZu0fM4lFd2NcRwr3XPksINHaQ-G_xBniIqbw0Ls1jF44-csFCur-kEgU8awapJzKnqDKgw","e":"AQAB"}]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, body := doRequest(t, app, req)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("v2 per-sub jwks PUT = %d (want 200), body %s", resp.StatusCode, body)
	}
}
