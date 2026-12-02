package adminapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"
	"gorm.io/datatypes"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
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

// countingKV wraps a KV store, counting write attempts and optionally failing a
// given write, so tests can prove that all writes happen inside a single
// transaction invocation.
type countingKV struct {
	model.KeyValueStore
	writes int
	failAt int // 1-based write number to fail; 0 = never fail
}

func (c *countingKV) recordWrite(fn func() error) error {
	c.writes++
	if c.failAt > 0 && c.writes >= c.failAt {
		return errors.New("kv: injected write failure")
	}
	return fn()
}

func (c *countingKV) Set(scope, key string, value datatypes.JSON) error {
	return c.recordWrite(func() error { return c.KeyValueStore.Set(scope, key, value) })
}

func (c *countingKV) SetAny(scope, key string, v any) error {
	return c.recordWrite(func() error { return c.KeyValueStore.SetAny(scope, key, v) })
}

func (c *countingKV) Delete(scope, key string) error {
	return c.recordWrite(func() error { return c.KeyValueStore.Delete(scope, key) })
}

// setupSubordinateConfigTxApp mounts only the /subordinates/config aggregate on
// a fresh app wired to the given KV store and Transaction function, following
// the keys_test.go mock-Transaction pattern.
func setupSubordinateConfigTxApp(t *testing.T, kv model.KeyValueStore, txFn func(fn model.TransactionFunc) error) *fiber.App {
	t.Helper()
	app := fiber.New()
	registerSubordinateConfig(app, &model.Backends{KV: kv, Transaction: txFn})
	return app
}

// TestSubordinateConfigWriteIsTransactional proves the aggregate write funnels
// all four config pieces (lifetime, constraints, metadata policy, additional
// claims) through exactly one InTransaction invocation, and that GET
// round-trips the written values.
func TestSubordinateConfigWriteIsTransactional(t *testing.T) {
	store := newTestStorage(t)
	kv := &countingKV{KeyValueStore: store.KeyValue()}
	txCalls := 0
	app := setupSubordinateConfigTxApp(t, kv, func(fn model.TransactionFunc) error {
		txCalls++
		return fn(&model.Backends{KV: kv})
	})

	body := `{"lifetime":1200,"additional_claims":{"org_name":"ACME"},"crit":["org_name"],"constraints":{"max_path_length":2},"metadata_policy":{"openid_provider":{"sub":{"value":"abc"}}}}`
	req := httptest.NewRequest("PUT", "/subordinates/config", strings.NewReader(body))
	req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)

	if txCalls != 1 {
		t.Errorf("transaction invocations = %d, want exactly 1", txCalls)
	}
	if kv.writes != 4 {
		t.Errorf("kv writes = %d, want exactly 4 (lifetime, constraints, metadata policy, additional claims) inside the single transaction", kv.writes)
	}

	// Round-trip: GET reads back what PUT wrote.
	resp, respBody = doRequest(t, app, httptest.NewRequest("GET", "/subordinates/config", nil))
	requireStatus(t, resp, respBody, http.StatusOK)
	var got subordinateConfig
	if err := json.Unmarshal(respBody, &got); err != nil {
		t.Fatalf("parse GET: %v", err)
	}
	if got.Lifetime != 1200 || got.AdditionalClaims["org_name"] != "ACME" {
		t.Errorf("GET did not round-trip the PUT: %+v", got)
	}
}

// TestSubordinateConfigWriteFailsInsideSingleTransaction proves a failing KV
// write surfaces as a server error from the one attempted transaction.
func TestSubordinateConfigWriteFailsInsideSingleTransaction(t *testing.T) {
	store := newTestStorage(t)
	kv := &countingKV{KeyValueStore: store.KeyValue(), failAt: 3}
	txCalls := 0
	app := setupSubordinateConfigTxApp(t, kv, func(fn model.TransactionFunc) error {
		txCalls++
		return fn(&model.Backends{KV: kv})
	})

	body := `{"lifetime":1200,"additional_claims":{"org_name":"ACME"},"crit":["org_name"],"constraints":{"max_path_length":2},"metadata_policy":{"openid_provider":{"sub":{"value":"abc"}}}}`
	req := httptest.NewRequest("PUT", "/subordinates/config", strings.NewReader(body))
	req.Header.Set("Content-Type", fiber.MIMEApplicationJSON)
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusInternalServerError)

	if txCalls != 1 {
		t.Errorf("transaction invocations = %d, want exactly 1 (single attempted transaction)", txCalls)
	}
	if kv.writes != 3 {
		t.Errorf("kv writes = %d, want 3 before the injected 3rd-write failure", kv.writes)
	}
}
