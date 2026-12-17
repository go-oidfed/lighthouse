package model

import (
	"gorm.io/gorm"
)

// Event type constants for subordinate events.
//
// EventTypeCreated / EventTypeUpdated / EventTypeDeleted are shared with the
// admin audit log (see audit_log.go) and are defined there; the JWKS system
// event types the audit log reports use its "subordinate_jwks_*" vocabulary.
// The subordinate history retains its own legacy vocabulary, hence the
// SubordinateEventTypeJWKS* consts below.
const (
	// EventTypeStatusUpdated is recorded when a subordinate's status changes.
	EventTypeStatusUpdated = "status_updated"
	// EventTypeJWKAdded is recorded when a JWK is added to a subordinate's JWKS.
	EventTypeJWKAdded = "jwk_added"
	// EventTypeJWKRemoved is recorded when a JWK is removed from a subordinate's JWKS.
	EventTypeJWKRemoved = "jwk_removed"
	// EventTypeJWKSReplaced is recorded when a subordinate's entire JWKS is replaced.
	EventTypeJWKSReplaced = "jwks_replaced"
	// EventTypeMetadataUpdated is recorded when subordinate metadata is updated.
	EventTypeMetadataUpdated = "metadata_updated"
	// EventTypeMetadataDeleted is recorded when subordinate metadata is deleted.
	EventTypeMetadataDeleted = "metadata_deleted"
	// EventTypePolicyUpdated is recorded when subordinate metadata policy is updated.
	EventTypePolicyUpdated = "policy_updated"
	// EventTypePolicyDeleted is recorded when subordinate metadata policy is deleted.
	EventTypePolicyDeleted = "policy_deleted"
	// EventTypeConstraintsUpdated is recorded when subordinate constraints are updated.
	EventTypeConstraintsUpdated = "constraints_updated"
	// EventTypeConstraintsDeleted is recorded when subordinate constraints are deleted.
	EventTypeConstraintsDeleted = "constraints_deleted"
	// EventTypeClaimsUpdated is recorded when subordinate additional claims are updated.
	EventTypeClaimsUpdated = "claims_updated"
	// EventTypeClaimDeleted is recorded when a subordinate additional claim is deleted.
	EventTypeClaimDeleted = "claim_deleted"
	// EventTypeLifetimeUpdated is recorded when subordinate lifetime is updated.
	EventTypeLifetimeUpdated = "lifetime_updated"
	// SubordinateEventTypeJWKSRefreshed is the legacy subordinate-history
	// event name for the periodic JWKS refresher (the audit log uses
	// EventTypeJWKSRefreshed = "subordinate_jwks_refreshed" instead).
	SubordinateEventTypeJWKSRefreshed = "jwks_refreshed"
	// SubordinateEventTypeJWKSUpdateTriggered is the legacy subordinate-history
	// event name for the federation_jwks_update_trigger_endpoint.
	SubordinateEventTypeJWKSUpdateTriggered = "jwks_update_triggered"
	// SubordinateEventTypeJWKSUpdated is the legacy subordinate-history event
	// name for the federation_jwks_update_endpoint.
	SubordinateEventTypeJWKSUpdated = "jwks_updated"
)

// SubordinateEvent stores an event related to a subordinate.
type SubordinateEvent struct {
	ID            uint           `gorm:"primarykey" json:"id"`
	CreatedAt     int            `json:"created_at"`
	UpdatedAt     int            `json:"updated_at"`
	DeletedAt     gorm.DeletedAt `gorm:"index" json:"-"`
	SubordinateID uint           `gorm:"index" json:"subordinate_id"`
	Timestamp     int64          `gorm:"index" json:"timestamp"`
	Type          string         `gorm:"index" json:"type"`
	Status        *string        `json:"status,omitempty"`
	Message       *string        `json:"message,omitempty"`
	Actor         *string        `json:"actor,omitempty"`
}
