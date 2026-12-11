package adminapi

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// Privilege-based access control for the v2 admin API. Privileges are
// route-group grants with an access mode (ro|rw) mirroring the v2 feature
// list, evaluated per request against the authenticated principal's grants.
// v1 stays unprivileged (full admin via Basic).

// localsKeyPrivileges holds the authenticated principal's parsed privileges
// ([]model.Privilege) as set by the auth middleware. Absent (nil) means no
// principal — treated as a legacy full admin for enforcement.
const localsKeyPrivileges = "__admin_privileges"

// localsKeyAuthenticated reports whether the request carries an authenticated
// principal (basic user, session token, or service token). False for the
// open (no-users) bootstrap unless a valid token was presented.
const localsKeyAuthenticated = "__admin_authenticated"

// privilegeImplies maps a grant to the other route-groups it also satisfies,
// mirroring the implication structure of the v2 feature list.
var privilegeImplies = map[string][]string{
	// KMS management includes public-key management.
	"kms": {"keys"},
	// Enrollment preview implies general subordinate access.
	"enroll_check": {"subordinates"},
}

// privilegeGroups is the fixed order of every gated route-group, used by
// GET /info to report the caller's effective privileges.
var privilegeGroups = []string{
	"users", "entity_configuration", "authority_hints", "keys", "kms",
	"subordinates", "enroll_check", "trust_marks", "trust_anchors",
	"federation_endpoints", "auditlog", "tokens", "stats",
}

// privilegeGroupSet is the accepted set of grant group names. Grants naming
// anything outside this set (e.g. a feature like "conditional_status" that is
// not a route group) are meaningless and dropped on canonicalization.
var privilegeGroupSet = func() map[string]bool {
	set := make(map[string]bool, len(privilegeGroups))
	for _, g := range privilegeGroups {
		set[g] = true
	}
	return set
}()

// filterKnownGroups drops grants that do not name a gated route-group. It is
// applied when storing privileges so stale/unknown grants (e.g.
// "conditional_status:rw") never persist.
func filterKnownGroups(grants []model.Privilege) []model.Privilege {
	out := grants[:0]
	for _, g := range grants {
		if privilegeGroupSet[g.Name] {
			out = append(out, g)
		}
	}
	return out
}

// principalPrivileges returns the authenticated principal's parsed grants, or
// nil when the request has no principal (open anonymous) or the principal is
// a legacy full admin (empty grants).
func principalPrivileges(c fiber.Ctx) []model.Privilege {
	v, ok := c.Locals(localsKeyPrivileges).([]model.Privilege)
	if !ok {
		return nil
	}
	return v
}

// privilegesAllow reports whether the grants authorize `group` at `mode`.
// A principal with no explicit grants (legacy full admin, or the open
// no-users bootstrap) is allowed everything.
func privilegesAllow(grants []model.Privilege, group, mode string) bool {
	if len(grants) == 0 {
		return true
	}
	for _, g := range grants {
		if privilegeCovers(g.Name, group) && modeAtLeast(g.Mode, mode) {
			return true
		}
	}
	return false
}

// privilegeCovers reports whether a grant of grantName satisfies a check for
// group (directly or through the implication table).
func privilegeCovers(grantName, group string) bool {
	if grantName == group {
		return true
	}
	for _, implied := range privilegeImplies[grantName] {
		if implied == group {
			return true
		}
	}
	return false
}

// modeAtLeast reports whether a grant's mode satisfies a required mode. ro
// covers reads; rw covers reads and writes.
func modeAtLeast(grantMode, needMode string) bool {
	if needMode == model.PrivilegeModeRO {
		return true
	}
	return grantMode == model.PrivilegeModeRW
}

// methodPrivilegeMode returns the mode a request's HTTP method requires.
func methodPrivilegeMode(method string) string {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return model.PrivilegeModeRW
	default:
		return model.PrivilegeModeRO
	}
}

// privilegePathRule maps a v2 (version-relative) request path to its
// privilege group. Rules are evaluated in order; the first match wins.
type privilegePathRule struct {
	match func(rel string) bool
	group string
}

// privilegePathRules is the v2 path → privilege-group map. More specific
// patterns must precede broader ones (e.g. the subordinate enroll-check
// before generic /subordinates).
var privilegePathRules = []privilegePathRule{
	{hasPrefix("/entity-configuration"), "entity_configuration"},
	{hasPrefix("/authorities"), "authority_hints"},
	{hasPrefix("/entity-configuration/jwks"), "keys"},
	{containsSubpath("/enroll-check"), "enroll_check"},
	{hasPrefix("/subordinates"), "subordinates"},
	{hasPrefix("/keys"), "keys"},
	{hasPrefix("/kms"), "kms"},
	{hasPrefix("/trust-marks"), "trust_marks"},
	{hasPrefix("/trust-anchors"), "trust_anchors"},
	{hasPrefix("/federation-endpoints"), "federation_endpoints"},
	{hasPrefix("/users"), "users"},
	{hasPrefix("/tokens"), "tokens"},
	{hasPrefix("/auditlog"), "auditlog"},
	{hasPrefix("/stats"), "stats"},
}

func hasPrefix(prefix string) func(string) bool {
	return func(rel string) bool { return strings.HasPrefix(rel, prefix) }
}

// containsSubpath matches a path that contains the segment anywhere after the
// leading slash (e.g. the subordinate enroll-check under /subordinates/{id}).
func containsSubpath(segment string) func(string) bool {
	return func(rel string) bool {
		return len(rel) > 0 && strings.Contains(strings.TrimPrefix(rel, "/"), strings.TrimPrefix(segment, "/"))
	}
}

// privilegeGroupForPath resolves a version-relative path to its privilege
// group, or ("", false) when the path is not gated.
func privilegeGroupForPath(rel string) (string, bool) {
	for _, rule := range privilegePathRules {
		if rule.match(rel) {
			return rule.group, true
		}
	}
	return "", false
}

// privilegeMiddleware enforces per-group privileges for v2 admin requests. It
// must run after the token auth middleware so the principal's grants are in
// locals. ungated paths (e.g. /info, /login, /logout) pass through.
func privilegeMiddleware(v2Base string) fiber.Handler {
	return func(c fiber.Ctx) error {
		rel := strings.TrimPrefix(c.Path(), v2Base)
		if rel == c.Path() {
			// Request not under the v2 mount: do not gate.
			return c.Next()
		}
		group, gated := privilegeGroupForPath(rel)
		if !gated {
			return c.Next()
		}
		if privilegesAllow(principalPrivileges(c), group, methodPrivilegeMode(c.Method())) {
			return c.Next()
		}
		return writeForbiddenV2(c, group)
	}
}

// effectivePrivileges returns the caller's highest effective mode per gated
// route-group (including implication-derived grants). A legacy full admin
// (no grants) reports rw for every group.
func effectivePrivileges(grants []model.Privilege) map[string]string {
	out := make(map[string]string, len(privilegeGroups))
	for _, g := range privilegeGroups {
		switch {
		case privilegesAllow(grants, g, model.PrivilegeModeRW):
			out[g] = model.PrivilegeModeRW
		case privilegesAllow(grants, g, model.PrivilegeModeRO):
			out[g] = model.PrivilegeModeRO
		}
	}
	return out
}

// writeForbiddenV2 answers 403 when the authenticated principal lacks the
// privilege for a route group.
func writeForbiddenV2(c fiber.Ctx, group string) error {
	return c.Status(fiber.StatusForbidden).JSON(
		fiber.Map{
			"error":             "forbidden",
			"error_description": "insufficient privileges: need " + group,
		},
	)
}

// exceedsCreatorPrivileges returns the first requested grant the creator does
// not itself hold, or nil when every requested grant is within the creator's
// own grants. A nil creator (legacy full admin, or the open no-users
// bootstrap) holds everything.
func exceedsCreatorPrivileges(creator, requested []model.Privilege) *model.Privilege {
	if len(creator) == 0 {
		return nil
	}
	for i := range requested {
		if !privilegesAllow(creator, requested[i].Name, requested[i].Mode) {
			return &requested[i]
		}
	}
	return nil
}

// writeForbiddenGrant answers 403 when the caller asks to grant a privilege it
// does not itself hold.
func writeForbiddenGrant(c fiber.Ctx, name, mode string) error {
	return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
		"error":             "forbidden",
		"error_description": fmt.Sprintf("cannot grant privilege %s:%s: exceeds caller's privileges", name, mode),
	})
}

// visibleTo reports whether target (parsed grants) may be read by viewer
// (parsed grants) under level-capped visibility: every target grant must be
// within the viewer's own grants, and a full-admin target (no grants) is
// visible only to a full-admin viewer. A nil viewer (full admin) sees all.
func visibleTo(target, viewer []model.Privilege) bool {
	if len(target) == 0 {
		return len(viewer) == 0
	}
	return exceedsCreatorPrivileges(viewer, target) == nil
}

// hasUsersGrant reports whether viewer holds a grant covering the users group.
// Token reads are level-capped for such viewers, ownership-only otherwise. A
// nil viewer (full admin) reports true.
func hasUsersGrant(viewer []model.Privilege) bool {
	return privilegesAllow(viewer, "users", model.PrivilegeModeRO)
}
