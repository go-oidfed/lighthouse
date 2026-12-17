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
	// Handlers provide data_before/data_after via the request context; the
	// middleware reads them back. The status route below simulates a real
	// handler snapshotting the subordinate state.
	app.Use(auditMiddleware(backends.AuditLog))
	app.Use(auditMessageMiddleware())

	app.Post("/subordinates", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusCreated)
	})
	app.Get("/subordinates/:subordinateID", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})
	app.Put("/subordinates/:subordinateID/status", func(c fiber.Ctx) error {
		// A real handler snapshots the subordinate before/after the change:
		// the status mutation flips the effective state, so the after snapshot
		// differs from the before (otherwise the no-op drop would suppress it).
		if info, err := backends.Subordinates.GetByDBID(c.Params("subordinateID")); err == nil && info != nil {
			after := *info
			after.Status = model.StatusBlocked
			SetAuditDataBefore(c, info)
			SetAuditDataAfter(c, &after)
		}
		return c.SendStatus(http.StatusNoContent)
	})
	app.Put("/keys/:kid", func(c fiber.Ctx) error {
		// A failed (conflict) mutation: HTTP 409.
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "exists"})
	})
	// A non-subordinate mutation whose handler provides its own snapshots.
	app.Put("/trust-anchors/:id", func(c fiber.Ctx) error {
		SetAuditDataBefore(c, map[string]any{"entity_id": "https://ta.example.org"})
		SetAuditDataAfter(c, map[string]any{"entity_id": "https://ta.example.org", "enabled": true})
		return c.SendStatus(http.StatusNoContent)
	})
	// A subordinate mutation whose handler provides its own snapshot.
	app.Patch("/subordinates/:subordinateID", func(c fiber.Ctx) error {
		SetAuditDataBefore(c, map[string]any{"handler": "override"})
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

	// Repeated type matches entries of any given type, newest first.
	body = doAuditLog(t, app, "?type=created&type=subordinate_status_replaced")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse repeated type filter: %v", err)
	}
	if got.Pagination.Total != 2 || len(got.Events) != 2 {
		t.Fatalf("repeated type total=%d events=%d, want 2/2 (%s)", got.Pagination.Total, len(got.Events), body)
	}
	if got.Events[0].Type != "subordinate_status_replaced" || got.Events[1].Type != "created" {
		t.Errorf("repeated type entries not newest-first: %q then %q", got.Events[0].Type, got.Events[1].Type)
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

// TestAuditLogDataCapture verifies subordinate mutations capture the
// subordinate's state as data_before/data_after.
func TestAuditLogDataCapture(t *testing.T) {
	t.Parallel()
	app, backends := auditE2EApp(t)
	if err := backends.Subordinates.Add(
		model.ExtendedSubordinateInfo{
			BasicSubordinateInfo: model.BasicSubordinateInfo{
				EntityID: "https://audit-data.example.org",
				Status:   model.StatusActive,
			},
		},
	); err != nil {
		t.Fatalf("seed subordinate: %v", err)
	}
	saved, err := backends.Subordinates.Get("https://audit-data.example.org")
	if err != nil {
		t.Fatalf("get subordinate: %v", err)
	}

	if resp, _ := doRequest(
		t, app, httptest.NewRequest("PUT", fmt.Sprintf("/subordinates/%d/status", saved.ID), http.NoBody),
	); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status status = %d", resp.StatusCode)
	}

	body := doAuditLog(t, app, "?type=subordinate_status_replaced")
	var got auditListResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got.Events) != 1 {
		t.Fatalf("events = %d, want 1", len(got.Events))
	}
	e := got.Events[0]
	if e.ResourceID != fmt.Sprintf("%d", saved.ID) {
		t.Errorf("resource_id = %q, want %d", e.ResourceID, saved.ID)
	}
	if e.EntityID != "https://audit-data.example.org" {
		t.Errorf("entity_id = %q, want https://audit-data.example.org", e.EntityID)
	}
	if len(e.DataBefore) == 0 {
		t.Error("data_before must be captured")
	}
	var before map[string]any
	if err := json.Unmarshal(e.DataBefore, &before); err != nil {
		t.Fatalf("parse data_before: %v", err)
	}
	if before["entity_id"] != "https://audit-data.example.org" {
		t.Errorf("data_before.entity_id = %v", before["entity_id"])
	}
	if len(e.DataAfter) == 0 {
		t.Error("data_after must be captured")
	}

	// entity_id filter matches the snapshot-derived entity.
	body = doAuditLog(t, app, "?entity_id=https://audit-data.example.org")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse entity filter: %v", err)
	}
	if got.Pagination.Total != 1 || len(got.Events) != 1 || got.Events[0].EntityID != "https://audit-data.example.org" {
		t.Errorf("entity_id filter wrong: %+v", got)
	}
	// A non-matching entity returns nothing.
	body = doAuditLog(t, app, "?entity_id=https://other.example.org")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse non-matching entity filter: %v", err)
	}
	if got.Pagination.Total != 0 || len(got.Events) != 0 {
		t.Errorf("non-matching entity filter total=%d events=%d, want 0/0", got.Pagination.Total, len(got.Events))
	}
}

// TestAuditLogLimitCap verifies the audit log limit default (50) and the
// 10,000 cap on both the returned entries and the echoed pagination limit.
func TestAuditLogLimitCap(t *testing.T) {
	t.Parallel()
	app, backends := auditE2EApp(t)
	const seeded = 105
	for i := range seeded {
		if err := backends.AuditLog.Add(model.AdminEvent{
			Timestamp:    int64(1000 + i),
			Type:         model.EventTypeCreated,
			ResourceType: "subordinate",
			AuthMethod:   model.AuthMethodNone,
			Outcome:      model.OutcomeSuccess,
		}); err != nil {
			t.Fatalf("seed audit event %d: %v", i, err)
		}
	}

	body := doAuditLog(t, app, "?limit=105")
	var got auditListResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse limit=105: %v", err)
	}
	if got.Pagination.Limit != 105 || len(got.Events) != 105 {
		t.Errorf("limit=105 pagination.limit=%d events=%d, want 105/105", got.Pagination.Limit, len(got.Events))
	}

	body = doAuditLog(t, app, "?limit=100000")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse limit=100000: %v", err)
	}
	if got.Pagination.Limit != model.AuditLogMaxLimit {
		t.Errorf("limit=100000 pagination.limit=%d, want %d", got.Pagination.Limit, model.AuditLogMaxLimit)
	}
	if len(got.Events) != seeded {
		t.Errorf("limit=100000 events=%d, want %d", len(got.Events), seeded)
	}

	body = doAuditLog(t, app, "?limit=0")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse limit=0: %v", err)
	}
	if got.Pagination.Limit != model.AuditLogDefaultLimit || len(got.Events) != model.AuditLogDefaultLimit {
		t.Errorf(
			"limit=0 pagination.limit=%d events=%d, want %d/%d",
			got.Pagination.Limit, len(got.Events), model.AuditLogDefaultLimit, model.AuditLogDefaultLimit,
		)
	}
}

// TestAuditLogHandlerProvidedData verifies handlers provide data_before/
// data_after for any route type (here a trust anchor), and that a subordinate
// route's entry carries that handler's snapshot.
func TestAuditLogHandlerProvidedData(t *testing.T) {
	t.Parallel()
	app, backends := auditE2EApp(t)
	if err := backends.Subordinates.Add(
		model.ExtendedSubordinateInfo{
			BasicSubordinateInfo: model.BasicSubordinateInfo{
				EntityID: "https://audit-override.example.org",
				Status:   model.StatusActive,
			},
		},
	); err != nil {
		t.Fatalf("seed subordinate: %v", err)
	}
	saved, err := backends.Subordinates.Get("https://audit-override.example.org")
	if err != nil {
		t.Fatalf("get subordinate: %v", err)
	}

	// Non-subordinate route with handler-provided snapshots.
	if resp, _ := doRequest(
		t, app, httptest.NewRequest("PUT", "/trust-anchors/9", http.NoBody),
	); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("ta put status = %d", resp.StatusCode)
	}
	// Subordinate route whose handler provides its own snapshot.
	if resp, _ := doRequest(
		t, app, httptest.NewRequest("PATCH", fmt.Sprintf("/subordinates/%d", saved.ID), http.NoBody),
	); resp.StatusCode != http.StatusOK {
		t.Fatalf("sub patch status = %d", resp.StatusCode)
	}

	var got auditListResponse
	body := doAuditLog(t, app, "?type=replaced&resource_type=trust_anchor")
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got.Events) != 1 {
		t.Fatalf("ta entries = %d, want 1", len(got.Events))
	}
	e := got.Events[0]
	var before, after map[string]any
	if err := json.Unmarshal(e.DataBefore, &before); err != nil {
		t.Fatalf("parse data_before: %v", err)
	}
	if before["entity_id"] != "https://ta.example.org" {
		t.Errorf("data_before.entity_id = %v", before["entity_id"])
	}
	if err := json.Unmarshal(e.DataAfter, &after); err != nil {
		t.Fatalf("parse data_after: %v", err)
	}
	if after["enabled"] != true {
		t.Errorf("data_after.enabled = %v", after["enabled"])
	}
	if e.EntityID != "https://ta.example.org" {
		t.Errorf("trust anchor entity_id = %q, want https://ta.example.org", e.EntityID)
	}

	// The subordinate PATCH entry must carry the handler's snapshot, not the
	// middleware's DB re-read.
	body = doAuditLog(t, app, "?type=updated&resource_type=subordinate")
	got = auditListResponse{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got.Events) != 1 {
		t.Fatalf("sub entries = %d, want 1", len(got.Events))
	}
	var override map[string]any
	if err := json.Unmarshal(got.Events[0].DataBefore, &override); err != nil {
		t.Fatalf("parse data_before: %v", err)
	}
	if override["handler"] != "override" {
		t.Errorf("data_before = %v, want handler-provided override", override)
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

// TestAuditNoChangeNotRecorded verifies that a mutation whose before/after
// snapshots are identical (an effective no-op, e.g. an idempotent PATCH or
// PUT with the same body) is not recorded; creates, deletes, and genuine
// changes still are.
func TestAuditNoChangeNotRecorded(t *testing.T) {
	t.Parallel()
	store, err := storage.NewStorage(storage.Config{Driver: storage.DriverSQLite, DSN: fmt.Sprintf("file:auditnoop-%s?mode=memory&cache=shared", t.Name())})
	if err != nil {
		t.Fatalf("create storage: %v", err)
	}
	audit := store.AuditLogStorage()
	app := fiber.New()
	app.Use(auditMiddleware(audit))
	app.Put("/subordinates/:id/status", func(c fiber.Ctx) error {
		// Effective no-op: identical state before and after.
		SetAuditDataBefore(c, map[string]any{"entity_id": "e", "status": "active"})
		SetAuditDataAfter(c, map[string]any{"entity_id": "e", "status": "active"})
		return c.SendStatus(http.StatusNoContent)
	})
	app.Put("/subordinates/:id/status2", func(c fiber.Ctx) error {
		// Real change: status flips.
		SetAuditDataBefore(c, map[string]any{"entity_id": "e", "status": "active"})
		SetAuditDataAfter(c, map[string]any{"entity_id": "e", "status": "inactive"})
		return c.SendStatus(http.StatusNoContent)
	})
	app.Post("/subordinates", func(c fiber.Ctx) error {
		// Create: no before state.
		SetAuditDataAfter(c, map[string]any{"entity_id": "e"})
		return c.SendStatus(http.StatusCreated)
	})
	app.Delete("/subordinates/:id", func(c fiber.Ctx) error {
		// Delete: no after state.
		SetAuditDataBefore(c, map[string]any{"entity_id": "e"})
		return c.SendStatus(http.StatusNoContent)
	})

	registerAuditLog(app, "/auditlog", audit)

	doStatus(t, app, httptest.NewRequest("PUT", "/subordinates/1/status", http.NoBody), http.StatusNoContent)
	if total := auditLogTotal(t, app); total != 0 {
		t.Fatalf("no-op recorded: total = %d, want 0", total)
	}
	// A second identical no-op still records nothing.
	doStatus(t, app, httptest.NewRequest("PUT", "/subordinates/1/status", http.NoBody), http.StatusNoContent)
	if total := auditLogTotal(t, app); total != 0 {
		t.Fatalf("second no-op recorded: total = %d, want 0", total)
	}
	// A genuine change logs.
	doStatus(t, app, httptest.NewRequest("PUT", "/subordinates/1/status2", http.NoBody), http.StatusNoContent)
	if total := auditLogTotal(t, app); total != 1 {
		t.Fatalf("real change not recorded: total = %d, want 1", total)
	}
	// Creates and deletes always log.
	doStatus(t, app, httptest.NewRequest("POST", "/subordinates", http.NoBody), http.StatusCreated)
	doStatus(t, app, httptest.NewRequest("DELETE", "/subordinates/1", http.NoBody), http.StatusNoContent)
	if total := auditLogTotal(t, app); total != 3 {
		t.Fatalf("create/delete not recorded: total = %d, want 3", total)
	}
}

// auditLogTotal returns the audit log's pagination.total.
func auditLogTotal(t *testing.T, app *fiber.App) int64 {
	t.Helper()
	var got auditListResponse
	if err := json.Unmarshal(doAuditLog(t, app, ""), &got); err != nil {
		t.Fatalf("parse auditlog: %v", err)
	}
	return got.Pagination.Total
}
