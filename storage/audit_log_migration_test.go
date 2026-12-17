package storage

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// TestMigrateAuditLogEntityIDs verifies the boot backfill derives entity_id
// from data_before/data_after snapshots (after preferred), ignores rows
// without usable snapshots, and is idempotent.
func TestMigrateAuditLogEntityIDs(t *testing.T) {
	db := newMigrateTestDB(t, "")
	require.NoError(t, db.AutoMigrate(&model.AdminEvent{}))

	rows := []model.AdminEvent{
		{
			Timestamp:  1,
			Type:       model.EventTypeDeleted,
			DataBefore: json.RawMessage(`{"entity_id":"https://before.example"}`),
			DataAfter:  json.RawMessage(`null`),
		},
		{
			Timestamp:  2,
			Type:       model.EventTypeUpdated,
			DataBefore: json.RawMessage(`{"entity_id":"https://before-other.example"}`),
			DataAfter:  json.RawMessage(`{"entity_id":"https://after.example"}`),
		},
		{
			Timestamp:  3,
			Type:       model.EventTypeCreated,
			DataBefore: json.RawMessage(`not json`),
			DataAfter:  json.RawMessage(`null`),
		},
		{
			Timestamp:  4,
			Type:       model.EventTypeUpdated,
			DataBefore: json.RawMessage(`{"unrelated":true}`),
			DataAfter:  json.RawMessage(`{"entity_id":"https://after4.example"}`),
		},
		{
			Timestamp: 5,
			Type:      model.EventTypeCreated,
		},
	}
	for i := range rows {
		require.NoError(t, db.Create(&rows[i]).Error)
	}

	require.NoError(t, migrateAuditLogEntityIDs(db))

	var filled []model.AdminEvent
	require.NoError(t, db.Order("id ASC").Find(&filled).Error)
	require.Len(t, filled, len(rows))

	want := []string{
		"https://before.example",
		"https://after.example",
		"",
		"https://after4.example",
		"",
	}
	for i := range want {
		require.Equal(t, want[i], filled[i].EntityID, "row %d", i)
	}

	// Second run is a no-op (rows without entity_id snapshots are never
	// filled; rows already filled are not re-read).
	require.NoError(t, migrateAuditLogEntityIDs(db))
	var again []model.AdminEvent
	require.NoError(t, db.Order("id ASC").Find(&again).Error)
	for i := range want {
		require.Equal(t, want[i], again[i].EntityID, "row %d after second run", i)
	}
}
