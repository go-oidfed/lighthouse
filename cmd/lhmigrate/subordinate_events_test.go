package main

import (
	"fmt"
	"testing"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

func newMigrateEventsStorage(t *testing.T) *storage.Storage {
	t.Helper()
	store, err := storage.NewStorage(
		storage.Config{
			Driver: storage.DriverSQLite,
			DSN:    fmt.Sprintf("file:evmig-%s?mode=memory&cache=shared", t.Name()),
		},
	)
	if err != nil {
		t.Fatalf("create storage: %v", err)
	}
	return store
}

// TestAuditTypeMapping verifies the subordinate-event type -> audit-log type
// mapping table.
func TestAuditTypeMapping(t *testing.T) {
	cases := []struct{ in, want string }{
		{model.EventTypeCreated, "created"},
		{model.EventTypeUpdated, "updated"},
		{model.EventTypeStatusUpdated, "subordinate_status_replaced"},
		{model.EventTypeJWKAdded, "subordinate_jwks_created"},
		{model.EventTypeJWKRemoved, "subordinate_jwks_deleted"},
		{model.EventTypeJWKSReplaced, "subordinate_jwks_replaced"},
		{model.EventTypeMetadataUpdated, "subordinate_metadata_updated"},
		{model.EventTypeMetadataDeleted, "subordinate_metadata_deleted"},
		{model.EventTypePolicyUpdated, "subordinate_metadata_policy_updated"},
		{model.EventTypeConstraintsUpdated, "subordinate_constraints_updated"},
		{model.EventTypeClaimsUpdated, "subordinate_additional_claims_updated"},
		{model.EventTypeClaimDeleted, "subordinate_additional_claims_deleted"},
		{model.EventTypeLifetimeUpdated, "subordinate_lifetime_updated"},
		{model.SubordinateEventTypeJWKSRefreshed, model.EventTypeJWKSRefreshed},
		{model.SubordinateEventTypeJWKSUpdateTriggered, model.EventTypeJWKSUpdateTriggered},
		{model.SubordinateEventTypeJWKSUpdated, model.EventTypeJWKSUpdated},
		{"mystery_type", "mystery_type"},
	}
	for _, tc := range cases {
		if got := auditTypeForSubordinateEvent(tc.in); got != tc.want {
			t.Errorf("auditTypeForSubordinateEvent(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestMigrateSubordinateEvents migrates seeded subordinate events into the
// audit log, verifies the mapping and that the source rows are deleted when
// keepSource is false (so a re-run is a no-op).
func TestMigrateSubordinateEvents(t *testing.T) {
	store := newMigrateEventsStorage(t)
	evStore := store.SubordinateEventsStorage()

	subs := store.SubordinateStorage()
	if err := subs.Add(model.ExtendedSubordinateInfo{
		BasicSubordinateInfo: model.BasicSubordinateInfo{EntityID: "https://sub-1.example", Status: model.StatusActive},
	}); err != nil {
		t.Fatalf("seed subordinate 1: %v", err)
	}
	if err := subs.Add(model.ExtendedSubordinateInfo{
		BasicSubordinateInfo: model.BasicSubordinateInfo{EntityID: "https://sub-2.example", Status: model.StatusActive},
	}); err != nil {
		t.Fatalf("seed subordinate 2: %v", err)
	}
	// Soft-deleted subordinates keep their row, so removed entities still
	// resolve to their entity id.
	if err := subs.Delete("https://sub-2.example"); err != nil {
		t.Fatalf("soft-delete subordinate 2: %v", err)
	}

	events := []model.SubordinateEvent{
		{SubordinateID: 1, Timestamp: 1000, Type: model.EventTypeCreated, Actor: new("admin")},
		{SubordinateID: 2, Timestamp: 2000, Type: model.EventTypeStatusUpdated},
		{SubordinateID: 99, Timestamp: 3000, Type: model.SubordinateEventTypeJWKSRefreshed},
		{SubordinateID: 1, Timestamp: 4000, Type: model.EventTypeClaimDeleted, Message: new("claim ID: 7")},
	}
	for _, e := range events {
		if err := evStore.Add(e); err != nil {
			t.Fatalf("seed event: %v", err)
		}
	}

	n, err := migrateSubordinateEvents(store.DB(), false)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if n != len(events) {
		t.Fatalf("migrated = %d, want %d", n, len(events))
	}

	audit := store.AuditLogStorage()
	got, total, err := audit.List(model.AuditLogQueryOpts{})
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if total != int64(len(events)) {
		t.Fatalf("audit total = %d, want %d", total, len(events))
	}
	byType := make(map[string]model.AdminEvent)
	for _, e := range got {
		byType[e.Type] = e
	}

	created, ok := byType["created"]
	if !ok {
		t.Fatalf("migrated entries missing 'created': %+v", byType)
	}
	if created.ResourceType != "subordinate" || created.ResourceID != "1" || created.Actor != "admin" {
		t.Errorf("created entry wrong: %+v", created)
	}
	if created.EntityID != "https://sub-1.example" {
		t.Errorf("created entity_id = %q, want https://sub-1.example", created.EntityID)
	}
	if created.AuthMethod != model.AuthMethodBasic {
		t.Errorf("created auth_method = %q, want basic", created.AuthMethod)
	}
	if created.Outcome != model.OutcomeSuccess {
		t.Errorf("created outcome = %q, want success", created.Outcome)
	}

	if e := byType["subordinate_status_replaced"]; e.ResourceID != "2" || e.EntityID != "https://sub-2.example" {
		t.Errorf("status entry wrong (want resource_id 2 and soft-deleted entity id): %+v", e)
	}
	if e := byType["subordinate_jwks_refreshed"]; e.AuthMethod != model.AuthMethodSystem || e.EntityID != "" {
		t.Errorf("jwks_refreshed entry wrong (want system auth, unknown id omitted entity_id): %+v", e)
	}
	if e := byType["subordinate_additional_claims_deleted"]; e.Message != "claim ID: 7" || e.EntityID != "https://sub-1.example" {
		t.Errorf("claim entry wrong: %+v", e)
	}

	// Source rows deleted -> a re-run migrates nothing.
	var remaining []model.SubordinateEvent
	if err := store.DB().Find(&remaining).Error; err != nil {
		t.Fatalf("count source: %v", err)
	}
	if len(remaining) != 0 {
		t.Errorf("source rows remaining = %d, want 0", len(remaining))
	}
	n2, err := migrateSubordinateEvents(store.DB(), false)
	if err != nil {
		t.Fatalf("re-migrate: %v", err)
	}
	if n2 != 0 {
		t.Errorf("re-migrate = %d, want 0 (idempotent)", n2)
	}
}

// TestMigrateSubordinateEventsKeepSource verifies --keep-source leaves the
// source rows intact (deployments that keep both admin API versions).
func TestMigrateSubordinateEventsKeepSource(t *testing.T) {
	store := newMigrateEventsStorage(t)
	evStore := store.SubordinateEventsStorage()
	if err := evStore.Add(
		model.SubordinateEvent{SubordinateID: 5, Timestamp: 900, Type: model.EventTypeStatusUpdated},
	); err != nil {
		t.Fatalf("seed event: %v", err)
	}

	n, err := migrateSubordinateEvents(store.DB(), true)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if n != 1 {
		t.Fatalf("migrated = %d, want 1", n)
	}
	var remaining []model.SubordinateEvent
	if err := store.DB().Find(&remaining).Error; err != nil {
		t.Fatalf("count source: %v", err)
	}
	if len(remaining) != 1 {
		t.Errorf("source rows remaining = %d, want 1 (kept)", len(remaining))
	}
	got, total, err := store.AuditLogStorage().List(model.AuditLogQueryOpts{})
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if total != 1 || got[0].Type != "subordinate_status_replaced" {
		t.Errorf("audit after keep-source migration wrong: total=%d %+v", total, got)
	}
}
