package adminapi

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// TestV1ExcludesV2OnlySurfaces locks the final-cleanup v1 exclusion: the v2
// aggregate/feature routes (entity-configuration/config, subordinates/config,
// enroll-check, trust-marks/instances) are NOT mounted on v1 (404), while v2
// serves them. v1 keeps only its documented 0.1.0 surface.
func TestV1ExcludesV2OnlySurfaces(t *testing.T) {
	t.Parallel()
	app := setupV1V2App(t)
	subID := strconv.FormatUint(uint64(createTestSubordinate(t, app, "https://v1excl.example.org")), 10)

	// v1 must not serve the v2-only surfaces.
	for _, path := range []string{
		"/api/v1/admin/entity-configuration/config",
		"/api/v1/admin/subordinates/config",
		"/api/v1/admin/trust-marks/instances",
		"/api/v1/admin/subordinates/" + subID + "/enroll-check",
	} {
		method := http.MethodGet
		if path == "/api/v1/admin/subordinates/"+subID+"/enroll-check" {
			method = http.MethodPost
		}
		resp, body := doRequest(t, app, httptest.NewRequest(method, path, nil))
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("v1 %s %s = %d (want 404), body %s", method, path, resp.StatusCode, body)
		}
	}

	// v2 serves them.
	for _, path := range []string{
		"/api/admin/v2/entity-configuration/config",
		"/api/admin/v2/subordinates/config",
		"/api/admin/v2/trust-marks/instances",
	} {
		resp, body := doRequest(t, app, httptest.NewRequest(http.MethodGet, path, nil))
		if resp.StatusCode != http.StatusOK {
			t.Errorf("v2 GET %s = %d (want 200), body %s", path, resp.StatusCode, body)
		}
	}
}
