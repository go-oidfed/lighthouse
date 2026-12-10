package storage

import (
	"encoding/json"
	"fmt"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lighthouse/storage/model"
)

const (
	prTestSub1 = "https://sub1.example"
	prTestSub2 = "https://sub2.example"
	prTestTA   = "https://ta.example"
	prTestTA2  = "https://other-ta.example"
	prTestType = "openid_credential_issuer"
)

func newPrTestStore(t *testing.T, storeJSON, storeJWT bool) (*ProactiveResolveStore, *Storage) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", url.PathEscape(t.Name()))
	store, err := NewStorage(Config{Driver: DriverSQLite, DSN: dsn})
	require.NoError(t, err)
	return NewProactiveResolveStore(store.DB(), storeJSON, storeJWT), store
}

func TestProactiveResolveStoreRoundtrip(t *testing.T) {
	s, _ := newPrTestStore(t, true, true)

	// Write both formats for one triple, then read them back.
	signed := func() ([]byte, error) { return []byte("signed.jwt"), nil }
	written := oidfed.ResolveResponse{
		Issuer:                 "https://lighthouse.example",
		Subject:                prTestSub1,
		ResolveResponsePayload: oidfed.ResolveResponsePayload{TrustAnchor: prTestTA},
	}
	err := s.WriteJSON(prTestSub1, prTestTA, []string{prTestType}, written)
	require.NoError(t, err)
	err = s.WriteJWT(prTestSub1, prTestTA, []string{prTestType}, signed)
	require.NoError(t, err)

	jwt, err := s.ReadJWT(prTestSub1, prTestTA, []string{prTestType})
	require.NoError(t, err)
	require.Equal(t, []byte("signed.jwt"), jwt)

	res, err := s.ReadJSON(prTestSub1, prTestTA, []string{prTestType})
	require.NoError(t, err)
	require.NotNil(t, res)
	// oidfed.ResolveResponse's embedded payload implements json.Unmarshaler,
	// so standard decoding restores the payload fields structurally while the
	// top-level claims (iss/sub/iat/exp/aud) end up in Extra; re-marshaling
	// re-injects them. Assert the served document preserves everything.
	gotJSON, err := json.Marshal(res)
	require.NoError(t, err)
	wantJSON, err := json.Marshal(written)
	require.NoError(t, err)
	require.JSONEq(t, string(wantJSON), string(gotJSON))
	require.Equal(t, prTestTA, res.TrustAnchor)

	// Miss: unknown subject is a cache miss (nil, nil) for both formats.
	jwt, err = s.ReadJWT(prTestSub2, prTestTA, []string{prTestType})
	require.NoError(t, err)
	require.Nil(t, jwt)
	res, err = s.ReadJSON(prTestSub2, prTestTA, []string{prTestType})
	require.NoError(t, err)
	require.Nil(t, res)
}

func TestProactiveResolveStoreFlagsOff(t *testing.T) {
	t.Run("JSONOnly", func(t *testing.T) {
		s, _ := newPrTestStore(t, true, false)
		jwt := func() ([]byte, error) { t.Fatal("jwt() must not be called when store_jwt is off"); return nil, nil }
		require.NoError(t, s.WriteJWT(prTestSub1, prTestTA, []string{prTestType}, jwt))
		got, err := s.ReadJWT(prTestSub1, prTestTA, []string{prTestType})
		require.NoError(t, err)
		require.Nil(t, got)
	})
	t.Run("JWTOnly", func(t *testing.T) {
		s, _ := newPrTestStore(t, false, true)
		require.NoError(t, s.WriteJSON(prTestSub1, prTestTA, []string{prTestType}, oidfed.ResolveResponse{
			Subject:                prTestSub1,
			ResolveResponsePayload: oidfed.ResolveResponsePayload{TrustAnchor: prTestTA},
		}))
		got, err := s.ReadJSON(prTestSub1, prTestTA, []string{prTestType})
		require.NoError(t, err)
		require.Nil(t, got)
	})
}

func TestProactiveResolveStoreOverwrite(t *testing.T) {
	s, store := newPrTestStore(t, true, true)

	err := s.WriteJWT(prTestSub1, prTestTA, []string{prTestType}, func() ([]byte, error) {
		return []byte("v1"), nil
	})
	require.NoError(t, err)
	err = s.WriteJWT(prTestSub1, prTestTA, []string{prTestType}, func() ([]byte, error) {
		return []byte("v2"), nil
	})
	require.NoError(t, err)

	got, err := s.ReadJWT(prTestSub1, prTestTA, []string{prTestType})
	require.NoError(t, err)
	require.Equal(t, []byte("v2"), got)

	var count int64
	err = store.DB().Model(&model.ResolveResponse{}).
		Where("hash = ? AND format = ?", responseHash(prTestSub1, prTestTA, []string{prTestType}), resolveResponseFormatJWT).
		Count(&count).Error
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}

func TestProactiveResolveStorePrune(t *testing.T) {
	s, store := newPrTestStore(t, true, true)
	types := []string{prTestType}

	require.NoError(t, s.WriteJSON(prTestSub1, prTestTA, types, oidfed.ResolveResponse{
		Subject:                prTestSub1,
		ResolveResponsePayload: oidfed.ResolveResponsePayload{TrustAnchor: prTestTA},
	}))
	require.NoError(t, s.WriteJWT(prTestSub1, prTestTA, types, func() ([]byte, error) {
		return []byte("signed.jwt"), nil
	}))
	require.NoError(t, s.WriteJSON(prTestSub2, prTestTA, types, oidfed.ResolveResponse{
		Subject:                prTestSub2,
		ResolveResponsePayload: oidfed.ResolveResponsePayload{TrustAnchor: prTestTA},
	}))
	require.NoError(t, s.WriteJSON(prTestSub1, prTestTA2, types, oidfed.ResolveResponse{
		Subject:                prTestSub1,
		ResolveResponsePayload: oidfed.ResolveResponsePayload{TrustAnchor: prTestTA2},
	}))

	// Only sub1's keys are still expected: sub2's rows for this anchor are pruned,
	// sub1's json+jwt stay, and the other anchor's rows are untouched.
	err := s.Prune(prTestTA, []oidfed.ResolveResponseKey{{Subject: prTestSub1, Types: types}})
	require.NoError(t, err)

	jwt, err := s.ReadJWT(prTestSub1, prTestTA, types)
	require.NoError(t, err)
	require.Equal(t, []byte("signed.jwt"), jwt)
	res, err := s.ReadJSON(prTestSub1, prTestTA, types)
	require.NoError(t, err)
	require.NotNil(t, res)

	got, err := s.ReadJSON(prTestSub2, prTestTA, types)
	require.NoError(t, err)
	require.Nil(t, got)

	res, err = s.ReadJSON(prTestSub1, prTestTA2, types)
	require.NoError(t, err)
	require.NotNil(t, res)

	// Empty expected set prunes every row of that anchor only.
	err = s.Prune(prTestTA, nil)
	require.NoError(t, err)
	got, err = s.ReadJSON(prTestSub1, prTestTA, types)
	require.NoError(t, err)
	require.Nil(t, got)
	res, err = s.ReadJSON(prTestSub1, prTestTA2, types)
	require.NoError(t, err)
	require.NotNil(t, res)

	// Exactly the surviving row remains.
	var count int64
	err = store.DB().Model(&model.ResolveResponse{}).Count(&count).Error
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}
