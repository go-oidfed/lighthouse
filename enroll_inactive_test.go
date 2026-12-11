package lighthouse

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lib/oidfedconst"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// TestEnrollEndpoints_RefuseInactiveSubordinate verifies that a subordinate
// an operator has set to inactive cannot leave that state through the enroll
// or enroll request endpoint: both answer 403 like for a blocked subordinate
// and the stored record (status and keys) is not changed. The subordinate
// serves a valid Entity Configuration, so a request that is not refused
// reaches the store.
func TestEnrollEndpoints_RefuseInactiveSubordinate(t *testing.T) {
	for _, path := range []string{"/enroll", "/enroll-request"} {
		for _, status := range []model.Status{model.StatusInactive, model.StatusBlocked} {
			t.Run(path+"/"+status.String(), func(t *testing.T) {
				// The subordinate serves a valid Entity Configuration signed
				// with a key that differs from the one stored for it.
				ecSK := rsaKey(t)
				var entityID string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", oidfedconst.ContentTypeEntityStatement)
					_, _ = w.Write(signECWithMetadata(t, ecSK, entityID, nil))
				}))
				t.Cleanup(srv.Close)
				entityID = srv.URL

				storedKeys := pubJWKS(t, rsaKey(t))
				store := newTestStorage(t).SubordinateStorage()
				require.NoError(t, store.Add(model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: entityID,
						Status:   status,
					},
					JWKS: model.NewJWKS(storedKeys),
				}))

				fed := &LightHouse{
					FederationEntity: stubFedEntity{},
					storages:         model.Backends{Subordinates: store},
					fedMetadata:      oidfed.FederationEntityMetadata{},
				}
				require.NoError(t, fed.AddEnrollEndpoint(EndpointConf{Path: "/enroll"}, store, nil))
				require.NoError(t, fed.AddEnrollRequestEndpoint(EndpointConf{Path: "/enroll-request"}, store))
				app := fiber.New()
				app.All("/*", fed.dispatch)

				req := httptest.NewRequest(fiber.MethodGet, path+"?sub="+url.QueryEscape(entityID), nil)
				resp, body := doRequestRaw(t, app, req)

				after, err := store.Get(entityID)
				require.NoError(t, err)
				require.NotNil(t, after)
				assert.Equal(t, status, after.Status, "stored status must not change")
				wantKeys, err := json.Marshal(storedKeys)
				require.NoError(t, err)
				gotKeys, err := json.Marshal(after.JWKS.Keys)
				require.NoError(t, err)
				assert.JSONEq(t, string(wantKeys), string(gotKeys), "stored keys must not be replaced")

				assert.Equal(t, fiber.StatusForbidden, resp.StatusCode, "body: %s", body)
				assertErrBody(t, body, "invalid_request")
			})
		}
	}
}
