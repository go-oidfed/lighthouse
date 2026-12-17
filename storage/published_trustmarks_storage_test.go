package storage

import (
	"fmt"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// newPublishedTrustMarksTestStorage creates a unique in-memory SQLite database
// for published trust mark storage tests.
func newPublishedTrustMarksTestStorage(t *testing.T) *Storage {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", url.PathEscape(t.Name()))
	store, err := NewStorage(
		Config{
			Driver: DriverSQLite,
			DSN:    dsn,
		},
	)
	if err != nil {
		t.Fatalf("Failed to create storage: %v", err)
	}
	return store
}

func TestPublishedTrustMarksStoragePatchRename(t *testing.T) {
	s := newPublishedTrustMarksTestStorage(t)
	store := &PublishedTrustMarksStorage{db: s.DB()}

	createExternal := func(t *testing.T, typ string) {
		t.Helper()
		item, err := store.Create(model.AddTrustMark{
			TrustMarkType:   typ,
			TrustMarkIssuer: "https://issuer.example",
			Refresh:         true,
		})
		require.NoError(t, err)
		require.Equal(t, typ, item.TrustMarkType)
	}

	createExternal(t, "https://tm.example/a")
	createExternal(t, "https://tm.example/b")

	newType := "https://tm.example/a-renamed"
	t.Run("RenameSuccess", func(t *testing.T) {
		item, err := store.Patch("https://tm.example/a", model.UpdateTrustMark{TrustMarkType: &newType})
		require.NoError(t, err)
		require.Equal(t, newType, item.TrustMarkType)

		// Fetching by the new type finds the same record.
		item, err = store.Get(newType)
		require.NoError(t, err)
		require.Equal(t, newType, item.TrustMarkType)
	})

	t.Run("EmptyTypeKeepsCurrent", func(t *testing.T) {
		empty := ""
		item, err := store.Patch("https://tm.example/b", model.UpdateTrustMark{TrustMarkType: &empty})
		require.NoError(t, err)
		require.Equal(t, "https://tm.example/b", item.TrustMarkType)
	})

	t.Run("RenameOntoExistingTypeConflicts", func(t *testing.T) {
		target := model.AlreadyExistsError("")
		_, err := store.Patch("https://tm.example/b", model.UpdateTrustMark{TrustMarkType: &newType})
		require.Error(t, err)
		require.ErrorAs(t, err, &target)
	})

	t.Run("RenameToOwnCurrentTypeIsNoop", func(t *testing.T) {
		item, err := store.Patch(newType, model.UpdateTrustMark{TrustMarkType: &newType})
		require.NoError(t, err)
		require.Equal(t, newType, item.TrustMarkType)
	})

	t.Run("NilTypeLeavesTypeUntouched", func(t *testing.T) {
		// A PATCH without trust_mark_type must not modify the type.
		refresh := true
		item, err := store.Patch(newType, model.UpdateTrustMark{Refresh: &refresh})
		require.NoError(t, err)
		require.Equal(t, newType, item.TrustMarkType)
		require.True(t, item.Refresh)
	})
}
