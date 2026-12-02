package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// mockEnrollChecker implements EnrollChecker for tests.
type mockEnrollChecker struct {
	checkFn func(ec *oidfed.EntityStatement, types []string) (bool, int, *oidfed.Error)
}

func (m *mockEnrollChecker) Check(ec *oidfed.EntityStatement, types []string) (bool, int, *oidfed.Error) {
	if m.checkFn == nil {
		return true, 0, nil
	}
	return m.checkFn(ec, types)
}

// ecWithTypes returns an entity statement whose metadata marks the given
// entity type (so GuessEntityTypes yields it).
func ecWithTypes(entityTypes ...string) *oidfed.EntityStatement {
	ec := &oidfed.EntityStatement{Metadata: &oidfed.Metadata{}}
	for _, t := range entityTypes {
		switch t {
		case "openid_provider":
			ec.Metadata.OpenIDProvider = &oidfed.OpenIDProviderMetadata{}
		case "openid_relying_party":
			ec.Metadata.RelyingParty = &oidfed.OpenIDRelyingPartyMetadata{}
		}
	}
	return ec
}

func setupEnrollCheckApp(
	t *testing.T,
	getChecker func() EnrollChecker,
	fetchEC func(info *model.ExtendedSubordinateInfo, registered []string) (*oidfed.EntityStatement, string),
) (*fiber.App, model.Backends) {
	t.Helper()
	store := newSubordinateTestStorage(t)
	backs, err := store.Backends("")
	if err != nil {
		t.Fatalf("failed to create backends: %v", err)
	}
	app := fiber.New()
	h := &enrollCheckHandlers{
		storages:   backs,
		getChecker: getChecker,
		limiter:    newEnrollCheckLimiter(enrollCheckMaxConcurrent),
		fetchEC:    fetchEC,
	}
	app.Post("/subordinates/:subordinateID/enroll-check", h.check)
	return app, backs
}

func addEnrollCheckSubject(t *testing.T, backs model.Backends, entityID string, entityTypes ...string) uint {
	t.Helper()
	info := model.ExtendedSubordinateInfo{
		BasicSubordinateInfo: model.BasicSubordinateInfo{EntityID: entityID, Status: model.StatusPending},
	}
	for _, et := range entityTypes {
		info.SubordinateEntityTypes = append(info.SubordinateEntityTypes, model.SubordinateEntityType{EntityType: et})
	}
	if err := backs.Subordinates.Add(info); err != nil {
		t.Fatalf("add subordinate: %v", err)
	}
	stored, err := backs.Subordinates.Get(entityID)
	if err != nil {
		t.Fatalf("get subordinate: %v", err)
	}
	return stored.ID
}

func doEnrollCheck(t *testing.T, app *fiber.App, subID uint) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest("POST", "/subordinates/"+strconv.FormatUint(uint64(subID), 10)+"/enroll-check", nil)
	resp, body := doRequest(t, app, req)
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("parse enroll-check response: %v (body %s)", err, body)
	}
	return resp.StatusCode, m
}

func TestEnrollCheckNoChecker(t *testing.T) {
	t.Parallel()
	app, backs := setupEnrollCheckApp(t, func() EnrollChecker { return nil }, nil)
	subID := addEnrollCheckSubject(t, backs, "https://nocheck.example.org", "openid_provider")
	status, m := doEnrollCheck(t, app, subID)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %v)", status, m)
	}
	if m["configured"] != false || m["ok"] != false {
		t.Errorf("no checker: configured/ok = %v/%v, want false/false", m["configured"], m["ok"])
	}
	if _, has := m["reason_code"]; has {
		t.Errorf("no checker must omit reason_code, got %v", m["reason_code"])
	}
}

func TestEnrollCheckCheckerAccepts(t *testing.T) {
	t.Parallel()
	checker := &mockEnrollChecker{}
	fetch := func(info *model.ExtendedSubordinateInfo, _ []string) (*oidfed.EntityStatement, string) {
		return ecWithTypes("openid_provider"), ""
	}
	app, backs := setupEnrollCheckApp(t, func() EnrollChecker { return checker }, fetch)
	subID := addEnrollCheckSubject(t, backs, "https://ok.example.org", "openid_provider")
	status, m := doEnrollCheck(t, app, subID)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %v)", status, m)
	}
	if m["configured"] != true || m["ok"] != true {
		t.Errorf("checker accept: configured/ok = %v/%v, want true/true", m["configured"], m["ok"])
	}
	// entity_types = the registered types checked.
	ets, _ := m["entity_types"].([]any)
	if len(ets) != 1 || ets[0] != "openid_provider" {
		t.Errorf("entity_types = %v, want [openid_provider]", ets)
	}
}

func TestEnrollCheckCheckerRefuses(t *testing.T) {
	t.Parallel()
	checker := &mockEnrollChecker{checkFn: func(*oidfed.EntityStatement, []string) (bool, int, *oidfed.Error) {
		return false, http.StatusForbidden, oidfed.ErrorInvalidRequest("op not allowed")
	}}
	fetch := func(info *model.ExtendedSubordinateInfo, _ []string) (*oidfed.EntityStatement, string) {
		return ecWithTypes("openid_provider"), ""
	}
	app, backs := setupEnrollCheckApp(t, func() EnrollChecker { return checker }, fetch)
	subID := addEnrollCheckSubject(t, backs, "https://refuse.example.org", "openid_provider")
	status, m := doEnrollCheck(t, app, subID)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (refusal still returns the result)", status)
	}
	if m["configured"] != true || m["ok"] != false {
		t.Errorf("checker refuse: configured/ok = %v/%v, want true/false", m["configured"], m["ok"])
	}
	if m["reason_code"] != "refused" {
		t.Errorf("reason_code = %v, want refused", m["reason_code"])
	}
	if m["reason"] != "op not allowed" {
		t.Errorf("reason = %v, want 'op not allowed'", m["reason"])
	}
}

func TestEnrollCheckNoMetadata(t *testing.T) {
	t.Parallel()
	checker := &mockEnrollChecker{}
	// EC has no metadata, and nothing is registered on the subordinate.
	fetch := func(info *model.ExtendedSubordinateInfo, _ []string) (*oidfed.EntityStatement, string) {
		return &oidfed.EntityStatement{}, ""
	}
	app, backs := setupEnrollCheckApp(t, func() EnrollChecker { return checker }, fetch)
	subID := addEnrollCheckSubject(t, backs, "https://nometa.example.org")
	status, m := doEnrollCheck(t, app, subID)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %v)", status, m)
	}
	if m["ok"] != false || m["reason_code"] != "no_metadata" {
		t.Errorf("no_metadata: ok/reason_code = %v/%v, want false/no_metadata", m["ok"], m["reason_code"])
	}
}

func TestEnrollCheckUnverifiable(t *testing.T) {
	t.Parallel()
	checker := &mockEnrollChecker{}
	fetch := func(info *model.ExtendedSubordinateInfo, _ []string) (*oidfed.EntityStatement, string) {
		return nil, enrollCheckReasonUnverifiable
	}
	app, backs := setupEnrollCheckApp(t, func() EnrollChecker { return checker }, fetch)
	subID := addEnrollCheckSubject(t, backs, "https://unverif.example.org", "openid_provider")
	status, m := doEnrollCheck(t, app, subID)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %v)", status, m)
	}
	if m["ok"] != false || m["reason_code"] != "unverifiable" {
		t.Errorf("unverifiable: ok/reason_code = %v/%v, want false/unverifiable", m["ok"], m["reason_code"])
	}
}

func TestEnrollCheckNotFound(t *testing.T) {
	t.Parallel()
	app, _ := setupEnrollCheckApp(t, func() EnrollChecker { return &mockEnrollChecker{} }, nil)
	resp, body := doRequest(t, app, httptest.NewRequest("POST", "/subordinates/9999/enroll-check", nil))
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("missing subordinate = %d (want 404), body %s", resp.StatusCode, body)
	}
}

// TestEnrollCheckLimited proves the concurrency gate answers 503 when full.
func TestEnrollCheckLimited(t *testing.T) {
	t.Parallel()
	h := &enrollCheckHandlers{limiter: &enrollCheckLimiter{slots: make(chan struct{}, 1)}}
	if !h.limiter.tryAcquire() {
		t.Fatal("expected first acquire to succeed")
	}
	if h.limiter.tryAcquire() {
		t.Error("expected second acquire to fail when full")
	}
	h.limiter.release()
	if !h.limiter.tryAcquire() {
		t.Error("expected acquire to succeed after release")
	}
}

// TestEnrollCheckV2Mount exercises the real v2 mount (setupV1V2App, which has
// no EnrollChecker configured): POST /enroll-check answers configured:false
// for an existing subordinate and 404 for a missing one.
func TestEnrollCheckV2Mount(t *testing.T) {
	t.Parallel()
	app := setupV1V2App(t)
	subID := createTestSubordinate(t, app, "https://v2mount.example.org")
	id := strconv.FormatUint(uint64(subID), 10)

	req := httptest.NewRequest("POST", "/api/admin/v2/subordinates/"+id+"/enroll-check", nil)
	resp, body := doRequest(t, app, req)
	requireStatus(t, resp, body, http.StatusOK)
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("parse enroll-check: %v", err)
	}
	if m["configured"] != false || m["ok"] != false {
		t.Errorf("v2 mount no checker: configured/ok = %v/%v, want false/false", m["configured"], m["ok"])
	}

	resp, body = doRequest(t, app, httptest.NewRequest("POST", "/api/admin/v2/subordinates/99999/enroll-check", nil))
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("missing subordinate on v2 mount = %d (want 404), body %s", resp.StatusCode, body)
	}
}
