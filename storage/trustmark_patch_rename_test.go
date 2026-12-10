package storage

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// These cover the v2 "PATCH renames the identity" extension for trust mark
// owners, issuers and types: a successful rename plus the 409-onto-collision
// path (surfaced as model.AlreadyExistsError).

func TestTrustMarkStorage_PatchOwnerRenameV2(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	owners := store.TrustMarkOwnersStorage()

	const idA = "https://owner-a.example.org"
	const idB = "https://owner-b.example.org"
	_, err := owners.Create(model.AddTrustMarkOwner{EntityID: idA, JWKS: testOwnerJWKS(t)})
	require.NoError(t, err)
	_, err = owners.Create(model.AddTrustMarkOwner{EntityID: idB, JWKS: testOwnerJWKS(t)})
	require.NoError(t, err)

	// Rename onto an existing entity_id → AlreadyExistsError.
	_, err = owners.Patch(idA, model.PatchTrustMarkOwner{EntityID: new(idB)})
	require.ErrorAs(t, err, new(model.AlreadyExistsError))

	// Rename to a free value succeeds and is persisted.
	renamed, err := owners.Patch(idA, model.PatchTrustMarkOwner{EntityID: new("https://owner-renamed.example.org")})
	require.NoError(t, err)
	require.Equal(t, "https://owner-renamed.example.org", renamed.EntityID)
	got, err := owners.Get("https://owner-renamed.example.org")
	require.NoError(t, err)
	require.Equal(t, "https://owner-renamed.example.org", got.EntityID)
}

func TestTrustMarkStorage_PatchIssuerRenameV2(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	issuers := store.TrustMarkIssuersStorage()

	const idA = "https://issuer-a.example.org"
	const idB = "https://issuer-b.example.org"
	_, err := issuers.Create(model.AddTrustMarkIssuer{Issuer: idA})
	require.NoError(t, err)
	_, err = issuers.Create(model.AddTrustMarkIssuer{Issuer: idB})
	require.NoError(t, err)

	_, err = issuers.Patch(idA, model.PatchTrustMarkIssuer{Issuer: new(idB)})
	require.ErrorAs(t, err, new(model.AlreadyExistsError))

	renamed, err := issuers.Patch(idA, model.PatchTrustMarkIssuer{Issuer: new("https://issuer-renamed.example.org")})
	require.NoError(t, err)
	require.Equal(t, "https://issuer-renamed.example.org", renamed.Issuer)
	got, err := issuers.Get("https://issuer-renamed.example.org")
	require.NoError(t, err)
	require.Equal(t, "https://issuer-renamed.example.org", got.Issuer)
}

func TestTrustMarkStorage_PatchTypeRenameV2(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	types := store.TrustMarkTypesStorage()

	_, err := types.Create(model.AddTrustMarkType{TrustMarkType: "type-a"})
	require.NoError(t, err)
	_, err = types.Create(model.AddTrustMarkType{TrustMarkType: "type-b"})
	require.NoError(t, err)

	_, err = types.Patch("type-a", model.PatchTrustMarkType{TrustMarkType: new("type-b")})
	require.ErrorAs(t, err, new(model.AlreadyExistsError))

	renamed, err := types.Patch("type-a", model.PatchTrustMarkType{TrustMarkType: new("type-renamed")})
	require.NoError(t, err)
	require.Equal(t, "type-renamed", renamed.TrustMarkType)
	got, err := types.Get("type-renamed")
	require.NoError(t, err)
	require.Equal(t, "type-renamed", got.TrustMarkType)
}

// TestTrustMarkTypesStorage_PatchDescriptionOnlyWithRelations guards against
// the regression where a description-only PATCH failed with
// "trust mark type already exists": the old gorm Save(item) upserted the
// fully-preloaded Owner/Issuers associations and re-INSERTED the type row,
// tripping the unique trust_mark_type index. Patch must only update the
// caller-changed scalar columns.
func TestTrustMarkTypesStorage_PatchDescriptionOnlyWithRelations(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	typesStore := store.TrustMarkTypesStorage()

	typ, err := typesStore.Create(model.AddTrustMarkType{TrustMarkType: "type-rel"})
	require.NoError(t, err)
	typeID := fmt.Sprintf("%d", typ.ID)

	// Give the type an owner and an issuer so both (has-one, many2many)
	// associations are present - the situation that previously broke Save.
	_, err = typesStore.CreateOwner(typeID, model.AddTrustMarkOwner{EntityID: "https://own.example.org", JWKS: testOwnerJWKS(t)})
	require.NoError(t, err)
	issuers := store.TrustMarkIssuersStorage()
	_, err = issuers.Create(model.AddTrustMarkIssuer{Issuer: "https://iss.example.org"})
	require.NoError(t, err)
	_, err = typesStore.SetIssuers(typeID, []model.AddTrustMarkIssuer{{Issuer: "https://iss.example.org"}})
	require.NoError(t, err)

	// Description-only PATCH must succeed despite preloaded associations.
	_, err = typesStore.Patch(typeID, model.PatchTrustMarkType{Description: new("updated description")})
	require.NoError(t, err)

	got, err := typesStore.Get(typeID)
	require.NoError(t, err)
	require.Equal(t, "updated description", got.Description)
	require.Equal(t, "type-rel", got.TrustMarkType)
	require.Len(t, got.Issuers, 1)
	require.NotNil(t, got.Owner)
}
