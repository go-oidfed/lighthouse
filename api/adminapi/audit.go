package adminapi

import (
	"bytes"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog/log"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// auditMiddleware records every admin mutation (POST, PUT, PATCH, DELETE) in
// the admin audit log. It runs AFTER the handler (via wrapping c.Next) so the
// entry reflects the request outcome: an HTTP status >= 400 (or a handler
// error) is recorded with outcome "error", otherwise "success". Reads are not
// captured. An audit-write failure never fails the request — it is logged and
// the response proceeds as normal.
//
// For every route the entry can carry data_before/data_after: handlers store
// the resource snapshots on the request context (SetAuditDataBefore/
// SetAuditDataAfter) and the middleware reads them back. Routes whose handlers
// do not provide snapshots simply have those fields omitted.
func auditMiddleware(store model.AdminEventStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		if store == nil || !isAuditMutating(c.Method()) {
			return c.Next()
		}

		requestID := c.Get("X-Request-ID")
		message, _ := GetAuditMessage(c)

		err := c.Next()

		// The actor, principal and auth method are read after the chain ran:
		// the v2 auth middleware executes inside c.Next and sets them before
		// any handler.
		actor := GetActor(c)
		principal := getPrincipal(c)
		authMethod := getAuthMethod(c)
		if authMethod == "" {
			authMethod = model.AuthMethodNone
		}

		status := c.Response().StatusCode()
		if err != nil {
			// A handler error is rendered by the app error handler after this
			// middleware returns; treat it as a 500/error outcome here.
			status = fiber.StatusInternalServerError
		}

		// The endpoint route (and its template) is resolved by the time the
		// handler has run, so read it after c.Next(); a `Use` middleware sees
		// only the empty path of the group otherwise. A "/" route means the
		// request was rejected before the endpoint resolved.
		routePath := c.Route().Path
		method := c.Method()
		var resourceType, eventType, resourceID string
		if routePath != "" && routePath != "/" {
			resourceType, eventType, resourceID = deriveAudit(
				routePath, method, func(key string) string { return c.Params(key) },
			)
		} else {
			// Request rejected before the endpoint route resolved (e.g. the
			// audit-message length check): best-effort derivation from the
			// actual path.
			resourceType, eventType, resourceID = deriveAuditFromPath(c.Path(), method)
		}

		// data_before / data_after come from the handler (SetAuditDataBefore/
		// SetAuditDataAfter); absent when the handler set none.
		var dataBefore, dataAfter []byte
		if v, ok := c.Locals(localsKeyAuditDataBefore).([]byte); ok {
			dataBefore = v
		}
		if v, ok := c.Locals(localsKeyAuditDataAfter).([]byte); ok {
			dataAfter = v
		}

		// A mutation that produced no effective change — identical before/after
		// snapshots (housekeeping timestamps already stripped) — records nothing
		// to audit. Creates and deletes (one snapshot nil) always log, as do
		// mutations whose handler captured no snapshots (cannot prove no-op).
		if dataBefore != nil && dataAfter != nil && bytes.Equal(dataBefore, dataAfter) {
			return err
		}

		event := model.AdminEvent{
			Timestamp:      time.Now().Unix(),
			Type:           eventType,
			ResourceType:   resourceType,
			ResourceID:     resourceID,
			EntityID:       model.EntityIDFromAuditSnapshots(dataBefore, dataAfter),
			Actor:          actor,
			AuthMethod:     authMethod,
			Principal:      principal,
			Message:        message,
			Outcome:        model.LogOutcome(status),
			HTTPMethod:     method,
			HTTPPath:       c.Path(),
			RequestID:      requestID,
			DataBefore:     dataBefore,
			DataAfter:      dataAfter,
			PrivilegeGroup: auditRouteGroup(c.Path()),
		}
		if aerr := store.Add(event); aerr != nil {
			// Never fail the request because the audit write failed.
			log.Error().Err(aerr).
				Str("method", method).
				Str("route", routePath).
				Msg("audit: failed to record entry")
		}
		return err
	}
}

func isAuditMutating(method string) bool {
	switch method {
	case fiber.MethodPost, fiber.MethodPut, fiber.MethodPatch, fiber.MethodDelete:
		return true
	}
	return false
}

// deriveAuditFromPath derives audit fields from the actual request path as a
// fallback for mutations rejected before the endpoint route resolves (e.g. an
// over-length X-Audit-Message): there is no route template at that point, so
// the event type is the bare verb and the last segment is taken as the
// resource id. It is best-effort only.
func deriveAuditFromPath(path, method string) (resourceType, eventType, resourceID string) {
	literals := splitAuditPath(path)
	if len(literals) == 0 {
		return "resource", verbByMethod(method), ""
	}
	resourceType = resourceTypeBySegment(literals[0])
	eventType = verbByMethod(method)
	if len(literals) > 1 {
		resourceID = literals[len(literals)-1]
	}
	return resourceType, eventType, resourceID
}

// splitAuditPath strips the admin API version prefix from the path and returns
// its non-empty segments, normalizing both mount conventions
// (/api/v1/admin, /api/v2/admin, /api/admin/v2). It is shared by the
// template-based (deriveAudit) and actual-path-based (deriveAuditFromPath)
// derivations.
func splitAuditPath(path string) []string {
	for _, p := range []string{
		"/api/v1/admin",
		"/api/v2/admin",
		"/api/admin/v2",
		"/api/v1",
	} {
		if after, ok := strings.CutPrefix(strings.TrimSuffix(path, "/"), p); ok {
			path = after
			break
		}
	}
	path = strings.Trim(strings.TrimPrefix(path, "/"), "/")
	if path == "" {
		return nil
	}
	var segments []string
	for _, seg := range strings.Split(path, "/") {
		if seg != "" {
			segments = append(segments, seg)
		}
	}
	return segments
}

// auditRouteGroup resolves the gate group of an audit entry from its stored
// request path, so level-capped readers can scope the log to groups they
// hold. Ungated or prefix-less paths return "".
func auditRouteGroup(path string) string {
	segs := splitAuditPath(path)
	if len(segs) == 0 {
		return ""
	}
	g, _ := privilegeGroupForPath("/" + strings.Join(segs, "/"))
	return g
}

// verbByMethod maps an HTTP method to its base audit event type.
func verbByMethod(method string) string {
	switch method {
	case fiber.MethodPost:
		return model.EventTypeCreated
	case fiber.MethodPut:
		return model.EventTypeReplaced
	case fiber.MethodPatch:
		return model.EventTypeUpdated
	case fiber.MethodDelete:
		return model.EventTypeDeleted
	}
	return ""
}

// resourceTypeBySegment maps a route's first literal path segment to a
// singular, underscore resource_type (e.g. "subordinates" -> "subordinate",
// "trust-anchors" -> "trust_anchor").
func resourceTypeBySegment(seg string) string {
	switch seg {
	case "subordinates":
		return "subordinate"
	case "trust-marks":
		return "trust_mark"
	case "trust-anchors":
		return "trust_anchor"
	case "trust-mark-types":
		return "trust_mark_type"
	case "trust-mark-owners":
		return "trust_mark_owner"
	case "trust-mark-issuers":
		return "trust_mark_issuer"
	case "trust-mark-specs":
		return "trust_mark_spec"
	case "instances":
		return "trust_mark_instance"
	case "keys":
		return "key"
	case "users":
		return "user"
	case "entity-configuration":
		return "entity_configuration"
	case "authorities":
		return "authority_hint"
	case "federation-endpoints":
		return "federation_endpoint"
	case "additional-claims":
		return "additional_claim"
	}
	// Generic fallback: drop a trailing "s" and kebab -> underscore.
	seg = strings.TrimSuffix(seg, "s")
	return strings.ReplaceAll(seg, "-", "_")
}

// deriveAudit computes the resource_type, event type and resource_id for an
// admin mutation from its route template (params never filled) and method.
//
// resource_type comes from the first literal path segment. event type is the
// method verb for a top-level resource ("created"/"replaced"/"updated"/
// "deleted"); nested routes prefix it with the resource type and the literal
// nested segments, e.g. "subordinate_status_replaced". resource_id is the
// value of the first path parameter.
func deriveAudit(routePath, method string, params func(string) string) (resourceType, eventType, resourceID string) {
	var literals, paramNames []string
	for _, seg := range splitAuditPath(routePath) {
		if strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "*") {
			paramNames = append(paramNames, strings.TrimLeft(seg, ":*"))
			continue
		}
		literals = append(literals, seg)
	}
	if len(literals) == 0 {
		literals = append(literals, "resource")
	}

	verb := verbByMethod(method)
	resourceType = resourceTypeBySegment(literals[0])
	eventType = buildAuditType(resourceType, literals[1:], verb)

	// resource_id = value of the first path parameter (e.g. the subordinate id).
	for _, name := range paramNames {
		if v := params(name); v != "" {
			resourceID = v
			break
		}
	}
	return resourceType, eventType, resourceID
}

// buildAuditType builds the audit event type: the bare verb for a top-level
// resource, or `resourceType_nested…_verb` (e.g. subordinate_status_replaced)
// for nested routes. Nested segments are literal (singular) route segments;
// only dashes are normalized to underscores, never a trailing "s" stripped.
func buildAuditType(resourceType string, nested []string, verb string) string {
	if len(nested) == 0 {
		return verb
	}
	parts := make([]string, 0, len(nested)+1)
	parts = append(parts, resourceType)
	for _, seg := range nested {
		parts = append(parts, strings.ReplaceAll(seg, "-", "_"))
	}
	return strings.Join(parts, "_") + "_" + verb
}
