package adminapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// TestDeriveAudit verifies the mechanical route-template -> type/resource
// derivation used by the audit capture middleware.
func TestDeriveAudit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                       string
		route, method              string
		params                     map[string]string
		wantType, wantResourceType string
		wantResourceID             string
	}{
		{"create subordinate", "/api/v1/admin/subordinates", "POST", nil,
			"created", "subordinate", ""},
		{"nested status replace", "/api/v1/admin/subordinates/:subordinateID/status", "PUT", map[string]string{"subordinateID": "42"},
			"subordinate_status_replaced", "subordinate", "42"},
		{"patch metadata", "/api/admin/v2/subordinates/:subordinateID/metadata/:entityType", "PATCH", map[string]string{"subordinateID": "7", "entityType": "openid_credential_issuer"},
			"subordinate_metadata_updated", "subordinate", "7"},
		{"delete trust anchor", "/api/v2/admin/trust-anchors/:id", "DELETE", map[string]string{"id": "9"},
			"deleted", "trust_anchor", "9"},
		{"replace key", "/api/v2/admin/keys/:kid", "PUT", map[string]string{"kid": "abc"},
			"replaced", "key", "abc"},
		{"grant trust mark", "/api/v2/admin/trust-marks/:id/grant", "POST", map[string]string{"id": "3"},
			"trust_mark_grant_created", "trust_mark", "3"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// deriveAudit returns (resource_type, event type, resource_id).
			gotRT, gotType, gotID := deriveAudit(tc.route, tc.method, func(k string) string {
				if v, ok := tc.params[k]; ok {
					return v
				}
				return ""
			})
			if gotType != tc.wantType {
				t.Errorf("type = %q, want %q", gotType, tc.wantType)
			}
			if gotRT != tc.wantResourceType {
				t.Errorf("resource_type = %q, want %q", gotRT, tc.wantResourceType)
			}
			if gotID != tc.wantResourceID {
				t.Errorf("resource_id = %q, want %q", gotID, tc.wantResourceID)
			}
		})
	}
}

// auditE2EApp mounts the audit capture middleware + a few mutation routes and
// the audit log GET endpoint, backed by a real in-memory storage.
func auditE2EApp(t *testing.T) (*fiber.App, testBackends) {
	t.Helper()
	store, err := storage.NewStorage(storage.Config{Driver: storage.DriverSQLite, DSN: fmt.Sprintf("file:audit-%s?mode=memory&cache=shared", t.Name())})
	if err != nil {
		t.Fatalf("create storage: %v", err)
	}
	backends := model.Backends{
		Subordinates: store.SubordinateStorage(),
		AuditLog:     store.AuditLogStorage(),
	}
	app := fiber.New()
	app.Use(actorMiddleware(ActorConfig{}))
	app.Use(auditMiddleware(backends.AuditLog))
	app.Use(auditMessageMiddleware())

	app.Post("/subordinates", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusCreated)
	})
	app.Get("/subordinates/:subordinateID", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})
	app.Put("/subordinates/:subordinateID/status", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusNoContent)
	})
	app.Put("/keys/:kid", func(c fiber.Ctx) error {
		// A failed (conflict) mutation: HTTP 409.
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "exists"})
	})
	app.Patch("/subordinates/:subordinateID", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"error": "conflict"})
	})
	app.Delete("/trust-anchors/:id", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusNoContent)
	})

	registerAuditLog(app, "/auditlog", backends.AuditLog)

	return app, testBackends{Backends: backends, db: store.DB()}
}

// TestAuditLogCaptureAndQuery exercises capture + GET /auditlog end to end.
func TestAuditLogCaptureAndQuery(t *testing.T) {
	t.Parallel()
	app, _ := auditE2EApp(t)

	// A read (GET) must return 200 and NOT be captured.
	if resp, _ := doRequest(t, app, httptest.NewRequest("GET", "/subordinates/1", http.NoBody)); resp.StatusCode != http.StatusOK {
		t.Fatalf("read status = %d", resp.StatusCode)
	}
	body := doAuditLog(t, app, "")
	var got auditListResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse initial empty log: %v\n%s", err, body)
	}
	if got.Pagination.Total != 0 {
		t.Fatalf("read request was captured: total = %d, want 0", got.Pagination.Total)
	}

	// Mutations: one success per type, one failed (409) and one rejected (400).
	send := func(method, path, msg string) *http.Response {
		req := httptest.NewRequest(method, path, http.NoBody)
		if msg != "" {
			req.Header.Set(auditMessageHeader, msg)
		}
		resp, _ := doRequest(t, app, req)
		return resp
	}
	if r := send("POST", "/subordinates", "create it"); r.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d", r.StatusCode)
	}
	if r := send("PUT", "/subordinates/42/status", ""); r.StatusCode != http.StatusNoContent {
		t.Fatalf("status status = %d", r.StatusCode)
	}
	// PATCH returns 200 with a body; outcome is still success (< 400).
	if r := send("PATCH", "/subordinates/42", ""); r.StatusCode != http.StatusOK {
		t.Fatalf("patch status = %d", r.StatusCode)
	}
	if r := send("DELETE", "/trust-anchors/9", "remove ta"); r.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d", r.StatusCode)
	}

	// GET /auditlog: 4 entries, newest first.
	got = auditListResponse{}
	body = doAuditLog(t, app, "")
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse auditlog: %v\n%s", err, body)
	}
	if got.Pagination.Total != 4 {
		t.Errorf("total = %d, want 4 (%s)", got.Pagination.Total, body)
	}
	if len(got.Events) != 4 {
		t.Fatalf("events = %d, want 4", len(got.Events))
	}
	byType := map[string]model.AdminEvent{}
	for _, e := range got.Events {
		byType[e.Type] = e
	}
	if e := byType["created"]; e.ResourceType != "subordinate" || e.Message != "create it" {
		t.Errorf("created entry wrong: %+v", e)
	}
	if e := byType["subordinate_status_replaced"]; e.ResourceID != "42" || e.Outcome != model.OutcomeSuccess {
		t.Errorf("status entry wrong: %+v", e)
	}
	if e := byType["deleted"]; e.ResourceType != "trust_anchor" || e.ResourceID != "9" {
		t.Errorf("delete entry wrong: %+v", e)
	}

	// Filter by resource_type.
	body = doAuditLog(t, app, "?resource_type=trust_anchor")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse filtered: %v", err)
	}
	if got.Pagination.Total != 1 || len(got.Events) != 1 {
		t.Errorf("resource_type=trust_anchor total=%d events=%d, want 1/1", got.Pagination.Total, len(got.Events))
	}

	// Filter by type=created.
	body = doAuditLog(t, app, "?type=created")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse type filter: %v", err)
	}
	if got.Pagination.Total != 1 || got.Events[0].Message != "create it" {
		t.Errorf("type=created filter wrong: %+v", got)
	}

	// Timestamp bounds (int64 pointers): a since/until range covering no entry
	// yields an empty result; the filtered total still matches.
	body = doAuditLog(t, app, "?since=99999999999")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse since filter: %v", err)
	}
	if got.Pagination.Total != 0 || len(got.Events) != 0 {
		t.Errorf("since=far-future total=%d events=%d, want 0/0", got.Pagination.Total, len(got.Events))
	}
	body = doAuditLog(t, app, "?until=1")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse until filter: %v", err)
	}
	if got.Pagination.Total != 0 {
		t.Errorf("until=1 total=%d, want 0", got.Pagination.Total)
	}

	// Invalid limit -> bad request.
	if r, body := doRequest(t, app, httptest.NewRequest("GET", "/auditlog?limit=abc", http.NoBody)); r.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid limit status = %d, body=%s", r.StatusCode, body)
	}
	// Invalid offset -> bad request.
	if r, body := doRequest(t, app, httptest.NewRequest("GET", "/auditlog?offset=NaN", http.NoBody)); r.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid offset status = %d, body=%s", r.StatusCode, body)
	}
}

// TestAuditLogErrorOutcome verifies failed attempts (HTTP >= 400), including a
// request rejected for an over-length X-Audit-Message, are recorded with
// outcome=error and never fail the underlying request.
func TestAuditLogErrorOutcome(t *testing.T) {
	t.Parallel()
	app, _ := auditE2EApp(t)

	// A 409 conflict mutation.
	if resp, _ := doRequest(t, app, httptest.NewRequest("PUT", "/keys/k1", http.NoBody)); resp.StatusCode != http.StatusConflict {
		t.Fatalf("conflict status = %d", resp.StatusCode)
	}
	// An over-length X-Audit-Message is rejected with 400 by the audit-message
	// middleware, and that failed mutating attempt is itself audited (the
	// audit middleware wraps the length check). The request still fails with
	// 400 — auditing never masks it.
	tooLong := strings.Repeat("x", maxAuditMessageLength+1)
	req := httptest.NewRequest("PUT", "/keys/k2", http.NoBody)
	req.Header.Set(auditMessageHeader, tooLong)
	if resp, _ := doRequest(t, app, req); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("over-length status = %d, want 400", resp.StatusCode)
	}

	body := doAuditLog(t, app, "?outcome=error")
	var got auditListResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.Pagination.Total != 2 {
		t.Errorf("error entries = %d, want 2 (%s)", got.Pagination.Total, body)
	}
	byResource := map[string]model.AdminEvent{}
	for _, e := range got.Events {
		byResource[e.ResourceID] = e
	}
	if e := byResource["k1"]; e.Outcome != model.OutcomeError || e.Type != "replaced" || e.ResourceType != "key" {
		t.Errorf("k1 entry wrong: %+v", e)
	}
	if e := byResource["k2"]; e.Outcome != model.OutcomeError {
		t.Errorf("k2 (over-length audit message) entry must be outcome=error: %+v", e)
	}

	// Successful mutations are NOT in the error set.
	body = doAuditLog(t, app, "?outcome=success")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse success: %v", err)
	}
	if got.Pagination.Total != 0 {
		t.Errorf("success entries = %d, want 0 (fresh app, only errors sent)", got.Pagination.Total)
	}
}

type auditListResponse struct {
	Events     []model.AdminEvent `json:"events"`
	Pagination struct {
		Total  int64 `json:"total"`
		Limit  int   `json:"limit"`
		Offset int   `json:"offset"`
	} `json:"pagination"`
}

func doAuditLog(t *testing.T, app *fiber.App, query string) []byte {
	t.Helper()
	q := ""
	if query != "" {
		q = "?" + strings.TrimPrefix(query, "?")
	}
	resp, body := doRequest(t, app, httptest.NewRequest("GET", "/auditlog"+q, http.NoBody))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auditlog%s status = %d: %s", q, resp.StatusCode, body)
	}
	return body
}
