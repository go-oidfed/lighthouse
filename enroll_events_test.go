package lighthouse

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/stretchr/testify/require"

	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lib/jwx"
	"github.com/go-oidfed/lib/oidfedconst"
	"github.com/go-oidfed/lib/unixtime"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// signEnrollEC signs a self-issued Entity Configuration JWT for entityID with
// the given metadata, embedding sk's public JWKS.
func signEnrollEC(t *testing.T, sk jwx.SigningKey, entityID string, metadata *oidfed.Metadata) []byte {
	t.Helper()
	keys := pubJWKS(t, sk)
	signer := jwx.NewSingleKeyVersatileSigner(sk, jwa.RS256())
	gs := jwx.NewGeneralJWTSigner(signer, []jwa.SignatureAlgorithm{jwa.RS256()})
	headers := jws.NewHeaders()
	pub, err := jwk.PublicKeyOf(sk)
	require.NoError(t, err)
	require.NoError(t, jwk.AssignKeyID(pub))
	kid, _ := pub.KeyID()
	_ = headers.Set(jws.KeyIDKey, kid)
	now := time.Now()
	jwtBytes, err := gs.JWTWithHeaders(
		oidfed.EntityStatementPayload{
			Issuer:    entityID,
			Subject:   entityID,
			IssuedAt:  unixtime.Unixtime{Time: now},
			ExpiresAt: unixtime.Unixtime{Time: now.Add(time.Hour)},
			JWKS:      keys,
			Metadata:  metadata,
		},
		headers,
		oidfedconst.JWTTypeEntityStatement,
	)
	require.NoError(t, err)
	return jwtBytes
}

// serveEnrollEC starts an HTTP server serving an Entity Configuration for its
// own URL and returns the entity id (the server URL). The server is closed on
// test cleanup.
func serveEnrollEC(t *testing.T, metadata *oidfed.Metadata) string {
	t.Helper()
	sk := rsaKey(t)
	var entityID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", oidfedconst.ContentTypeEntityStatement)
		_, _ = w.Write(signEnrollEC(t, sk, entityID, metadata))
	}))
	t.Cleanup(srv.Close)
	entityID = srv.URL
	return entityID
}

// enrollTestApp builds a LightHouse with enroll and enroll-request endpoints
// mounted at /enroll and /enroll-request and backed by a real in-memory store.
func enrollTestApp(t *testing.T) (*fiber.App, *LightHouse, *storage.Storage) {
	t.Helper()
	store := newTestStorage(t)
	backs := model.Backends{
		KV:           store.KeyValue(),
		Subordinates: store.SubordinateStorage(),
		AuditLog:     store.AuditLogStorage(),
	}
	fed := &LightHouse{
		FederationEntity: stubSigningFedEntity{jwt: []byte("signed-statement-jwt")},
		storages:         backs,
		fedMetadata:      oidfed.FederationEntityMetadata{},
	}
	require.NoError(t, fed.AddEnrollEndpoint(EndpointConf{Path: "/enroll"}, backs.Subordinates, nil))
	require.NoError(t, fed.AddEnrollRequestEndpoint(EndpointConf{Path: "/enroll-request"}, backs.Subordinates))

	app := fiber.New()
	app.All("/*", fed.dispatch)
	return app, fed, store
}

// enrollEventsFor lists audit entries of the given type from the store.
func enrollEventsFor(t *testing.T, store *storage.Storage, eventType string) []model.AdminEvent {
	t.Helper()
	events, _, err := store.AuditLogStorage().List(
		model.AuditLogQueryOpts{Types: []string{eventType}},
	)
	require.NoError(t, err)
	return events
}

// TestEnroll_RecordsCreatedAuditEvent verifies a successful enrollment writes
// exactly one "created" audit entry attributed to the entity, and that a
// repeated enrollment of an already-active subordinate records nothing more.
func TestEnroll_RecordsCreatedAuditEvent(t *testing.T) {
	app, _, store := enrollTestApp(t)
	entityID := serveEnrollEC(
		t, &oidfed.Metadata{
			OpenIDProvider: &oidfed.OpenIDProviderMetadata{},
			RelyingParty:   &oidfed.OpenIDRelyingPartyMetadata{},
		},
	)

	path := fmt.Sprintf(
		"/enroll?sub=%s&entity_type=openid_relying_party&entity_type=openid_provider", entityID,
	)
	resp, body := doRequestRaw(t, app, httptest.NewRequest("GET", path, nil))
	require.Equal(t, http.StatusCreated, resp.StatusCode, "body: %s", body)

	sub, err := store.SubordinateStorage().Get(entityID)
	require.NoError(t, err)
	require.NotNil(t, sub)

	events := enrollEventsFor(t, store, model.EventTypeCreated)
	require.Len(t, events, 1)
	e := events[0]
	require.Equal(t, model.EventTypeCreated, e.Type)
	require.Equal(t, entityID, e.EntityID)
	require.Equal(t, "subordinate", e.ResourceType)
	require.Equal(t, fmt.Sprintf("%d", sub.ID), e.ResourceID)
	require.Equal(t, model.AuthMethodNone, e.AuthMethod)
	require.Equal(t, "", e.Actor)
	require.Equal(t, "enrolled as openid_relying_party, openid_provider", e.Message)

	// Repeat while active: still exactly one entry.
	resp, body = doRequestRaw(t, app, httptest.NewRequest("GET", path, nil))
	require.Equal(t, http.StatusCreated, resp.StatusCode, "body: %s", body)
	require.Len(t, enrollEventsFor(t, store, model.EventTypeCreated), 1)
}

// TestEnrollRequest_RecordsJoinRequestedAuditEvent verifies a join request
// writes one "join_requested" entry and a repeat while pending writes none.
func TestEnrollRequest_RecordsJoinRequestedAuditEvent(t *testing.T) {
	app, _, store := enrollTestApp(t)
	entityID := serveEnrollEC(
		t, &oidfed.Metadata{
			OpenIDProvider: &oidfed.OpenIDProviderMetadata{},
			RelyingParty:   &oidfed.OpenIDRelyingPartyMetadata{},
		},
	)

	path := fmt.Sprintf(
		"/enroll-request?sub=%s&entity_type=openid_relying_party&entity_type=openid_provider", entityID,
	)
	resp, body := doRequestRaw(t, app, httptest.NewRequest("GET", path, nil))
	require.Equal(t, http.StatusAccepted, resp.StatusCode, "body: %s", body)

	sub, err := store.SubordinateStorage().Get(entityID)
	require.NoError(t, err)
	require.NotNil(t, sub)
	require.Equal(t, model.StatusPending, sub.Status)

	events := enrollEventsFor(t, store, model.EventTypeJoinRequested)
	require.Len(t, events, 1)
	e := events[0]
	require.Equal(t, model.EventTypeJoinRequested, e.Type)
	require.Equal(t, entityID, e.EntityID)
	require.Equal(t, fmt.Sprintf("%d", sub.ID), e.ResourceID)
	require.Equal(t, "requested to join as openid_relying_party, openid_provider", e.Message)

	// Repeat while pending: still exactly one entry.
	resp, body = doRequestRaw(t, app, httptest.NewRequest("GET", path, nil))
	require.Equal(t, http.StatusAccepted, resp.StatusCode, "body: %s", body)
	require.Len(t, enrollEventsFor(t, store, model.EventTypeJoinRequested), 1)
}

// TestEnroll_NoEntityTypesMessage verifies that without entity types the
// audit messages are the bare actions.
func TestEnroll_NoEntityTypesMessage(t *testing.T) {
	app, _, store := enrollTestApp(t)

	enrollID := serveEnrollEC(t, &oidfed.Metadata{})
	resp, body := doRequestRaw(t, app, httptest.NewRequest("GET", "/enroll?sub="+enrollID, nil))
	require.Equal(t, http.StatusCreated, resp.StatusCode, "body: %s", body)

	requestID := serveEnrollEC(t, &oidfed.Metadata{})
	resp, body = doRequestRaw(t, app, httptest.NewRequest("GET", "/enroll-request?sub="+requestID, nil))
	require.Equal(t, http.StatusAccepted, resp.StatusCode, "body: %s", body)

	created := enrollEventsFor(t, store, model.EventTypeCreated)
	require.Len(t, created, 1)
	require.Equal(t, "enrolled", created[0].Message)

	requested := enrollEventsFor(t, store, model.EventTypeJoinRequested)
	require.Len(t, requested, 1)
	require.Equal(t, "requested to join", requested[0].Message)
}

// failingAuditStore is an AdminEventStore whose Add always fails.
type failingAuditStore struct {
	model.AdminEventStore
}

func (failingAuditStore) Add(model.AdminEvent) error {
	return errors.New("audit store unavailable")
}

// TestEnroll_FailingAuditStoreKeepsResult verifies an audit write failure never
// breaks enrollment or join requests; the subordinate is persisted.
func TestEnroll_FailingAuditStoreKeepsResult(t *testing.T) {
	app, fed, store := enrollTestApp(t)
	fed.storages.AuditLog = failingAuditStore{}

	enrollID := serveEnrollEC(
		t,
		&oidfed.Metadata{
			OpenIDProvider: &oidfed.OpenIDProviderMetadata{},
		},
	)
	resp, body := doRequestRaw(
		t, app,
		httptest.NewRequest("GET", "/enroll?sub="+enrollID+"&entity_type=openid_provider", nil),
	)
	require.Equal(t, http.StatusCreated, resp.StatusCode, "body: %s", body)

	requestID := serveEnrollEC(
		t,
		&oidfed.Metadata{
			OpenIDProvider: &oidfed.OpenIDProviderMetadata{},
		},
	)
	resp, body = doRequestRaw(
		t, app,
		httptest.NewRequest("GET", "/enroll-request?sub="+requestID+"&entity_type=openid_provider", nil),
	)
	require.Equal(t, http.StatusAccepted, resp.StatusCode, "body: %s", body)

	sub, err := store.SubordinateStorage().Get(enrollID)
	require.NoError(t, err)
	require.NotNil(t, sub)
	require.Equal(t, model.StatusActive, sub.Status)

	pending, err := store.SubordinateStorage().Get(requestID)
	require.NoError(t, err)
	require.NotNil(t, pending)
	require.Equal(t, model.StatusPending, pending.Status)
}
