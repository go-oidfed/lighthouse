package adminapi

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"
)

// Locals keys under which handlers store audit data snapshots for the audit
// middleware (see SetAuditDataBefore/SetAuditDataAfter).
const (
	localsKeyAuditDataBefore = "audit_data_before"
	localsKeyAuditDataAfter  = "audit_data_after"
)

// SetAuditDataBefore stores the resource state before a mutation on the
// request context; the audit middleware records it as data_before. Handlers
// that loaded (or created) the affected resource call this so every route can
// carry a snapshot, regardless of resource type. A nil value clears the
// snapshot (e.g. a creation has no before state).
func SetAuditDataBefore(c fiber.Ctx, v any) {
	c.Locals(localsKeyAuditDataBefore, marshalAuditData(v))
}

// SetAuditDataAfter stores the resource state after a mutation on the request
// context; the audit middleware records it as data_after. A nil value clears
// the snapshot (e.g. a deletion has no after state).
func SetAuditDataAfter(c fiber.Ctx, v any) {
	c.Locals(localsKeyAuditDataAfter, marshalAuditData(v))
}

// marshalAuditData serializes v for storage in the request context; a nil
// value yields nil (field omitted from the audit entry). A marshal failure is
// reported by omission rather than failing the request.
func marshalAuditData(v any) []byte {
	if v == nil {
		return nil
	}
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}
