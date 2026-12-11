package lighthouse

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// setupReloadTestApp builds a LightHouse whose federation endpoints are loaded
// from the database, and a fiber app that dispatches to them.
func setupReloadTestApp(t *testing.T) (*fiber.App, *LightHouse, model.Backends) {
	t.Helper()
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	backends, err := storage.LoadStorageBackends(
		storage.Config{Driver: storage.DriverSQLite, DSN: dsn, JTIStorageType: storage.JTIStorageDB},
	)
	require.NoError(t, err)
	fed := &LightHouse{
		FederationEntity: stubFedEntity{},
		storages:         backends,
		fedMetadata:      oidfed.FederationEntityMetadata{},
	}
	app := fiber.New()
	app.All("/*", fed.dispatch)
	return app, fed, backends
}

// publishedMetadata returns the federation_entity metadata the entity
// configuration publishes.
func publishedMetadata(t *testing.T, fed *LightHouse, backends model.Backends) map[string]any {
	t.Helper()
	ent := buildDynamicFederationEntity(fed, "https://lighthouse.example.org", backends)
	m, err := ent.(*oidfed.DynamicFederationEntity).Metadata()
	require.NoError(t, err)
	out := map[string]any{}
	if m.FederationEntity != nil {
		bs, err := json.Marshal(m.FederationEntity)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(bs, &out))
	}
	return out
}

// served sends a fetch request and returns the status code and body.
func served(t *testing.T, app *fiber.App) (int, string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/fetch?sub=https://sub.example.org", http.NoBody))
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestReloadEndpoints_FailedAuthDoesNotKeepOpenHandler(t *testing.T) {
	app, fed, backends := setupReloadTestApp(t)
	path := "/fetch"
	_, err := backends.FederationEndpoints.Create(model.AddFederationEndpoint{Type: model.EndpointTypeFetch, Path: &path})
	require.NoError(t, err)
	require.NoError(t, fed.LoadEndpointsFromDB())
	_, body := served(t, app)
	require.NotContains(t, body, "no endpoint registered")
	require.Contains(t, publishedMetadata(t, fed, backends), "federation_fetch_endpoint")

	// Turn auth on without any trust anchor: the endpoint cannot be
	// registered with auth.
	_, err = backends.FederationEndpoints.Update(
		model.EndpointTypeFetch,
		model.AddFederationEndpoint{Type: model.EndpointTypeFetch, Path: &path, AuthEnabled: true},
	)
	require.NoError(t, err)
	require.NoError(t, fed.ReloadEndpointsFromDB())

	_, body = served(t, app)
	require.Contains(t, body, "no endpoint registered", "the old unauthenticated handler is still served")
	require.NotContains(t, publishedMetadata(t, fed, backends), "federation_fetch_endpoint",
		"an endpoint that is not registered is still advertised")
}

func TestReloadEndpoints_DeletedEndpointIsNotAdvertised(t *testing.T) {
	_, fed, backends := setupReloadTestApp(t)
	path := "/fetch"
	_, err := backends.FederationEndpoints.Create(model.AddFederationEndpoint{Type: model.EndpointTypeFetch, Path: &path})
	require.NoError(t, err)
	require.NoError(t, fed.LoadEndpointsFromDB())
	require.Contains(t, publishedMetadata(t, fed, backends), "federation_fetch_endpoint")

	require.NoError(t, backends.FederationEndpoints.Delete(model.EndpointTypeFetch))
	require.NoError(t, fed.ReloadEndpointsFromDB())
	require.NotContains(t, publishedMetadata(t, fed, backends), "federation_fetch_endpoint")
}

// Requests and entity configuration builds run while the admin API reloads
// the endpoints; run with -race.
func TestReloadEndpoints_ConcurrentWithRequests(t *testing.T) {
	app, fed, backends := setupReloadTestApp(t)
	path := "/fetch"
	_, err := backends.FederationEndpoints.Create(model.AddFederationEndpoint{Type: model.EndpointTypeFetch, Path: &path})
	require.NoError(t, err)
	enroll := "/enroll"
	_, err = backends.FederationEndpoints.Create(model.AddFederationEndpoint{Type: model.EndpointTypeEnroll, Path: &enroll})
	require.NoError(t, err)
	require.NoError(t, fed.LoadEndpointsFromDB())

	ent := buildDynamicFederationEntity(fed, "https://lighthouse.example.org", backends).(*oidfed.DynamicFederationEntity)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 20 {
				if err := fed.ReloadEndpointsFromDB(); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Go(func() {
		for range 20 {
			req := httptest.NewRequest(http.MethodGet, "/fetch?sub=https://sub.example.org", http.NoBody)
			if _, err := app.Test(req); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Go(func() {
		for range 20 {
			if _, err := ent.Metadata(); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Wait()
}
