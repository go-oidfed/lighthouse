package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"gopkg.in/yaml.v3"
)

// setupV1V2App mounts both the v1 and v2 admin APIs on one fiber app sharing
// the same storages, mirroring the production dual mount in lighthouse.go
// (Register mounts both versions on the passed router).
func setupV1V2App(t *testing.T) *fiber.App {
	return setupV1V2AppWithController(t, mockLighthouseController{})
}

func setupV1V2AppWithController(t *testing.T, ctrl LighthouseController) *fiber.App {
	t.Helper()
	store := newSubordinateTestStorage(t)
	backends, err := store.Backends("")
	if err != nil {
		t.Fatalf("Failed to create backends: %v", err)
	}
	km := KeyManagement{
		APIManagedPKs: store.DBPublicKeyStorage("api-managed"),
	}
	if err := km.APIManagedPKs.Load(); err != nil {
		t.Fatalf("Failed to create public key table: %v", err)
	}
	app := fiber.New()
	if err := Register(app, "", backends, nil, km, ctrl, &Options{}); err != nil {
		t.Fatalf("failed to register admin API: %v", err)
	}
	return app
}

// setupAppVersions mounts the admin API for the given version modes
// (v1-only, v2-only, both, or an invalid list), mirroring
// Register's options.Versions handling.
func setupAppVersions(t *testing.T, versions ...VersionMode) *fiber.App {
	t.Helper()
	store := newSubordinateTestStorage(t)
	backends, err := store.Backends("")
	if err != nil {
		t.Fatalf("Failed to create backends: %v", err)
	}
	km := KeyManagement{
		APIManagedPKs: store.DBPublicKeyStorage("api-managed"),
	}
	if err := km.APIManagedPKs.Load(); err != nil {
		t.Fatalf("Failed to create public key table: %v", err)
	}
	app := fiber.New()
	if err := Register(app, "", backends, nil, km, mockLighthouseController{}, &Options{Versions: versions}); err != nil {
		t.Fatalf("failed to register admin API: %v", err)
	}
	return app
}

// TestRegisterVersionModes verifies Options.Versions selects which admin API
// versions are mounted: v1-only exposes v1 (with its subordinate history
// routes) but not v2/audit; v2-only exposes v2 (audit log + /info) but not v1;
// an empty list mounts both; a duplicate or invalid version fails registration.
func TestRegisterVersionModes(t *testing.T) {
	// v1-only: v1 routes present, v2 /info and audit log absent.
	app := setupAppVersions(t, VersionV1)
	if resp, _ := doRequest(
		t, app, httptest.NewRequest("GET", "/api/v1/admin/entity-configuration/authority-hints", nil),
	); resp.StatusCode != http.StatusOK {
		t.Errorf("v1-only: v1 list = %d, want 200", resp.StatusCode)
	}
	if resp, _ := doRequest(t, app, httptest.NewRequest("GET", "/api/v1/admin/auditlog", nil)); resp.StatusCode != http.StatusNotFound {
		t.Errorf("v1-only: GET /api/v1/admin/auditlog = %d, want 404 (v2-only)", resp.StatusCode)
	}
	if resp, _ := doRequest(t, app, httptest.NewRequest("GET", "/api/admin/v2/info", nil)); resp.StatusCode != http.StatusNotFound {
		t.Errorf("v1-only: GET /api/admin/v2/info = %d, want 404", resp.StatusCode)
	}

	// v2-only: v2 /info present, v1 routes absent.
	app = setupAppVersions(t, VersionV2)
	if resp, body := doRequest(t, app, httptest.NewRequest("GET", "/api/admin/v2/info", nil)); resp.StatusCode != http.StatusOK {
		t.Errorf("v2-only: /info = %d: %s", resp.StatusCode, body)
	}
	if resp, _ := doRequest(
		t, app, httptest.NewRequest("GET", "/api/v1/admin/entity-configuration/authority-hints", nil),
	); resp.StatusCode != http.StatusNotFound {
		t.Errorf("v2-only: v1 route = %d, want 404", resp.StatusCode)
	}
	if resp, _ := doRequest(t, app, httptest.NewRequest("GET", "/api/v1/admin/subordinates/1/history", nil)); resp.StatusCode != http.StatusNotFound {
		t.Errorf("v2-only: v1 history = %d, want 404", resp.StatusCode)
	}

	// both: both surfaces reachable (also the default empty list).
	for _, versions := range [][]VersionMode{nil, {VersionV1, VersionV2}} {
		app = setupAppVersions(t, versions...)
		if resp, _ := doRequest(
			t, app, httptest.NewRequest("GET", "/api/v1/admin/entity-configuration/authority-hints", nil),
		); resp.StatusCode != http.StatusOK {
			t.Errorf("both: v1 list = %d, want 200", resp.StatusCode)
		}
		if resp, body := doRequest(t, app, httptest.NewRequest("GET", "/api/admin/v2/info", nil)); resp.StatusCode != http.StatusOK {
			t.Errorf("both: /info = %d: %s", resp.StatusCode, body)
		}
	}

	// invalid mode fails registration with a clear error.
	store := newSubordinateTestStorage(t)
	backends, err := store.Backends("")
	if err != nil {
		t.Fatalf("Failed to create backends: %v", err)
	}
	km := KeyManagement{APIManagedPKs: store.DBPublicKeyStorage("api-managed")}
	if err := km.APIManagedPKs.Load(); err != nil {
		t.Fatalf("Failed to create public key table: %v", err)
	}
	err = Register(fiber.New(), "", backends, nil, km, mockLighthouseController{}, &Options{Versions: []VersionMode{"bogus"}})
	if err == nil {
		t.Fatal("registering with an invalid version must fail")
	}
	err = Register(fiber.New(), "", backends, nil, km, mockLighthouseController{}, &Options{Versions: []VersionMode{VersionV1, VersionV1}})
	if err == nil {
		t.Fatal("registering with a duplicate version must fail")
	}
}

// canIssueCtrl is a LighthouseController that reports whether the trust mark
// endpoint is enabled.
type canIssueCtrl struct {
	mockLighthouseController
	issue bool
}

func (c canIssueCtrl) CanIssueTrustMarks() bool { return c.issue }

// TestV2InfoReportsCapabilities verifies GET /api/admin/v2/info reports the
// v2 contract version, the software version, and the iteration-1 feature set:
// implemented and always-available features listed, unimplemented or
// unconfigured ones absent.
func TestV2InfoReportsCapabilities(t *testing.T) {
	app := setupV1V2App(t)

	resp, body := doRequest(t, app, httptest.NewRequest("GET", "/api/admin/v2/info", nil))
	requireStatus(t, resp, body, http.StatusOK)
	var info infoResponse
	if err := json.Unmarshal(body, &info); err != nil {
		t.Fatalf("failed to parse /info response: %v (body: %s)", err, fmtBody(body))
	}
	if info.APIVersion != apiVersionV2 {
		t.Errorf("api_version = %q, want %q", info.APIVersion, apiVersionV2)
	}
	if info.SoftwareVersion == "" {
		t.Error("software_version must not be empty")
	}
	for _, want := range []string{
		"authority_hints", "keys", "kms", "conditional_status", "subordinate_status", "entity_configuration", "subordinate_config", "enroll_check", "trust_mark_instances", "audit_log",
		"users", "auth:basic", "auth:session_tokens", "auth:service_tokens", "auth:actor_overwrite",
	} {
		if got := info.Features[want]; got != string(FeatureStateSupported) {
			t.Errorf("features[%q] = %q, want %q", want, got, string(FeatureStateSupported))
		}
	}
	// Not implemented on v2 → absent from the map (a client MUST treat an
	// absent feature as unsupported). auth:privileges is the Stage B
	// privileges model, designed but not yet implemented.
	for _, absent := range []string{
		"auth:privileges",
	} {
		if _, ok := info.Features[absent]; ok {
			t.Errorf("features must not contain %q (unsupported), got %v", absent, info.Features)
		}
	}
	// Implemented but not enabled for this instance → disabled. The mock has
	// no key management system and no trust mark endpoint.
	for _, dis := range []string{"kms_rotation", "trust_mark_issuance", "trust_mark_subjects"} {
		if got := info.Features[dis]; got != string(FeatureStateDisabled) {
			t.Errorf("features[%q] = %q, want %q", dis, got, string(FeatureStateDisabled))
		}
	}
}

// TestV2InfoTrustMarkIssuanceRequiresEnabledEndpoint verifies the issuance
// features report the instance's own capability — the trust mark endpoint is
// enabled — and are independent of any registered trust mark issuers.
func TestV2InfoTrustMarkIssuanceRequiresEnabledEndpoint(t *testing.T) {
	const withIssuance = true
	app := setupV1V2AppWithController(t, canIssueCtrl{issue: withIssuance})

	resp, body := doRequest(t, app, httptest.NewRequest("GET", "/api/admin/v2/info", nil))
	requireStatus(t, resp, body, http.StatusOK)
	var info infoResponse
	if err := json.Unmarshal(body, &info); err != nil {
		t.Fatalf("failed to parse /info response: %v (body: %s)", err, fmtBody(body))
	}
	for _, want := range []string{"trust_mark_issuance", "trust_mark_subjects"} {
		if got := info.Features[want]; got != string(FeatureStateSupported) {
			t.Errorf("features[%q] = %q, want %q when the trust mark endpoint is enabled", want, got, string(FeatureStateSupported))
		}
	}
}

// TestV2RenamedPathsServe verifies the v2 mount serves the renamed routes and
// the v2 spec, while the v1 mount keeps serving its own paths in the same app.
func TestV2RenamedPathsServe(t *testing.T) {
	app := setupV1V2App(t)

	// Renamed authority hints list route returns the v1 shape.
	resp, body := doRequest(t, app, httptest.NewRequest("GET", "/api/admin/v2/authorities", nil))
	requireStatus(t, resp, body, http.StatusOK)
	if got := strings.TrimSpace(string(body)); got != "[]" {
		t.Errorf("GET /api/admin/v2/authorities = %q, want []", got)
	}

	// The v2 mount serves the v2 spec at /openapi.yaml.
	resp, body = doRequest(t, app, httptest.NewRequest("GET", "/api/admin/v2/openapi.yaml", nil))
	requireStatus(t, resp, body, http.StatusOK)
	var doc map[string]any
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("failed to parse served v2 openapi.yaml: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	if _, ok := paths["/api/admin/v2/authorities"]; !ok {
		t.Error("served v2 spec must contain /api/admin/v2/authorities")
	}

	// v1 stays on its own paths in the same app.
	resp, body = doRequest(t, app, httptest.NewRequest("GET", "/api/v1/admin/entity-configuration/authority-hints", nil))
	requireStatus(t, resp, body, http.StatusOK)
	if got := strings.TrimSpace(string(body)); got != "[]" {
		t.Errorf("GET /api/v1/admin/entity-configuration/authority-hints = %q, want []", got)
	}
}
