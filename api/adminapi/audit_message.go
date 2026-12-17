package adminapi

import (
	"strconv"
	"strings"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// The X-Audit-Message request header carries an optional free-text reason for a
// mutating admin operation (≤ maxAuditMessageLength characters). It is read
// directly from the header — no request-body changes — and recorded as the
// event message for subordinate mutations (and, from Iteration 5, in the
// admin audit log).
const (
	auditMessageHeader    = "X-Audit-Message"
	maxAuditMessageLength = 1000

	// localsKeySubordinateEvents is the request-context flag set by
	// subordinateEventsMiddleware: true on the v1 admin API (which keeps the
	// legacy subordinate event history), false on v2 (which uses the admin
	// audit log instead).
	localsKeySubordinateEvents = "subordinate_events_enabled"
)

func subordinateEventsEnabled(c fiber.Ctx) bool {
	v, _ := c.Locals(localsKeySubordinateEvents).(bool)
	return v
}

// subordinateEventsMiddleware marks the request context with whether the
// subordinate event history should be recorded for this admin API version.
// v1 enables it (its /subordinates/{id}/history endpoint reads those events);
// v2 disables it and relies on the admin audit log.
func subordinateEventsMiddleware(enabled bool) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Locals(localsKeySubordinateEvents, enabled)
		return c.Next()
	}
}

// GetAuditMessage returns the trimmed X-Audit-Message request header value, if
// present.
func GetAuditMessage(c fiber.Ctx) (string, bool) {
	msg := strings.TrimSpace(c.Get(auditMessageHeader))
	return msg, msg != ""
}

// auditMessageMiddleware validates the X-Audit-Message header on mutating
// requests (POST/PUT/PATCH/DELETE): a message longer than the limit is rejected
// with 400. Read requests (GET/HEAD/OPTIONS) are unaffected.
func auditMessageMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		switch c.Method() {
		case fiber.MethodPost, fiber.MethodPut, fiber.MethodPatch, fiber.MethodDelete:
		default:
			return c.Next()
		}
		if msg, ok := GetAuditMessage(c); ok && len(msg) > maxAuditMessageLength {
			return c.Status(fiber.StatusBadRequest).JSON(
				oidfed.ErrorInvalidRequest(
					auditMessageHeader + " must be at most " + strconv.Itoa(maxAuditMessageLength) + " characters",
				),
			)
		}
		return c.Next()
	}
}

// WithAuditMessage is an EventOption that sets the event message from the
// X-Audit-Message request header, overriding a machine-generated message. It is
// a no-op when the header is absent.
func WithAuditMessage(c fiber.Ctx) EventOption {
	msg, ok := GetAuditMessage(c)
	if !ok {
		return func(*model.SubordinateEvent) {}
	}
	return WithMessage(msg)
}

// RecordEventWithAudit records a subordinate event whose message is taken from
// the X-Audit-Message request header when present (see WithAuditMessage). It is
// the audit-aware entry point for subordinate mutations.
func RecordEventWithAudit(
	c fiber.Ctx,
	store model.SubordinateEventStore,
	subordinateID uint,
	eventType string,
	opts ...EventOption,
) error {
	// v1-only: v2 does not record the legacy subordinate history (it uses the
	// admin audit log), so this is a no-op there.
	if !subordinateEventsEnabled(c) {
		return nil
	}
	return RecordEvent(store, subordinateID, eventType, append(opts, WithAuditMessage(c))...)
}
