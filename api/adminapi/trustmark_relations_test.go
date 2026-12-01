package adminapi

import (
	"crypto/rand"
	"crypto/rsa"
	"strconv"
	"testing"

	"github.com/go-oidfed/lib/jwx"
	"github.com/lestrrat-go/jwx/v4/jwk"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// relationsTestJWKS builds a valid JWKS whose owner row satisfies the
// TrustMarkOwner->JWKS foreign key.
func relationsTestJWKS(t *testing.T) model.JWKS {
	t.Helper()
	sk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	pub, err := jwk.PublicKeyOf(sk)
	if err != nil {
		t.Fatalf("public key: %v", err)
	}
	if err := jwk.AssignKeyID(pub); err != nil {
		t.Fatalf("assign kid: %v", err)
	}
	set := jwx.NewJWKS()
	if err := set.AddKey(pub); err != nil {
		t.Fatalf("add key: %v", err)
	}
	return model.JWKS{Keys: set}
}

// TestTrustMarkRelations ensures the v2 response bodies carry their linked
// objects: a TrustMarkType returns trust_mark_issuers + trust_mark_owner, an
// owner returns trust_mark_types, and an issuer returns trust_mark_types.
func TestTrustMarkRelations(t *testing.T) {
	t.Parallel()
	store := newTestStorage(t)
	typesStore := store.TrustMarkTypesStorage()
	ownersStore := store.TrustMarkOwnersStorage()
	issuersStore := store.TrustMarkIssuersStorage()

	typ, err := typesStore.Create(model.AddTrustMarkType{TrustMarkType: "rel-type-1"})
	if err != nil {
		t.Fatalf("create type: %v", err)
	}
	typeID := strconv.FormatUint(uint64(typ.ID), 10)

	// Attach an owner (sets TrustMarkType.OwnerID).
	if _, err := typesStore.CreateOwner(typeID, model.AddTrustMarkOwner{
		EntityID: "https://rel-owner.example.org",
		JWKS:     relationsTestJWKS(t),
	}); err != nil {
		t.Fatalf("create owner: %v", err)
	}
	// Attach an issuer (many2many via trust_mark_type_issuers).
	if _, err := typesStore.SetIssuers(typeID, []model.AddTrustMarkIssuer{{Issuer: "https://rel-issuer.example.org"}}); err != nil {
		t.Fatalf("set issuers: %v", err)
	}

	// Type response carries issuer + owner relations.
	gotType, err := typesStore.Get(typeID)
	if err != nil {
		t.Fatalf("get type: %v", err)
	}
	if len(gotType.Issuers) != 1 {
		t.Errorf("type.Issuers = %d, want 1", len(gotType.Issuers))
	}
	if gotType.Owner == nil || gotType.Owner.EntityID != "https://rel-owner.example.org" {
		t.Errorf("type.Owner not populated: %+v", gotType.Owner)
	}

	// Owner response carries trust_mark_types.
	gotOwner, err := ownersStore.Get("https://rel-owner.example.org")
	if err != nil {
		t.Fatalf("get owner: %v", err)
	}
	if len(gotOwner.Types) != 1 || gotOwner.Types[0].TrustMarkType != "rel-type-1" {
		t.Errorf("owner.Types = %+v, want [rel-type-1]", gotOwner.Types)
	}

	// Issuer response carries trust_mark_types.
	gotIssuer, err := issuersStore.Get("https://rel-issuer.example.org")
	if err != nil {
		t.Fatalf("get issuer: %v", err)
	}
	if len(gotIssuer.Types) != 1 || gotIssuer.Types[0].TrustMarkType != "rel-type-1" {
		t.Errorf("issuer.Types = %+v, want [rel-type-1]", gotIssuer.Types)
	}
}
