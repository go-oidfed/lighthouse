package lighthouse

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lib/jwx"
	"github.com/go-oidfed/lib/oidfedconst"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

type captureFedEntity struct {
	stubFedEntity
	payload *oidfed.EntityStatementPayload
}

func (e *captureFedEntity) SignEntityStatement(p oidfed.EntityStatementPayload) ([]byte, error) {
	e.payload = &p
	return []byte("signed-statement"), nil
}

func setupEnrollTestApp(t *testing.T) (*fiber.App, *storage.Storage, *model.Backends, *captureFedEntity) {
	t.Helper()
	store := newTestStorage(t)
	backends, err := store.Backends(storage.JTIStorageCache)
	require.NoError(t, err)
	fedEntity := &captureFedEntity{}
	fed := &LightHouse{
		FederationEntity: fedEntity,
		storages:         backends,
		fedMetadata:      oidfed.FederationEntityMetadata{},
	}
	require.NoError(t, fed.AddEnrollEndpoint(EndpointConf{Path: "/enroll"}, backends.Subordinates, nil))
	require.NoError(t, fed.AddEnrollRequestEndpoint(EndpointConf{Path: "/enroll-request"}, backends.Subordinates))
	app := fiber.New()
	app.All("/*", fed.dispatch)
	return app, store, &backends, fedEntity
}

func enrollTestEntity(t *testing.T) (entityID string, sk jwx.SigningKey) {
	t.Helper()
	sk = rsaKey(t)
	var srv *httptest.Server
	srv = httptest.NewServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", oidfedconst.ContentTypeEntityStatement)
				_, _ = w.Write(signECWithMetadata(t, sk, srv.URL, nil))
			},
		),
	)
	t.Cleanup(srv.Close)
	return srv.URL, sk
}

func seedEnrollSubordinate(
	t *testing.T, store *storage.Storage, entityID, oldKID string, status model.Status,
) model.ExtendedSubordinateInfo {
	t.Helper()
	oldKeys := jwksWithKid(t, oldKID)
	maxPath := 3
	info := model.ExtendedSubordinateInfo{
		BasicSubordinateInfo: model.BasicSubordinateInfo{
			EntityID:         entityID,
			Status:           status,
			Description:      "keep description",
			EnableJWKSUpdate: true,
			JWKSPollInterval: 999,
			SubordinateEntityTypes: []model.SubordinateEntityType{
				{EntityType: "old_type"},
			},
		},
		JWKS: model.NewJWKS(oldKeys),
		Metadata: &oidfed.Metadata{
			FederationEntity: &oidfed.FederationEntityMetadata{OrganizationName: "Keep Org"},
		},
		MetadataPolicy: &oidfed.MetadataPolicies{
			FederationEntity: oidfed.MetadataPolicy{
				"organization_name": oidfed.MetadataPolicyEntry{"value": "keep-policy"},
			},
		},
		Constraints: &oidfed.ConstraintSpecification{MaxPathLength: &maxPath},
	}
	require.NoError(t, store.SubordinateStorage().Add(info))
	saved, err := store.SubordinateStorage().Get(entityID)
	require.NoError(t, err)
	require.NotNil(t, saved)
	_, err = store.SubordinateStorage().SetAdditionalClaims(
		fmt.Sprint(saved.ID),
		[]model.AddAdditionalClaim{{Claim: "foo", Value: "bar", Crit: true}},
	)
	require.NoError(t, err)
	if status != model.StatusActive {
		require.NoError(t, store.SubordinateStorage().UpdateStatusByDBID(fmt.Sprint(saved.ID), status))
	}
	return info
}

func assertEnrollPreservedAndOverwritten(
	t *testing.T, stored *model.ExtendedSubordinateInfo, wantStatus model.Status, newKID string,
) {
	t.Helper()
	require.NotNil(t, stored)
	assert.Equal(t, wantStatus, stored.Status)
	assert.Equal(t, "keep description", stored.Description)
	assert.True(t, stored.EnableJWKSUpdate)
	assert.Equal(t, int64(999), stored.JWKSPollInterval)
	require.NotNil(t, stored.Metadata)
	require.NotNil(t, stored.Metadata.FederationEntity)
	assert.Equal(t, "Keep Org", stored.Metadata.FederationEntity.OrganizationName)
	require.NotNil(t, stored.MetadataPolicy)
	assert.Equal(
		t, any("keep-policy"),
		stored.MetadataPolicy.FederationEntity["organization_name"]["value"],
	)
	require.NotNil(t, stored.Constraints)
	require.NotNil(t, stored.Constraints.MaxPathLength)
	assert.Equal(t, 3, *stored.Constraints.MaxPathLength)
	require.Len(t, stored.SubordinateAdditionalClaims, 1)
	assert.Equal(t, "foo", stored.SubordinateAdditionalClaims[0].Claim)
	assert.Equal(t, any("bar"), stored.SubordinateAdditionalClaims[0].Value)
	assert.True(t, stored.SubordinateAdditionalClaims[0].Crit)

	require.Len(t, stored.SubordinateEntityTypes, 1)
	assert.Equal(
		t, oidfedconst.EntityTypeOpenIDProvider,
		stored.SubordinateEntityTypes[0].EntityType,
	)
	require.NotNil(t, stored.JWKS.Keys.Set)
	require.Equal(t, 1, stored.JWKS.Keys.Len())
	key, ok := stored.JWKS.Keys.Set.Key(0)
	require.True(t, ok)
	kid, _ := key.KeyID()
	assert.Equal(t, newKID, kid)
}

func requestEnroll(
	t *testing.T, app *fiber.App, path, entityID string,
) (*http.Response, []byte) {
	t.Helper()
	req := httptest.NewRequest(
		fiber.MethodGet,
		path+"?sub="+url.QueryEscape(entityID)+"&entity_type="+oidfedconst.EntityTypeOpenIDProvider,
		nil,
	)
	return doRequestRaw(t, app, req)
}

func TestEnroll_PreservesFieldsAndOverwritesAllowedFields(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		status     model.Status
		deleted    bool
		httpStatus int
		wantStatus model.Status
	}{
		{
			name:       "inactive enroll",
			path:       "/enroll",
			status:     model.StatusInactive,
			httpStatus: http.StatusCreated,
			wantStatus: model.StatusActive,
		},
		{
			name:       "inactive enroll request",
			path:       "/enroll-request",
			status:     model.StatusInactive,
			httpStatus: http.StatusAccepted,
			wantStatus: model.StatusPending,
		},
		{
			name:       "soft-deleted enroll",
			path:       "/enroll",
			status:     model.StatusActive,
			deleted:    true,
			httpStatus: http.StatusCreated,
			wantStatus: model.StatusActive,
		},
		{
			name:       "soft-deleted enroll request",
			path:       "/enroll-request",
			status:     model.StatusActive,
			deleted:    true,
			httpStatus: http.StatusAccepted,
			wantStatus: model.StatusPending,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, store, backends, fedEntity := setupEnrollTestApp(t)
			entityID, sk := enrollTestEntity(t)
			seedEnrollSubordinate(t, store, entityID, "old-kid", tc.status)
			if tc.deleted {
				saved, err := backends.Subordinates.Get(entityID)
				require.NoError(t, err)
				require.NotNil(t, saved)
				require.NoError(t, backends.Subordinates.DeleteByDBID(fmt.Sprint(saved.ID)))
			}

			resp, body := requestEnroll(t, app, tc.path, entityID)
			require.Equal(t, tc.httpStatus, resp.StatusCode, "body: %s", body)

			newKey := pubJWKS(t, sk)
			k, ok := newKey.Set.Key(0)
			require.True(t, ok)
			newKID, _ := k.KeyID()

			stored, err := backends.Subordinates.Get(entityID)
			require.NoError(t, err)
			assertEnrollPreservedAndOverwritten(t, stored, tc.wantStatus, newKID)

			if tc.path == "/enroll" {
				require.NotNil(t, fedEntity.payload)
				assert.Equal(t, entityID, fedEntity.payload.Subject)
				require.NotNil(t, fedEntity.payload.Metadata)
				require.NotNil(t, fedEntity.payload.Metadata.FederationEntity)
				assert.Equal(t, "Keep Org", fedEntity.payload.Metadata.FederationEntity.OrganizationName)
				require.NotNil(t, fedEntity.payload.MetadataPolicy)
				require.NotNil(t, fedEntity.payload.Constraints)
				assert.Equal(t, "bar", fedEntity.payload.Extra["foo"])
				assert.Contains(t, fedEntity.payload.CriticalExtensions, "foo")
				require.Equal(t, 1, fedEntity.payload.JWKS.Len())
				key, ok := fedEntity.payload.JWKS.Set.Key(0)
				require.True(t, ok)
				kid, _ := key.KeyID()
				assert.Equal(t, newKID, kid)
			}
		})
	}
}

func TestEnroll_BlockedStaysForbiddenAndUnchanged(t *testing.T) {
	for _, path := range []string{"/enroll", "/enroll-request"} {
		t.Run(path, func(t *testing.T) {
			app, store, backends, _ := setupEnrollTestApp(t)
			entityID, _ := enrollTestEntity(t)
			seedEnrollSubordinate(t, store, entityID, "old-kid", model.StatusBlocked)
			before, err := backends.Subordinates.Get(entityID)
			require.NoError(t, err)

			resp, body := requestEnroll(t, app, path, entityID)
			require.Equal(t, http.StatusForbidden, resp.StatusCode, "body: %s", body)

			after, err := backends.Subordinates.Get(entityID)
			require.NoError(t, err)
			assert.Equal(t, model.StatusBlocked, after.Status)
			assert.Equal(t, before.Description, after.Description)
			assert.Equal(t, before.JWKSID, after.JWKSID)
			require.Len(t, after.SubordinateEntityTypes, 1)
			assert.Equal(t, "old_type", after.SubordinateEntityTypes[0].EntityType)
		})
	}
}

func TestEnroll_ActiveEndpointsKeepCurrentBehavior(t *testing.T) {
	t.Run("enroll returns existing statement", func(t *testing.T) {
		app, store, backends, fedEntity := setupEnrollTestApp(t)
		entityID, _ := enrollTestEntity(t)
		seedEnrollSubordinate(t, store, entityID, "old-kid", model.StatusActive)

		resp, body := requestEnroll(t, app, "/enroll", entityID)
		require.Equal(t, http.StatusCreated, resp.StatusCode, "body: %s", body)
		require.NotNil(t, fedEntity.payload)
		assert.Equal(t, entityID, fedEntity.payload.Subject)

		stored, err := backends.Subordinates.Get(entityID)
		require.NoError(t, err)
		require.NotNil(t, stored.JWKS.Keys.Set)
		k, ok := stored.JWKS.Keys.Set.Key(0)
		require.True(t, ok)
		kid, _ := k.KeyID()
		assert.Equal(t, "old-kid", kid)
	})

	t.Run("enroll request returns 204", func(t *testing.T) {
		app, store, backends, _ := setupEnrollTestApp(t)
		entityID, _ := enrollTestEntity(t)
		seedEnrollSubordinate(t, store, entityID, "old-kid", model.StatusActive)

		resp, body := requestEnroll(t, app, "/enroll-request", entityID)
		require.Equal(t, http.StatusNoContent, resp.StatusCode, "body: %s", body)

		stored, err := backends.Subordinates.Get(entityID)
		require.NoError(t, err)
		assert.Equal(t, model.StatusActive, stored.Status)
	})
}

func TestEnroll_NewSubordinate(t *testing.T) {
	for _, tc := range []struct {
		path       string
		wantStatus model.Status
		httpStatus int
	}{
		{path: "/enroll", wantStatus: model.StatusActive, httpStatus: http.StatusCreated},
		{path: "/enroll-request", wantStatus: model.StatusPending, httpStatus: http.StatusAccepted},
	} {
		t.Run(tc.path, func(t *testing.T) {
			app, store, _, _ := setupEnrollTestApp(t)
			entityID, sk := enrollTestEntity(t)

			resp, body := requestEnroll(t, app, tc.path, entityID)
			require.Equal(t, tc.httpStatus, resp.StatusCode, "body: %s", body)

			stored, err := store.SubordinateStorage().Get(entityID)
			require.NoError(t, err)
			require.NotNil(t, stored)
			assert.Equal(t, tc.wantStatus, stored.Status)
			assert.Equal(t, "", stored.Description)
			require.Len(t, stored.SubordinateEntityTypes, 1)
			assert.Equal(
				t, oidfedconst.EntityTypeOpenIDProvider,
				stored.SubordinateEntityTypes[0].EntityType,
			)
			newKey := pubJWKS(t, sk)
			k, ok := newKey.Set.Key(0)
			require.True(t, ok)
			newKID, _ := k.KeyID()
			require.NotNil(t, stored.JWKS.Keys.Set)
			require.Equal(t, 1, stored.JWKS.Keys.Len())
			key, ok := stored.JWKS.Keys.Set.Key(0)
			require.True(t, ok)
			kid, _ := key.KeyID()
			assert.Equal(t, newKID, kid)
		})
	}
}
