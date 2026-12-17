package lighthouse

import (
	"fmt"
	"strings"
	"time"

	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lib/cache"
	"github.com/go-oidfed/lib/jwx"
	"github.com/pkg/errors"
	"github.com/rs/zerolog/log"

	"github.com/go-oidfed/lighthouse/internal"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// Sentinel errors for RefreshSubordinateJWKSFromEC, used by callers (e.g. the
// jwks_update_trigger endpoint handler) to map failures to the appropriate
// HTTP status and OAuth error code. They are matched with errors.Is.
var (
	// errECFetchFailed is returned when the subordinate's Entity Configuration
	// could not be fetched or is malformed (e.g. missing exp). This is an
	// upstream failure and maps to 502 server_error.
	errECFetchFailed = errors.New("failed to fetch entity configuration")
	// errECSignatureFailed is returned when the fetched Entity Configuration's
	// signature cannot be verified against the subordinate's currently stored
	// JWKS. This is an authenticity failure and maps to 401 invalid_client.
	errECSignatureFailed = errors.New("entity configuration signature verification failed")
	// errECExpired is returned when the fetched Entity Configuration is not
	// time-valid (issued in the future or already expired). An expired EC must
	// never be accepted. This maps to 502 server_error like other stale EC
	// content.
	errECExpired = errors.New("entity configuration is not time-valid")
)

// recordSubordinateAuditSystemEvent records a background (system) event in the
// admin audit log: the JWKS refresher family. actor is the subordinate entity
// id and auth_method is system. Audit-write failures are logged, never
// propagated to callers.
func recordSubordinateAuditSystemEvent(
	store model.AdminEventStore,
	eventType, message, resourceID, entityID string,
	unix int64,
) {
	if store == nil {
		return
	}
	if err := store.Add(
		model.AdminEvent{
			Timestamp:      unix,
			Type:           eventType,
			ResourceType:   "subordinate",
			ResourceID:     resourceID,
			EntityID:       entityID,
			Actor:          entityID,
			AuthMethod:     model.AuthMethodSystem,
			Message:        message,
			PrivilegeGroup: "subordinates",
		},
	); err != nil {
		log.Warn().Err(err).Str("type", eventType).Msg("failed to record admin audit event")
	}
}

// subordinateJWKSRefreshStorage adapts model.SubordinateStorageBackend to the
// oidfed.SubordinateJWKSRefreshStorage interface used by the refresher.
type subordinateJWKSRefreshStorage struct {
	store       model.SubordinateStorageBackend
	auditStore  model.AdminEventStore
	eventsStore model.SubordinateEventStore
}

// NewSubordinateJWKSRefreshStorage creates an adapter over the subordinate
// storage backend that also records subordinate_jwks_refreshed audit events
// (and the legacy subordinate history event) when the JWKS change.
func NewSubordinateJWKSRefreshStorage(
	store model.SubordinateStorageBackend, auditStore model.AdminEventStore, eventsStore model.SubordinateEventStore,
) oidfed.SubordinateJWKSRefreshStorage {
	return &subordinateJWKSRefreshStorage{
		store:       store,
		auditStore:  auditStore,
		eventsStore: eventsStore,
	}
}

func (a *subordinateJWKSRefreshStorage) ListEnabled() ([]oidfed.SubordinateJWKSInfo, error) {
	infos, err := a.store.ListEnabledForJWKSRefresh()
	if err != nil {
		return nil, err
	}
	out := make([]oidfed.SubordinateJWKSInfo, 0, len(infos))
	for i := range infos {
		info := &infos[i]
		out = append(
			out, oidfed.SubordinateJWKSInfo{
				EntityID:         info.EntityID,
				EnableJWKSUpdate: info.EnableJWKSUpdate,
				JWKSPollInterval: pollIntervalPtr(info.JWKSPollInterval),
				JWKS:             info.JWKS.Keys,
			},
		)
	}
	return out, nil
}

func (a *subordinateJWKSRefreshStorage) Get(entityID string) (*oidfed.SubordinateJWKSInfo, error) {
	info, err := a.store.Get(entityID)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, nil
	}
	return &oidfed.SubordinateJWKSInfo{
		EntityID:         info.EntityID,
		EnableJWKSUpdate: info.EnableJWKSUpdate,
		JWKSPollInterval: pollIntervalPtr(info.JWKSPollInterval),
		JWKS:             info.JWKS.Keys,
	}, nil
}

// pollIntervalPtr converts the stored int64 poll interval into the *int64 the
// refresher expects. 0 (the unset sentinel) maps to nil so the refresher
// derives the interval from the Entity Configuration expiration time.
func pollIntervalPtr(v int64) *int64 {
	if v <= 0 {
		return nil
	}
	return &v
}

func (a *subordinateJWKSRefreshStorage) UpdateJWKS(entityID string, jwks jwx.JWKS) error {
	if err := a.store.UpdateJWKSByEntityID(entityID, model.NewJWKS(jwks)); err != nil {
		return err
	}
	_ = cache.Delete(internal.SubordinateStatementCacheKey(entityID))
	if a.auditStore != nil || a.eventsStore != nil {
		info, err := a.store.Get(entityID)
		if err != nil || info == nil {
			return err
		}
		recordSubordinateAuditSystemEvent(
			a.auditStore,
			model.EventTypeJWKSRefreshed,
			"",
			fmt.Sprintf("%d", info.ID),
			info.EntityID,
			nowUnix(),
		)
		if a.eventsStore != nil {
			if err := a.eventsStore.Add(
				model.SubordinateEvent{
					SubordinateID: info.ID,
					Timestamp:     nowUnix(),
					Type:          model.SubordinateEventTypeJWKSRefreshed,
				},
			); err != nil {
				log.Warn().Err(err).Str("entity_id", entityID).Msg("failed to record jwks_refreshed event")
			}
		}
	}
	return nil
}

// RefreshSubordinateJWKSFromEC fetches the subordinate's Entity Configuration
// and updates the stored JWKS if it changed. It returns whether the JWKS changed.
//
// The subordinate must exist and have a status of Active or Pending (not
// Blocked or Inactive). The EC signature is verified against the currently
// stored JWKS.
func (fed *LightHouse) RefreshSubordinateJWKSFromEC(entityID string) (changed bool, err error) {
	store := fed.storages.Subordinates
	if store == nil {
		return false, errors.New("subordinate storage not available")
	}
	info, err := store.Get(entityID)
	if err != nil {
		return false, err
	}
	if info == nil {
		return false, errors.Errorf("subordinate %s not found", entityID)
	}
	if info.Status == model.StatusBlocked {
		return false, errors.Errorf("subordinate %s is blocked", entityID)
	}
	if info.Status == model.StatusInactive {
		return false, errors.Errorf("subordinate %s is inactive", entityID)
	}

	ec, err := oidfed.GetEntityConfiguration(entityID)
	if err != nil {
		return false, errors.Wrap(errECFetchFailed, err.Error())
	}
	// An Entity Configuration must be self-issued for the subordinate we are
	// refreshing: both `iss` and `sub` must equal the expected entity ID.
	// Rejecting a mismatched document prevents adopting a JWKS whose issuer
	// is not the subordinate.
	if ec.Issuer != entityID || ec.Subject != entityID {
		return false, errors.Wrap(errECFetchFailed,
			fmt.Sprintf("EC issuer/subject (%q/%q) do not match expected entity id %q",
				ec.Issuer, ec.Subject, entityID))
	}
	if ec.ExpiresAt.IsZero() || ec.ExpiresAt.Unix() == 0 {
		return false, errors.Wrap(errECFetchFailed, "exp is required")
	}
	// An Entity Configuration that is not yet valid or already expired must
	// never be accepted.
	if !ec.TimeValid() {
		return false, errors.Wrap(errECExpired,
			fmt.Sprintf("iat=%v exp=%v", ec.IssuedAt.Time, ec.ExpiresAt.Time))
	}

	// Verify the EC signature against the currently stored JWKS, using only
	// non-expired keys. An expired key must never be used to verify an Entity
	// Configuration: the subordinate must publish its new key signed with a
	// still-valid old key before the old key expires.
	if info.JWKS.Keys.Set != nil && info.JWKS.Keys.Len() > 0 {
		storedKeys := info.JWKS.Keys.WithoutExpired(time.Now())
		if storedKeys.Set == nil || storedKeys.Len() == 0 {
			return false, errors.Wrap(errECSignatureFailed, "all stored keys are expired")
		}
		if !ec.Verify(storedKeys) {
			return false, errors.Wrap(errECSignatureFailed, "against stored JWKS")
		}
	}

	oldKIDs := oidfed.ExtractKIDs(info.JWKS.Keys)
	newKIDs := oidfed.ExtractKIDs(ec.JWKS)
	changed, added, removed := oidfed.HasJWKSChanged(oldKIDs, newKIDs)
	if !changed {
		return false, nil
	}

	if err := store.UpdateJWKSByEntityID(entityID, model.NewJWKS(ec.JWKS)); err != nil {
		return false, errors.Wrap(err, "failed to update stored JWKS")
	}
	_ = cache.Delete(internal.SubordinateStatementCacheKey(entityID))
	message := ""
	if m := strPtrOrNil(addedRemovedMsg(added, removed)); m != nil {
		message = *m
	}
	recordSubordinateAuditSystemEvent(
		fed.storages.AuditLog,
		model.EventTypeJWKSRefreshed,
		message,
		fmt.Sprintf("%d", info.ID),
		info.EntityID,
		nowUnix(),
	)
	if fed.storages.SubordinateEvents != nil {
		if err := fed.storages.SubordinateEvents.Add(
			model.SubordinateEvent{
				SubordinateID: info.ID,
				Timestamp:     nowUnix(),
				Type:          model.SubordinateEventTypeJWKSRefreshed,
				Message:       strPtrOrNil(addedRemovedMsg(added, removed)),
			},
		); err != nil {
			log.Warn().Err(err).Str("entity_id", entityID).Msg("failed to record jwks_refreshed event")
		}
	}
	log.Info().
		Str("entity_id", entityID).
		Strs("added", added).
		Strs("removed", removed).
		Msg("subordinate JWKS refreshed from EC")
	return true, nil
}

// notifySubordinateJWKSRefresher tells the subordinate JWKS refresher to
// reconcile its polling set for the given entity. No-op if the refresher is
// not running.
func (fed *LightHouse) notifySubordinateJWKSRefresher(entityID string) {
	if fed.subordinateJWKSRefresher == nil {
		return
	}
	if err := fed.subordinateJWKSRefresher.Update(entityID); err != nil {
		log.Debug().Err(err).Str("entity_id", entityID).
			Msg("subordinate JWKS refresher update notification failed")
	}
}

func nowUnix() int64 { return time.Now().Unix() }

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func addedRemovedMsg(added, removed []string) string {
	var parts []string
	if len(added) > 0 {
		parts = append(parts, "added: "+strings.Join(added, ", "))
	}
	if len(removed) > 0 {
		parts = append(parts, "removed: "+strings.Join(removed, ", "))
	}
	return strings.Join(parts, "; ")
}

// SetupSubordinateJWKSRefresher builds and starts the subordinate JWKS
// refresher from storage. The returned refresher must be stopped on shutdown.
func SetupSubordinateJWKSRefresher(
	store model.SubordinateStorageBackend, auditStore model.AdminEventStore, eventsStore model.SubordinateEventStore,
) (*oidfed.SubordinateJWKSRefresher, error) {
	adapter := NewSubordinateJWKSRefreshStorage(store, auditStore, eventsStore)
	refresher, err := oidfed.NewSubordinateJWKSRefresher(adapter, oidfed.GetEntityConfiguration)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create subordinate JWKS refresher")
	}
	if err := refresher.Start(); err != nil {
		return nil, errors.Wrap(err, "failed to start subordinate JWKS refresher")
	}
	enabled, _ := adapter.ListEnabled()
	log.Info().Int("count", len(enabled)).Msg("subordinate JWKS refresher started")
	return refresher, nil
}
