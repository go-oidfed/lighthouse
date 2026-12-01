package adminapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// TestAuditMessageHeaderRecorded verifies a subordinate mutation carrying
// X-Audit-Message records it as the event message (overriding the machine
// message).
func TestAuditMessageHeaderRecorded(t *testing.T) {
	t.Parallel()
	app, backends := setupSubordinateBaseApp(t)
	if err := backends.Subordinates.Add(
		model.ExtendedSubordinateInfo{
			BasicSubordinateInfo: model.BasicSubordinateInfo{
				EntityID: "https://audit-msg.example.org",
				Status:   model.StatusPending,
			},
		},
	); err != nil {
		t.Fatalf("seed subordinate: %v", err)
	}
	saved, err := backends.Subordinates.Get("https://audit-msg.example.org")
	if err != nil {
		t.Fatalf("get subordinate: %v", err)
	}

	req := httptest.NewRequest(
		"PUT", fmt.Sprintf("/subordinates/%d/status", saved.ID), strings.NewReader("blocked"),
	)
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set(auditMessageHeader, "manual override after review")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)

	events, _, err := backends.SubordinateEvents.GetBySubordinateID(saved.ID, model.EventQueryOpts{})
	if err != nil {
		t.Fatalf("get events: %v", err)
	}
	for _, e := range events {
		if e.Type == model.EventTypeStatusUpdated {
			if e.Message == nil || *e.Message != "manual override after review" {
				t.Errorf("event message must be the X-Audit-Message value, got %v", e.Message)
			}
			return
		}
	}
	t.Error("expected status updated event")
}

// TestAuditMessageWithoutHeader verifies a mutation without the header keeps a
// machine-generated message (WithAuditMessage is a no-op).
func TestAuditMessageWithoutHeader(t *testing.T) {
	t.Parallel()
	app, backends := setupSubordinateBaseApp(t)
	if err := backends.Subordinates.Add(
		model.ExtendedSubordinateInfo{
			BasicSubordinateInfo: model.BasicSubordinateInfo{
				EntityID: "https://audit-plain.example.org",
				Status:   model.StatusPending,
			},
		},
	); err != nil {
		t.Fatalf("seed subordinate: %v", err)
	}
	saved, err := backends.Subordinates.Get("https://audit-plain.example.org")
	if err != nil {
		t.Fatalf("get subordinate: %v", err)
	}

	req := httptest.NewRequest(
		"PUT", fmt.Sprintf("/subordinates/%d/status", saved.ID), strings.NewReader("blocked"),
	)
	req.Header.Set("Content-Type", "text/plain")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)

	events, _, err := backends.SubordinateEvents.GetBySubordinateID(saved.ID, model.EventQueryOpts{})
	if err != nil {
		t.Fatalf("get events: %v", err)
	}
	// Machine message survives when no header is sent.
	found := false
	for _, e := range events {
		if e.Type == model.EventTypeStatusUpdated && e.Message != nil && *e.Message != "" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected a non-empty event message without X-Audit-Message")
	}
}

// TestAuditMessageTooLongRejected verifies the middleware rejects an
// over-length X-Audit-Message on a mutating request (400) while leaving reads
// unaffected.
func TestAuditMessageTooLongRejected(t *testing.T) {
	t.Parallel()
	app := fiber.New()
	app.Use(auditMessageMiddleware())
	mutated := false
	app.Post("/m", func(c fiber.Ctx) error {
		mutated = true
		return c.SendStatus(http.StatusNoContent)
	})
	app.Get("/r", func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })

	tooLong := strings.Repeat("x", maxAuditMessageLength+1)

	req := httptest.NewRequest(http.MethodPost, "/m", http.NoBody)
	req.Header.Set(auditMessageHeader, tooLong)
	resp, respBody := doRequest(t, app, req)
	assertStatus(t, resp, respBody, http.StatusBadRequest)
	if mutated {
		t.Error("handler must not run for an over-length audit message")
	}

	// A read request with an over-length header is fine.
	req = httptest.NewRequest(http.MethodGet, "/r", http.NoBody)
	req.Header.Set(auditMessageHeader, tooLong)
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
}
