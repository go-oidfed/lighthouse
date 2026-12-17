package model

import "encoding/json"

// Admin audit log event types. Request-driven entries derive a type from the
// HTTP method and (for nested routes) the resource + nested segments; system
// events (not tied to a request) use explicit types such as
// EventTypeJWKSRefreshed.
const (
	// EventTypeCreated is recorded for a successful POST (creation).
	EventTypeCreated = "created"
	// EventTypeReplaced is recorded for a successful PUT (full replace).
	EventTypeReplaced = "replaced"
	// EventTypeUpdated is recorded for a successful PATCH (partial update or
	// any changed resource).
	EventTypeUpdated = "updated"
	// EventTypeDeleted is recorded for a successful DELETE.
	EventTypeDeleted = "deleted"
	// EventTypeJoinRequested is recorded when an entity requests enrollment
	// (join request) at the federation_enroll_request_endpoint.
	EventTypeJoinRequested = "join_requested"

	// EventTypeJWKSRefreshed is recorded by the periodic JWKS refresher after
	// it detects a change in a subordinate's Entity Configuration.
	EventTypeJWKSRefreshed = "subordinate_jwks_refreshed"
	// EventTypeJWKSUpdateTriggered is recorded when the
	// federation_jwks_update_trigger_endpoint re-fetches a subordinate's JWKS.
	EventTypeJWKSUpdateTriggered = "subordinate_jwks_update_triggered"
	// EventTypeJWKSUpdated is recorded when the federation_jwks_update_endpoint
	// accepts a signed JWK Set and updates the stored JWKS.
	EventTypeJWKSUpdated = "subordinate_jwks_updated"

	// OutcomeSuccess marks an entry whose request completed with an HTTP
	// status < 400.
	OutcomeSuccess = "success"
	// OutcomeError marks an entry whose request completed with an HTTP
	// status >= 400 (a failed/mutating attempt).
	OutcomeError = "error"

	// AuthMethodBasic is used when the request was authenticated with basic
	// auth (an admin user).
	AuthMethodBasic = "basic"
	// AuthMethodSession is used when the request was authenticated with a
	// session token (issued by POST /login to a registered user).
	AuthMethodSession = "session"
	// AuthMethodService is used when the request was authenticated with a
	// service token.
	AuthMethodService = "service"
	// AuthMethodNone is used when the request carried no admin authentication.
	AuthMethodNone = "none"
	// AuthMethodSystem is used for events written outside a request (e.g. the
	// JWKS refresher), with the acting entity as the actor.
	AuthMethodSystem = "system"

	// AuditLogDefaultLimit is the number of audit log entries returned when the
	// request does not specify a positive limit.
	AuditLogDefaultLimit = 50
	// AuditLogMaxLimit is the maximum number of audit log entries a single
	// request may return.
	AuditLogMaxLimit = 10000
)

// LogOutcome derives the audit outcome from an HTTP status code.
func LogOutcome(status int) string {
	if status >= 400 {
		return OutcomeError
	}
	return OutcomeSuccess
}

// EntityIDFromAuditSnapshots extracts the entity_id from the before/after JSON
// snapshots of an audit entry. The after snapshot is preferred; the before
// snapshot is checked next. Empty, invalid or non-object JSON yields "".
func EntityIDFromAuditSnapshots(before, after []byte) string {
	for _, raw := range [][]byte{after, before} {
		if len(raw) == 0 {
			continue
		}
		var snapshot struct {
			EntityID string `json:"entity_id"`
		}
		if err := json.Unmarshal(raw, &snapshot); err != nil {
			continue
		}
		if snapshot.EntityID != "" {
			return snapshot.EntityID
		}
	}
	return ""
}

// AdminEvent is a single entry in the admin audit log. It records every admin
// API mutation (POST, PUT, PATCH, DELETE), including failed attempts, plus
// background system events. It replaces the per-subordinate SubordinateEvent
// log (removed in 5b).
type AdminEvent struct {
	ID           uint            `gorm:"primarykey" json:"id"`
	Timestamp    int64           `gorm:"index" json:"timestamp"`
	Type         string          `gorm:"size:255;index" json:"type"`
	ResourceType string          `gorm:"size:255;index:idx_audit_resource,priority:1" json:"resource_type"`
	ResourceID   string          `gorm:"size:255;index:idx_audit_resource,priority:2" json:"resource_id,omitempty"`
	EntityID     string          `gorm:"size:255;index" json:"entity_id,omitempty"`
	Actor        string          `gorm:"size:255;index" json:"actor,omitempty"`
	AuthMethod   string          `gorm:"size:32" json:"auth_method"`
	Principal    string          `gorm:"size:255;index" json:"principal,omitempty"`
	Message      string          `gorm:"size:1000" json:"message,omitempty"`
	Outcome      string          `gorm:"size:16" json:"outcome"`
	HTTPMethod   string          `gorm:"size:16" json:"http_method"`
	HTTPPath     string          `gorm:"size:512" json:"http_path"`
	RequestID    string          `gorm:"size:255" json:"request_id,omitempty"`
	DataBefore   json.RawMessage `gorm:"type:json" json:"data_before,omitempty"`
	DataAfter    json.RawMessage `gorm:"type:json" json:"data_after,omitempty"`
	// PrivilegeGroup is the gate group of the resource this entry mutated,
	// resolved at capture time from the request path ("" for ungated paths,
	// "subordinates" for pathless background events). It is internal: the
	// column and the read-side SQL filter are invisible to API clients.
	PrivilegeGroup string `gorm:"size:64;index" json:"-"`
}

// AuditLogQueryOpts contains the filters and pagination for AdminEventStore.List.
type AuditLogQueryOpts struct {
	// Since filters entries with timestamp >= this value (unix seconds).
	Since *int64
	// Until filters entries with timestamp <= this value (unix seconds).
	Until *int64
	// Types filters entries whose type is any of these types
	// (e.g. "created", "subordinate_status_replaced").
	Types []string
	// EntityID filters by the entity the entry is about.
	EntityID *string
	// ResourceType filters by resource type (e.g. "subordinate", "trust_anchor").
	ResourceType *string
	// ResourceID filters by resource id.
	ResourceID *string
	// Actor filters by actor.
	Actor *string
	// AuthMethod filters by authentication method (basic|none|system).
	AuthMethod *string
	// Outcome filters by outcome (success|error).
	Outcome *string
	// Groups restricts the result to entries whose privilege_group is in this
	// set. Nil means unrestricted (full admin/legacy); non-empty means only
	// entries in the set are visible.
	Groups []string
	// Limit is the maximum number of entries to return (default 50, max 10,000).
	Limit int
	// Offset is the number of entries to skip for pagination.
	Offset int
}

// AdminEventStore stores and retrieves admin audit log entries.
type AdminEventStore interface {
	// Add creates a new audit log entry.
	Add(event AdminEvent) error
	// List returns audit log entries matching the query options, newest first,
	// along with the total count matching the filters (before pagination).
	List(opts AuditLogQueryOpts) ([]AdminEvent, int64, error)
}
