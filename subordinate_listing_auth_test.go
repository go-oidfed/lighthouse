package lighthouse

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lib/oidfedconst"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// TestSubordinateListing_AuthenticatedPOST_ReadsFormParameters verifies that
// with client authentication enabled, the listing endpoint reads its request
// parameters from the POST form body, where the client sends them together
// with its client assertion.
func TestSubordinateListing_AuthenticatedPOST_ReadsFormParameters(t *testing.T) {
	app, fed, clientSK, clientEntityID, serverEntityID := setupAuthenticatedStatusTestApp(t)
	store := newListingTestStore(t)
	require.NoError(t, fed.AddSubordinateListingEndpoint(
		EndpointConf{
			Path:             "/list",
			AuthEnabled:      true,
			AuthTrustAnchors: []string{serverEntityID},
		},
		store, nil,
	))

	post := func(t *testing.T, kv ...string) (*http.Response, []byte) {
		t.Helper()
		kv = append(
			kv,
			"client_assertion_type", oidfedconst.OAuthClientAssertionJWTBearer,
			"client_assertion", clientAssertion(t, clientSK, clientEntityID, serverEntityID),
		)
		req := httptest.NewRequest(fiber.MethodPost, "/list", strings.NewReader(urlFormValues(kv...)))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return doRequestRaw(t, app, req)
	}

	t.Run("entity_type", func(t *testing.T) {
		resp, body := post(t, "entity_type", oidfedconst.EntityTypeOpenIDProvider)
		require.Equal(t, http.StatusOK, resp.StatusCode, "body: %s", body)
		var ids []string
		require.NoError(t, json.Unmarshal(body, &ids), "body: %s", body)
		assert.Equal(t, []string{listingTestOP}, ids)
	})

	t.Run("intermediate", func(t *testing.T) {
		resp, body := post(t, "intermediate", "true")
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body: %s", body)
		assertErrBody(t, body, "unsupported_parameter")
	})
}

// TestSubordinateListing_GET_ReadsQueryParameters verifies that without client
// authentication the listing endpoint reads its request parameters from the
// query.
func TestSubordinateListing_GET_ReadsQueryParameters(t *testing.T) {
	fed := &LightHouse{
		FederationEntity: stubFedEntity{},
		fedMetadata:      oidfed.FederationEntityMetadata{},
	}
	require.NoError(t, fed.AddSubordinateListingEndpoint(EndpointConf{Path: "/list"}, newListingTestStore(t), nil))
	app := fiber.New()
	app.All("/*", fed.dispatch)

	t.Run("entity_type", func(t *testing.T) {
		req := httptest.NewRequest(fiber.MethodGet, "/list?entity_type="+oidfedconst.EntityTypeOpenIDProvider, nil)
		resp, body := doRequestRaw(t, app, req)
		require.Equal(t, http.StatusOK, resp.StatusCode, "body: %s", body)
		var ids []string
		require.NoError(t, json.Unmarshal(body, &ids), "body: %s", body)
		assert.Equal(t, []string{listingTestOP}, ids)
	})

	t.Run("intermediate", func(t *testing.T) {
		req := httptest.NewRequest(fiber.MethodGet, "/list?intermediate=true", nil)
		resp, body := doRequestRaw(t, app, req)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body: %s", body)
		assertErrBody(t, body, "unsupported_parameter")
	})
}

const (
	listingTestOP = "https://op.example.org"
	listingTestRP = "https://rp.example.org"
)

// newListingTestStore returns a subordinate store with one active OpenID
// Provider and one active Relying Party.
func newListingTestStore(t *testing.T) model.SubordinateStorageBackend {
	t.Helper()
	store := newTestStorage(t).SubordinateStorage()
	for entityID, entityType := range map[string]string{
		listingTestOP: oidfedconst.EntityTypeOpenIDProvider,
		listingTestRP: oidfedconst.EntityTypeOpenIDRelyingParty,
	} {
		require.NoError(t, store.Add(model.ExtendedSubordinateInfo{
			BasicSubordinateInfo: model.BasicSubordinateInfo{
				EntityID:               entityID,
				Status:                 model.StatusActive,
				SubordinateEntityTypes: []model.SubordinateEntityType{{EntityType: entityType}},
			},
		}))
	}
	return store
}
