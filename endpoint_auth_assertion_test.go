package lighthouse

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lib/cache"
	"github.com/go-oidfed/lib/jwx"
	"github.com/go-oidfed/lib/oidfedconst"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// Tests for the claim and jti checks the private_key_jwt middleware applies
// to client assertions at federation endpoints, run end to end against an
// authenticated trust mark status endpoint.

const assertionTestTrustMarkType = "https://refeds.org/assertion-checks"

// assertionClaims are the claims of a test client assertion.
type assertionClaims struct {
	aud      []string
	iat, exp time.Time
	jti      string
}

// validAssertionClaims returns claims a correct client sends: aud is the
// endpoint's entity ID only, a 60 second lifetime and a fresh jti.
func validAssertionClaims(aud string) assertionClaims {
	now := time.Now()
	return assertionClaims{
		aud: []string{aud},
		iat: now,
		exp: now.Add(time.Minute),
		jti: uuid.NewString(),
	}
}

// signAssertion signs a client assertion with the given claims, issued by
// clientEntityID with its federation key sk.
func signAssertion(t *testing.T, sk jwx.SigningKey, clientEntityID string, c assertionClaims) string {
	t.Helper()
	token, err := jwt.NewBuilder().
		Issuer(clientEntityID).
		Subject(clientEntityID).
		Audience(c.aud).
		IssuedAt(c.iat).
		Expiration(c.exp).
		JwtID(c.jti).
		Build()
	require.NoError(t, err)

	pub, err := jwk.PublicKeyOf(sk)
	require.NoError(t, err)
	require.NoError(t, jwk.AssignKeyID(pub))
	kid, _ := pub.KeyID()
	headers := jws.NewHeaders()
	require.NoError(t, headers.Set(jws.KeyIDKey, kid))
	signed, err := jwt.Sign(token, jwt.WithKey(jwa.ES256(), sk, jws.WithProtectedHeaders(headers)))
	require.NoError(t, err)
	return string(signed)
}

// assertionTestEnv is an authenticated trust mark status endpoint and a
// client that is a member of its federation.
type assertionTestEnv struct {
	app            *fiber.App
	clientSK       jwx.SigningKey
	clientEntityID string
	entityID       string
	trustMark      string
}

func newAssertionTestEnv(t *testing.T, jtiStorage model.JTIStorageBackend, onClientECFetch func()) assertionTestEnv {
	t.Helper()
	app, fed, clientSK, clientEntityID, entityID := setupAuthenticatedStatusTestAppWith(t, jtiStorage, onClientECFetch)
	fed.TrustMarkIssuer.AddTrustMark(oidfed.TrustMarkSpec{TrustMarkType: assertionTestTrustMarkType})
	tm, _, err := fed.IssueTrustMark(assertionTestTrustMarkType, "https://subject.example")
	require.NoError(t, err)
	return assertionTestEnv{
		app:            app,
		clientSK:       clientSK,
		clientEntityID: clientEntityID,
		entityID:       entityID,
		trustMark:      tm,
	}
}

// assertion signs a client assertion from the env's client.
func (e assertionTestEnv) assertion(t *testing.T, c assertionClaims) string {
	t.Helper()
	return signAssertion(t, e.clientSK, e.clientEntityID, c)
}

// statusRequest sends a trust mark status request authenticated with the
// client assertion and returns the HTTP status and the OAuth error code
// ("" on success).
func (e assertionTestEnv) statusRequest(t *testing.T, assertion string) (int, string) {
	t.Helper()
	body := urlFormValues(
		"trust_mark", e.trustMark,
		"client_assertion_type", oidfedconst.OAuthClientAssertionJWTBearer,
		"client_assertion", assertion,
	)
	req := httptest.NewRequest(fiber.MethodPost, "/trust-mark/status", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, respBody := doRequestRaw(t, e.app, req)
	if resp.StatusCode == http.StatusOK {
		return resp.StatusCode, ""
	}
	var errBody struct {
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	require.NoError(t, json.Unmarshal(respBody, &errBody), "body: %s", string(respBody))
	t.Logf("%d %s: %s", resp.StatusCode, errBody.Error, errBody.ErrorDescription)
	return resp.StatusCode, errBody.Error
}

// TestEndpointAuth_AudienceMustBeOnlyThisEntity: OpenID Federation 1.1 §8.8
// says the endpoint MUST NOT accept client authentication JWTs containing
// audience values other than its Entity Identifier.
func TestEndpointAuth_AudienceMustBeOnlyThisEntity(t *testing.T) {
	env := newAssertionTestEnv(t, storage.NewJTICacheStorage(), nil)

	c := validAssertionClaims(env.entityID)
	status, _ := env.statusRequest(t, env.assertion(t, c))
	assert.Equal(t, http.StatusOK, status, "aud with only this entity")

	c = validAssertionClaims(env.entityID)
	c.aud = []string{env.entityID, "https://other.example.org"}
	status, code := env.statusRequest(t, env.assertion(t, c))
	assert.Equal(t, http.StatusUnauthorized, status, "aud with this entity and another one")
	assert.Equal(t, "invalid_client", code)
}

// TestEndpointAuth_AssertionLifetimeIsCapped refuses client assertions that
// are valid for longer than five minutes.
func TestEndpointAuth_AssertionLifetimeIsCapped(t *testing.T) {
	env := newAssertionTestEnv(t, storage.NewJTICacheStorage(), nil)
	now := time.Now()
	for name, tc := range map[string]struct {
		iat, exp time.Time
		ok       bool
	}{
		"60 seconds":               {now, now.Add(time.Minute), true},
		"5 minutes":                {now, now.Add(5 * time.Minute), true},
		"an hour":                  {now, now.Add(time.Hour), false},
		"a year":                   {now, now.AddDate(1, 0, 0), false},
		"exp - iat over 5 minutes": {now.Add(-10 * time.Minute), now.Add(time.Minute), false},
	} {
		t.Run(name, func(t *testing.T) {
			c := validAssertionClaims(env.entityID)
			c.iat, c.exp = tc.iat, tc.exp
			status, code := env.statusRequest(t, env.assertion(t, c))
			if tc.ok {
				assert.Equal(t, http.StatusOK, status)
				return
			}
			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, "invalid_grant", code)
		})
	}
}

// TestEndpointAuth_LongLivedAssertionNotReplayableAfterJTIEviction: with the
// cache JTI backend, a used jti is kept at most cache.max_lifetime. A client
// assertion that stays valid for longer than that must not be accepted again
// once its jti has left the cache.
func TestEndpointAuth_LongLivedAssertionNotReplayableAfterJTIEviction(t *testing.T) {
	cache.SetMaxLifetime(200 * time.Millisecond)
	t.Cleanup(func() { cache.SetMaxLifetime(0) })
	env := newAssertionTestEnv(t, storage.NewJTICacheStorage(), nil)

	c := validAssertionClaims(env.entityID)
	c.exp = c.iat.Add(time.Hour)
	assertion := env.assertion(t, c)

	_, _ = env.statusRequest(t, assertion)
	time.Sleep(400 * time.Millisecond) // the jti has left the cache
	status, _ := env.statusRequest(t, assertion)
	assert.NotEqual(t, http.StatusOK, status, "the replayed assertion was accepted")
}

// countingJTIStorage counts Exists calls on the wrapped JTI storage.
type countingJTIStorage struct {
	model.JTIStorageBackend
	exists atomic.Int64
}

func (s *countingJTIStorage) Exists(jti string) (bool, error) {
	s.exists.Add(1)
	return s.JTIStorageBackend.Exists(jti)
}

// TestEndpointAuth_ConcurrentReplayIsRefused sends one client assertion twice
// at the same time: the second request passes the jti check while the first
// is still resolving the client's trust chain. Only one of them may succeed.
func TestEndpointAuth_ConcurrentReplayIsRefused(t *testing.T) {
	jtis := &countingJTIStorage{JTIStorageBackend: storage.NewJTICacheStorage()}
	firstFetch := make(chan struct{})
	var fetchOnce sync.Once
	env := newAssertionTestEnv(t, jtis, func() {
		fetchOnce.Do(func() {
			close(firstFetch)
			// Hold the first request inside chain resolution until the
			// second one has checked the jti (or give up after 5 s).
			deadline := time.Now().Add(5 * time.Second)
			for jtis.exists.Load() < 2 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
		})
	})
	assertion := env.assertion(t, validAssertionClaims(env.entityID))

	statuses := make(chan int, 2)
	go func() {
		status, _ := env.statusRequest(t, assertion)
		statuses <- status
	}()
	<-firstFetch
	go func() {
		status, _ := env.statusRequest(t, assertion)
		statuses <- status
	}()

	var ok int
	for range 2 {
		if <-statuses == http.StatusOK {
			ok++
		}
	}
	assert.Equal(t, 1, ok, "requests accepted with the same assertion")
}

// failingStoreJTIStorage is a JTI storage that cannot record a jti, as the
// database backend on PostgreSQL cannot for a jti over 255 characters.
type failingStoreJTIStorage struct {
	model.JTIStorageBackend
}

var errJTIStore = errors.New("value too long for type character varying(255)")

func (failingStoreJTIStorage) Store(string, time.Time) error { return errJTIStore }
func (failingStoreJTIStorage) StoreIfAbsent(string, time.Time) (bool, error) {
	return false, errJTIStore
}

// TestEndpointAuth_JTIStoreFailureFailsClosed: if the jti cannot be recorded,
// the assertion could be replayed, so the request must fail.
func TestEndpointAuth_JTIStoreFailureFailsClosed(t *testing.T) {
	env := newAssertionTestEnv(t, failingStoreJTIStorage{storage.NewJTICacheStorage()}, nil)
	assertion := env.assertion(t, validAssertionClaims(env.entityID))
	for range 2 {
		status, code := env.statusRequest(t, assertion)
		assert.Equal(t, http.StatusInternalServerError, status)
		assert.Equal(t, "server_error", code)
	}
}

// TestEndpointAuth_OverlongJTIIsRefused refuses a jti longer than the stored
// jti column (255 characters) as a bad request.
func TestEndpointAuth_OverlongJTIIsRefused(t *testing.T) {
	env := newAssertionTestEnv(t, storage.NewJTICacheStorage(), nil)

	c := validAssertionClaims(env.entityID)
	c.jti = strings.Repeat("j", 255)
	status, _ := env.statusRequest(t, env.assertion(t, c))
	assert.Equal(t, http.StatusOK, status, "255 characters")

	c = validAssertionClaims(env.entityID)
	c.jti = strings.Repeat("k", 256)
	status, code := env.statusRequest(t, env.assertion(t, c))
	assert.Equal(t, http.StatusBadRequest, status, "256 characters")
	assert.Equal(t, "invalid_request", code)
}
