package storage

import (
	"fmt"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/go-oidfed/lighthouse/storage/model"
)

func TestAuthorityHintsStoragePatchRename(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", url.PathEscape(t.Name()))
	store, err := NewStorage(Config{Driver: DriverSQLite, DSN: dsn})
	require.NoError(t, err)
	s := store.AuthorityHintsStorage()

	create := func(entityID string) {
		t.Helper()
		_, err := s.Create(model.AddAuthorityHint{EntityID: entityID})
		require.NoError(t, err)
	}
	create("https://a.example")
	create("https://b.example")

	newID := "https://a-renamed.example"
	t.Run("RenameSuccess", func(t *testing.T) {
		item, err := s.Patch("https://a.example", map[string]any{"entity_id": newID})
		require.NoError(t, err)
		require.Equal(t, newID, item.EntityID)
		item, err = s.Get(newID)
		require.NoError(t, err)
		require.Equal(t, newID, item.EntityID)
	})

	t.Run("RenameOntoExistingConflicts", func(t *testing.T) {
		target := model.AlreadyExistsError("")
		_, err := s.Patch("https://b.example", map[string]any{"entity_id": newID})
		require.Error(t, err)
		require.ErrorAs(t, err, &target)
	})

	t.Run("EmptyIDRejected", func(t *testing.T) {
		target := model.ValidationError("")
		_, err := s.Patch("https://b.example", map[string]any{"entity_id": ""})
		require.Error(t, err)
		require.ErrorAs(t, err, &target)
	})

	t.Run("NullIDRejected", func(t *testing.T) {
		target := model.ValidationError("")
		_, err := s.Patch("https://b.example", map[string]any{"entity_id": nil})
		require.Error(t, err)
		require.ErrorAs(t, err, &target)
	})

	t.Run("UnrelatedPatchLeavesEntityID", func(t *testing.T) {
		item, err := s.Patch("https://b.example", map[string]any{"description": "d"})
		require.NoError(t, err)
		require.Equal(t, "https://b.example", item.EntityID)
	})
}
