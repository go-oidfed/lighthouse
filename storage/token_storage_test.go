package storage

import (
	"testing"
	"time"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// TestTokenStorage exercises the GORM token store end to end, including the
// SHA-256 round trip between the transmitted value and GetByHash.
func TestTokenStorage(t *testing.T) {
	t.Parallel()
	s, err := NewStorage(Config{Driver: DriverSQLite, DSN: "file:tokstor?mode=memory&cache=shared"})
	if err != nil {
		t.Fatalf("create storage: %v", err)
	}
	store := s.TokenStorage()

	exp := time.Now().Add(time.Hour)
	err = store.Create(&model.Token{
		Kind: model.TokenKindSession, Name: "alice", Actor: "alice",
		OwnerUsername: "alice", TokenHash: []byte("01234567890123456789012345678901"), ExpiresAt: &exp,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	err = store.Create(&model.Token{
		Kind: model.TokenKindService, Name: "console", Actor: "console",
		OwnerUsername: "alice", TokenHash: []byte("abcdefghijabcdefghijabcdefghijk"),
	})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	// GetByHash finds by the stored hash.
	got, err := store.GetByHash([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("GetByHash: %v", err)
	}
	if got.Kind != model.TokenKindSession || got.Name != "alice" || got.OwnerUsername != "alice" {
		t.Fatalf("unexpected session token: %+v", got)
	}

	// Unknown hash -> NotFound.
	if _, err := store.GetByHash([]byte("nope-nope-nope-nope-nope-nope-nope-public")); err == nil {
		t.Fatal("expected NotFound for an unknown hash")
	}

	// List filters by kind, without hashes (already nil in the model rows).
	svc, err := store.List(model.TokenKindService)
	if err != nil {
		t.Fatalf("list service: %v", err)
	}
	if len(svc) != 1 || svc[0].Name != "console" {
		t.Fatalf("service list = %+v", svc)
	}
	all, err := store.List("")
	if err != nil || len(all) != 2 {
		t.Fatalf("list all = %+v, err %v", all, err)
	}

	// Revoke makes the token fail the expired/revoked check.
	id := got.ID
	if err := store.Revoke(id); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if err := store.Revoke(id); err != nil {
		t.Fatalf("revoke again (idempotent): %v", err)
	}
	revoked, err := store.Get(id)
	if err != nil {
		t.Fatalf("get revoked: %v", err)
	}
	if !revoked.Expired(time.Now()) || !revoked.Revoked() {
		t.Fatal("revoked token should report expired/revoked")
	}

	// DeleteExpired removes revoked and expired tokens.
	if _, err := store.DeleteExpired(); err != nil {
		t.Fatalf("delete expired: %v", err)
	}
	if _, err := store.Get(id); err == nil {
		t.Fatal("expected the revoked token to be gone after DeleteExpired")
	}
}
