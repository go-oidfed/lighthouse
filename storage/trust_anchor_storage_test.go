package storage

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/go-oidfed/lighthouse/storage/model"
)

func boolPtr(b bool) *bool    { return &b }
func int64Ptr(i int64) *int64 { return &i }

func firstKeyID(t *testing.T, jwks model.JWKS) string {
	t.Helper()
	k, ok := jwks.Keys.Key(0)
	require.True(t, ok)
	kid, ok := k.KeyID()
	require.True(t, ok)
	return kid
}

// TestTrustAnchorStorage_UpdateReplacesPinnedJWKS guards against a regression
// where replacing a trust anchor's pinned keys deleted the old JWKS row while
// the trust anchor still referenced it, which foreign key enforcement refuses.
func TestTrustAnchorStorage_UpdateReplacesPinnedJWKS(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	taStore := NewTrustAnchorStorage(store.DB())

	const entityID = "https://ta.example.org"
	oldJWKS := testOwnerJWKS(t)
	_, err := taStore.Create(model.AddTrustAnchor{EntityID: entityID, JWKS: &oldJWKS})
	require.NoError(t, err)

	newJWKS := testOwnerJWKS(t)
	updated, err := taStore.Update(
		entityID, model.AddTrustAnchor{EntityID: entityID, JWKS: &newJWKS, EnableJWKSUpdate: true},
	)
	require.NoError(t, err)
	require.True(t, updated.EnableJWKSUpdate)
	require.Equal(t, firstKeyID(t, newJWKS), firstKeyID(t, updated.JWKS))

	var rows int64
	require.NoError(t, store.DB().Model(&model.JWKS{}).Count(&rows).Error)
	require.EqualValues(t, 1, rows, "the old JWKS row is deleted")
}

// TestTrustAnchorStorage_PatchReplacesPinnedJWKS is the v2 PATCH counterpart of
// TestTrustAnchorStorage_UpdateReplacesPinnedJWKS.
func TestTrustAnchorStorage_PatchReplacesPinnedJWKS(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	taStore := NewTrustAnchorStorage(store.DB())

	const entityID = "https://ta.example.org"
	oldJWKS := testOwnerJWKS(t)
	_, err := taStore.Create(model.AddTrustAnchor{EntityID: entityID, JWKS: &oldJWKS})
	require.NoError(t, err)

	newJWKS := testOwnerJWKS(t)
	updated, err := taStore.Patch(entityID, model.PatchTrustAnchor{JWKS: &newJWKS})
	require.NoError(t, err)
	require.Equal(t, firstKeyID(t, newJWKS), firstKeyID(t, updated.JWKS))

	var rows int64
	require.NoError(t, store.DB().Model(&model.JWKS{}).Count(&rows).Error)
	require.EqualValues(t, 1, rows, "the old JWKS row is deleted")
}

// TestTrustAnchorStorage_PatchClearsJWKS detaches a linked JWKS (jwks_id ->
// NULL) and permanently deletes the JWKS row without a FK failure.
func TestTrustAnchorStorage_PatchClearsJWKS(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	taStore := NewTrustAnchorStorage(store.DB())

	const entityID = "https://ta.example.org"
	jwks := testOwnerJWKS(t)
	created, err := taStore.Create(model.AddTrustAnchor{EntityID: entityID, JWKS: &jwks})
	require.NoError(t, err)
	require.NotNil(t, created.JWKSID)

	empty := model.JWKS{}
	updated, err := taStore.Patch(entityID, model.PatchTrustAnchor{JWKS: &empty})
	require.NoError(t, err)
	require.Nil(t, updated.JWKSID, "an empty jwks clears the link")

	var rows int64
	require.NoError(t, store.DB().Model(&model.JWKS{}).Count(&rows).Error)
	require.EqualValues(t, 0, rows, "the cleared JWKS row is deleted")
}

// TestTrustAnchorStorage_DeletePinned deletes a trust anchor with pinned keys,
// which foreign key enforcement refused while the soft-deleted trust anchor
// row still referenced its JWKS, and re-creates it (the reactivation path).
func TestTrustAnchorStorage_DeletePinned(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	taStore := NewTrustAnchorStorage(store.DB())

	const entityID = "https://ta.example.org"
	jwks := testOwnerJWKS(t)
	_, err := taStore.Create(model.AddTrustAnchor{EntityID: entityID, JWKS: &jwks})
	require.NoError(t, err)

	require.NoError(t, taStore.Delete(entityID))
	_, err = taStore.Get(entityID)
	require.ErrorAs(t, err, new(model.NotFoundError))
	var rows int64
	require.NoError(t, store.DB().Model(&model.JWKS{}).Count(&rows).Error)
	require.EqualValues(t, 0, rows, "the JWKS row is deleted")

	again := testOwnerJWKS(t)
	recreated, err := taStore.Create(model.AddTrustAnchor{EntityID: entityID, JWKS: &again, EnableJWKSUpdate: true})
	require.NoError(t, err)
	require.True(t, recreated.EnableJWKSUpdate)
	require.NotNil(t, recreated.JWKSID)
	require.Equal(t, firstKeyID(t, again), firstKeyID(t, recreated.JWKS))

	// Deleting by numeric ID works the same way.
	require.NoError(t, taStore.Delete(fmt.Sprint(recreated.ID)))
	_, err = taStore.Get(entityID)
	require.ErrorAs(t, err, new(model.NotFoundError))
}

// failJWKS makes every insert into the JWKS table fail, or every delete
// from it when onDelete is set.
func failJWKS(t *testing.T, db *gorm.DB, onDelete bool) {
	t.Helper()
	fail := func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "JWKS" {
			_ = tx.AddError(errors.New("forced JWKS failure"))
		}
	}
	if onDelete {
		require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register("test:fail_jwks", fail))
		return
	}
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:fail_jwks", fail))
}

// TestTrustAnchorStorage_UpdateIsAtomic forces the JWKS replacement to fail:
// the trust anchor row must be left as it was, not half updated.
func TestTrustAnchorStorage_UpdateIsAtomic(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	taStore := NewTrustAnchorStorage(store.DB())

	const entityID = "https://ta.example.org"
	oldJWKS := testOwnerJWKS(t)
	_, err := taStore.Create(model.AddTrustAnchor{EntityID: entityID, JWKS: &oldJWKS, KeyPollInterval: 60})
	require.NoError(t, err)

	// Deleting the old JWKS row is the last step of the replacement.
	failJWKS(t, store.DB(), true)
	newJWKS := testOwnerJWKS(t)
	_, err = taStore.Update(entityID, model.AddTrustAnchor{
		EntityID: entityID, JWKS: &newJWKS, EnableJWKSUpdate: true, KeyPollInterval: 600,
	})
	require.Error(t, err)

	got, err := taStore.Get(entityID)
	require.NoError(t, err)
	require.False(t, got.EnableJWKSUpdate, "refresh stays off")
	require.EqualValues(t, 60, got.KeyPollInterval)
	require.Equal(t, firstKeyID(t, oldJWKS), firstKeyID(t, got.JWKS), "the old keys stay")
}

// TestTrustAnchorStorage_PatchIsAtomic forces the JWKS replacement to fail
// during a PATCH: the trust anchor row must be left as it was.
func TestTrustAnchorStorage_PatchIsAtomic(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	taStore := NewTrustAnchorStorage(store.DB())

	const entityID = "https://ta.example.org"
	oldJWKS := testOwnerJWKS(t)
	_, err := taStore.Create(model.AddTrustAnchor{EntityID: entityID, JWKS: &oldJWKS, KeyPollInterval: 60})
	require.NoError(t, err)

	failJWKS(t, store.DB(), true)
	newJWKS := testOwnerJWKS(t)
	_, err = taStore.Patch(entityID, model.PatchTrustAnchor{
		JWKS: &newJWKS, EnableJWKSUpdate: boolPtr(true), KeyPollInterval: int64Ptr(600),
	})
	require.Error(t, err)

	got, err := taStore.Get(entityID)
	require.NoError(t, err)
	require.False(t, got.EnableJWKSUpdate, "refresh stays off")
	require.EqualValues(t, 60, got.KeyPollInterval)
	require.Equal(t, firstKeyID(t, oldJWKS), firstKeyID(t, got.JWKS), "the old keys stay")
}

// TestTrustAnchorStorage_ReactivationIsAtomic re-creates a deleted trust
// anchor while the JWKS insert fails: it must stay deleted.
func TestTrustAnchorStorage_ReactivationIsAtomic(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	taStore := NewTrustAnchorStorage(store.DB())

	const entityID = "https://ta.example.org"
	_, err := taStore.Create(model.AddTrustAnchor{EntityID: entityID})
	require.NoError(t, err)
	require.NoError(t, taStore.Delete(entityID))

	failJWKS(t, store.DB(), false)
	jwks := testOwnerJWKS(t)
	_, err = taStore.Create(model.AddTrustAnchor{EntityID: entityID, JWKS: &jwks, EnableJWKSUpdate: true})
	require.Error(t, err)
	_, err = taStore.Get(entityID)
	require.ErrorAs(t, err, new(model.NotFoundError), "a failed reactivation leaves the trust anchor deleted")
}
