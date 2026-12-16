package lighthouse

import (
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// enrollmentMessage builds the audit message for an enrollment event. The
// entity types are appended when known, e.g. "enrolled as openid_provider".
func enrollmentMessage(action string, entityTypes []string) string {
	if len(entityTypes) == 0 {
		return action
	}
	return action + " as " + strings.Join(entityTypes, ", ")
}

// recordEnrollmentEvent records a best-effort audit entry for an enrollment or
// join request. The entry is attributed to the enrolling entity and written
// with no HTTP request context (matching the other background/system audit
// entries). A nil audit store or an audit write failure never affects the
// enrollment result.
func (fed *LightHouse) recordEnrollmentEvent(
	store model.SubordinateStorageBackend,
	entityID, eventType string,
	entityTypes []string,
	action string,
) {
	if fed.storages.AuditLog == nil {
		return
	}
	var resourceID string
	info, err := store.Get(entityID)
	if err != nil {
		log.Warn().Err(err).Str("entity_id", entityID).Msg("failed to look up subordinate for enrollment audit event")
	}
	if info != nil {
		resourceID = strconv.FormatUint(uint64(info.ID), 10)
	}
	if err := fed.storages.AuditLog.Add(
		model.AdminEvent{
			Timestamp:      nowUnix(),
			Type:           eventType,
			ResourceType:   "subordinate",
			ResourceID:     resourceID,
			EntityID:       entityID,
			AuthMethod:     model.AuthMethodNone,
			Actor:          "",
			Outcome:        model.OutcomeSuccess,
			Message:        enrollmentMessage(action, entityTypes),
			PrivilegeGroup: "subordinates",
		},
	); err != nil {
		log.Warn().Err(err).Str("type", eventType).Msg("failed to record enrollment audit event")
	}
}
