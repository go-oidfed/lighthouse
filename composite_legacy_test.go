package lighthouse

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	compsig "github.com/jwx-go/compsig/v4"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/stretchr/testify/require"

	"github.com/go-oidfed/lib/jwx"
)

type legacyCompsigPKCS8 struct {
	Version    int
	Algo       legacyCompsigAlgID
	PrivateKey []byte
}

type legacyCompsigAlgID struct {
	Algorithm asn1.ObjectIdentifier
}

var (
	oidLegacyMLDSA44ES256 = asn1.ObjectIdentifier{2, 16, 840, 1, 114027, 80, 8, 1, 63}
	compsigPrefix         = []byte("CompositeAlgorithmSignatures2025")
	compsigLabel44ES256   = "COMPSIG-MLDSA44-ECDSA-P256-SHA256"
)

// newLegacyCompositeKey returns a composite private key whose PEM uses the
// pre-0.16 raw-scalar ECDSA encoding, plus its raw private bytes and public
// JWK.
func newLegacyCompositeKey(t *testing.T) (legacyPEM, raw []byte, pubJWK jwk.Key) {
	t.Helper()
	alg := compsig.MLDSA44ES256()
	raw = make([]byte, 32+32)
	_, err := rand.Read(raw[:32])
	require.NoError(t, err)
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	dBytes := ecKey.D.Bytes()
	copy(raw[32:], dBytes)

	inner, err := asn1.Marshal(raw)
	require.NoError(t, err)
	der, err := asn1.Marshal(legacyCompsigPKCS8{
		Version:    0,
		Algo:       legacyCompsigAlgID{Algorithm: oidLegacyMLDSA44ES256},
		PrivateKey: inner,
	})
	require.NoError(t, err)
	legacyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})

	sk, err := compsig.NewPrivateKey(alg, raw)
	require.NoError(t, err)
	pubBytes, err := sk.Public().MarshalBinary()
	require.NoError(t, err)
	pub, err := compsig.NewPublicKey(alg, pubBytes)
	require.NoError(t, err)
	pubJWK, err = jwk.Import[jwk.Key](pub)
	require.NoError(t, err)
	require.NoError(t, pubJWK.Set(jwk.AlgorithmKey, alg))
	require.NoError(t, jwk.AssignKeyID(pubJWK))
	return legacyPEM, raw, pubJWK
}

// legacySignedJWT creates a JWT signed the way compsig v4.0.x did: both
// components sign base64url(M') where M' = Prefix || Label || 0x00 || PH(input).
func legacySignedJWT(t *testing.T, rawPriv []byte, kid string) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString(
		[]byte(`{"alg":"ML-DSA-44-ES256","typ":"JWT","kid":"` + kid + `"}`),
	)
	payload := base64.RawURLEncoding.EncodeToString(
		[]byte(`{"iss":"https://issuer.example","sub":"https://subject.example"}`),
	)
	input := header + "." + payload

	ph := sha256.Sum256([]byte(input))
	mPrime := append([]byte(nil), compsigPrefix...)
	mPrime = append(mPrime, []byte(compsigLabel44ES256)...)
	mPrime = append(mPrime, 0x00)
	mPrime = append(mPrime, ph[:]...)
	legacyRepresentative := []byte(base64.RawURLEncoding.EncodeToString(mPrime))

	mldsaSk, err := mldsa.NewPrivateKey(mldsa.MLDSA44(), rawPriv[:32])
	require.NoError(t, err)
	mlSig, err := mldsaSk.Sign(nil, legacyRepresentative, &mldsa.Options{Context: compsigLabel44ES256})
	require.NoError(t, err)

	ecPriv, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), rawPriv[32:])
	require.NoError(t, err)
	digest := sha256.Sum256(legacyRepresentative)
	ecSig, err := ecdsa.SignASN1(rand.Reader, ecPriv, digest[:])
	require.NoError(t, err)

	sig := append(mlSig, ecSig...)
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestMigrateLegacyCompositeKeyPEM(t *testing.T) {
	alg := compsig.MLDSA44ES256()
	legacyPEM, _, _ := newLegacyCompositeKey(t)

	migrated, changed := migrateLegacyCompositeKeyPEM(legacyPEM)
	require.True(t, changed)
	require.NotEqual(t, legacyPEM, migrated)

	// Current encoding is a fixed point.
	again, changed := migrateLegacyCompositeKeyPEM(migrated)
	require.False(t, changed)
	require.Equal(t, migrated, again)

	// Migrated PEM parses as the same composite key.
	sk, err := jwx.ParseSignerFromPEM(migrated, alg)
	require.NoError(t, err)
	require.NotNil(t, sk)
}

func TestMigrateLegacyCompositeKeyFile(t *testing.T) {
	legacyPEM, _, _ := newLegacyCompositeKey(t)
	path := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(path, legacyPEM, 0o600))

	require.NoError(t, migrateLegacyCompositeKeyFile(path))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotEqual(t, legacyPEM, got)

	_, changed := migrateLegacyCompositeKeyPEM(got)
	require.False(t, changed)
}

func TestMigrateLegacyCompositeKeyPEM_NonCompositeUnchanged(t *testing.T) {
	for _, alg := range []jwa.SignatureAlgorithm{jwa.ES256(), jwa.RS256()} {
		sk, _, _, err := jwx.GenerateKeyPair(alg, 2048)
		require.NoError(t, err)
		pemData := jwx.ExportSignerAsPEM(sk)
		_, changed := migrateLegacyCompositeKeyPEM(pemData)
		require.False(t, changed)
	}
}

type recordingPEMStorer struct {
	data []byte
	set  bool
}

func (s *recordingPEMStorer) ReadPEM(string) ([]byte, error) { return s.data, nil }
func (s *recordingPEMStorer) WritePEM(_ string, data []byte) error {
	s.data = data
	s.set = true
	return nil
}

func TestMigratingPEMStorerReadsAndPersists(t *testing.T) {
	legacyPEM, _, _ := newLegacyCompositeKey(t)
	inner := &recordingPEMStorer{data: legacyPEM}
	storer := newMigratingPEMStorer(inner)

	got, err := storer.ReadPEM("kid")
	require.NoError(t, err)
	require.True(t, inner.set, "migrated key must be persisted on read")
	require.Equal(t, inner.data, got)

	_, changed := migrateLegacyCompositeKeyPEM(got)
	require.False(t, changed)
}

func TestLegacyCompositeWireFormatToggle(t *testing.T) {
	_, rawPriv, pubJWK := newLegacyCompositeKey(t)
	kid, _ := pubJWK.KeyID()
	token := legacySignedJWT(t, rawPriv, kid)
	set := jwk.NewSet()
	require.NoError(t, set.AddKey(pubJWK))

	SetLegacyCompositeWireFormat(false)
	t.Cleanup(func() { SetLegacyCompositeWireFormat(false) })
	_, err := jwt.Parse([]byte(token), jwt.WithKeySet(set), jwt.WithValidate(false))
	require.Error(t, err, "legacy signature must be rejected by default")

	SetLegacyCompositeWireFormat(true)
	parsed, err := jwt.Parse([]byte(token), jwt.WithKeySet(set), jwt.WithValidate(false))
	require.NoError(t, err)
	iss, _ := parsed.Issuer()
	require.Equal(t, "https://issuer.example", iss)
}
