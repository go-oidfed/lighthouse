package adminapi

import (
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// auditLogHandlers serves the admin audit log.
type auditLogHandlers struct {
	store model.AdminEventStore
}

// registerAuditLog registers the audit-log GET endpoint (paths.AuditLog,
// e.g. "/auditlog") on the given admin group.
func registerAuditLog(r fiber.Router, path string, store model.AdminEventStore) {
	h := &auditLogHandlers{store: store}
	r.Get(path, h.get)
}

// get returns the admin audit log, ordered newest first, with optional filters
// and pagination. operationId getAuditLog.
func (h *auditLogHandlers) get(c fiber.Ctx) error {
	opts, ok := parseAuditLogQueryOpts(c)
	if !ok {
		return nil
	}

	events, total, err := h.store.List(opts)
	if err != nil {
		return writeServerError(c, err)
	}
	if events == nil {
		events = []model.AdminEvent{}
	}

	return c.JSON(
		fiber.Map{
			"events": events,
			"pagination": fiber.Map{
				"total":  total,
				"limit":  normalizeAuditLimit(opts.Limit),
				"offset": max(opts.Offset, 0),
			},
		},
	)
}

// parseAuditLogQueryOpts binds the audit-log query parameters with fiber's
// query binder (query: tags). Absent parameters stay nil/zero, a present
// parameter becomes a pointer/value, and a non-numeric limit/offset/since/
// until is rejected (400). Returns (opts, true) on success, or (zero, false)
// if an error response was written.
func parseAuditLogQueryOpts(c fiber.Ctx) (model.AuditLogQueryOpts, bool) {
	var q struct {
		Limit        int     `query:"limit"`
		Offset       int     `query:"offset"`
		Since        *int64  `query:"since"`
		Until        *int64  `query:"until"`
		Type         *string `query:"type"`
		ResourceType *string `query:"resource_type"`
		ResourceID   *string `query:"resource_id"`
		Actor        *string `query:"actor"`
		AuthMethod   *string `query:"auth_method"`
		Outcome      *string `query:"outcome"`
	}
	if err := c.Bind().WithoutAutoHandling().Query(&q); err != nil {
		_ = writeBadRequest(c, "invalid query parameter")
		return model.AuditLogQueryOpts{}, false
	}
	return model.AuditLogQueryOpts{
		Limit:        q.Limit,
		Offset:       q.Offset,
		Since:        q.Since,
		Until:        q.Until,
		Type:         q.Type,
		ResourceType: q.ResourceType,
		ResourceID:   q.ResourceID,
		Actor:        q.Actor,
		AuthMethod:   q.AuthMethod,
		Outcome:      q.Outcome,
	}, true
}

// normalizeAuditLimit clamps the limit to [1,100] with a default of 50.
func normalizeAuditLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 100 {
		return 100
	}
	return limit
}
