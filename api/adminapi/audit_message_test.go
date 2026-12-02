package adminapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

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
