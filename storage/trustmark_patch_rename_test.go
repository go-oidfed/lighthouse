package storage

import (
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
