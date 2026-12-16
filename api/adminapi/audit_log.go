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

	// Level-capped viewers see only entries whose privilege group they hold.
	// A legacy full admin (nil) passes no group filter and sees everything.
	viewer := principalPrivileges(c)
	groups := allowableAuditGroups(viewer) // nil for full admin
	empty := len(viewer) > 0 && len(groups) == 0
	if empty {
		opts.Groups = []string{} // not queried; keeps intent explicit
	} else if groups != nil {
		opts.Groups = groups
	}

	var events []model.AdminEvent
	var total int64
	if empty {
		events, total = []model.AdminEvent{}, 0
	} else {
		var err error
		events, total, err = h.store.List(opts)
		if err != nil {
			return writeServerError(c, err)
		}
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
		Limit        int      `query:"limit"`
		Offset       int      `query:"offset"`
		Since        *int64   `query:"since"`
		Until        *int64   `query:"until"`
		Type         []string `query:"type"`
		EntityID     *string  `query:"entity_id"`
		ResourceType *string  `query:"resource_type"`
		ResourceID   *string  `query:"resource_id"`
		Actor        *string  `query:"actor"`
		AuthMethod   *string  `query:"auth_method"`
		Outcome      *string  `query:"outcome"`
	}
	if err := c.Bind().WithoutAutoHandling().Query(&q); err != nil {
		_ = writeBadRequest(c, "invalid query parameter")
		return model.AuditLogQueryOpts{}, false
	}
	var types []string
	for _, t := range q.Type {
		if t != "" {
			types = append(types, t)
		}
	}
	return model.AuditLogQueryOpts{
		Limit:        q.Limit,
		Offset:       q.Offset,
		Since:        q.Since,
		Until:        q.Until,
		Types:        types,
		EntityID:     q.EntityID,
		ResourceType: q.ResourceType,
		ResourceID:   q.ResourceID,
		Actor:        q.Actor,
		AuthMethod:   q.AuthMethod,
		Outcome:      q.Outcome,
	}, true
}

// normalizeAuditLimit clamps the limit to [1,10000] with a default of 50.
func normalizeAuditLimit(limit int) int {
	if limit <= 0 {
		return model.AuditLogDefaultLimit
	}
	if limit > model.AuditLogMaxLimit {
		return model.AuditLogMaxLimit
	}
	return limit
}

// allowableAuditGroups returns the gate groups whose entries a viewer may
// read — its own effective grants (implications included). A nil viewer (full
// admin) returns nil, meaning unrestricted.
func allowableAuditGroups(viewer []model.Privilege) []string {
	if len(viewer) == 0 {
		return nil
	}
	var out []string
	for _, g := range privilegeGroups {
		if privilegesAllow(viewer, g, model.PrivilegeModeRO) {
			out = append(out, g)
		}
	}
	return out
}
