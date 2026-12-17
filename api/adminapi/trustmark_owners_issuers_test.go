package adminapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// --- MOCKS ---

type mockTrustMarkOwnersStore struct {
	model.TrustMarkOwnersStore
	listFn       func() ([]model.TrustMarkOwner, error)
	createFn     func(owner model.AddTrustMarkOwner) (*model.TrustMarkOwner, error)
	getFn        func(id string) (*model.TrustMarkOwner, error)
	updateFn     func(id string, owner model.AddTrustMarkOwner) (*model.TrustMarkOwner, error)
	patchFn      func(id string, owner model.PatchTrustMarkOwner) (*model.TrustMarkOwner, error)
	deleteFn     func(id string) error
	typesFn      func(id string) ([]uint, error)
	setTypesFn   func(id string, typeIdents []string) ([]uint, error)
	addTypeFn    func(id string, typeID uint) ([]uint, error)
	deleteTypeFn func(id string, typeID uint) ([]uint, error)
}

func (m *mockTrustMarkOwnersStore) List() ([]model.TrustMarkOwner, error) {
	if m.listFn != nil {
		return m.listFn()
	}
	return nil, nil
}
func (m *mockTrustMarkOwnersStore) Create(owner model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
	if m.createFn != nil {
		return m.createFn(owner)
	}
	return &model.TrustMarkOwner{EntityID: owner.EntityID}, nil
}
func (m *mockTrustMarkOwnersStore) Get(id string) (*model.TrustMarkOwner, error) {
	if m.getFn != nil {
		return m.getFn(id)
	}
	return nil, nil
}
func (m *mockTrustMarkOwnersStore) Update(id string, owner model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
	if m.updateFn != nil {
		return m.updateFn(id, owner)
	}
	return &model.TrustMarkOwner{EntityID: owner.EntityID}, nil
}
func (m *mockTrustMarkOwnersStore) Patch(id string, owner model.PatchTrustMarkOwner) (*model.TrustMarkOwner, error) {
	if m.patchFn != nil {
		return m.patchFn(id, owner)
	}
	return &model.TrustMarkOwner{}, nil
}
func (m *mockTrustMarkOwnersStore) Delete(id string) error {
	if m.deleteFn != nil {
		return m.deleteFn(id)
	}
	return nil
}
func (m *mockTrustMarkOwnersStore) Types(id string) ([]uint, error) {
	if m.typesFn != nil {
		return m.typesFn(id)
	}
	return nil, nil
}
func (m *mockTrustMarkOwnersStore) SetTypes(id string, typeIdents []string) ([]uint, error) {
	if m.setTypesFn != nil {
		return m.setTypesFn(id, typeIdents)
	}
	return nil, nil
}
func (m *mockTrustMarkOwnersStore) AddType(id string, typeID uint) ([]uint, error) {
	if m.addTypeFn != nil {
		return m.addTypeFn(id, typeID)
	}
	return nil, nil
}
func (m *mockTrustMarkOwnersStore) DeleteType(id string, typeID uint) ([]uint, error) {
	if m.deleteTypeFn != nil {
		return m.deleteTypeFn(id, typeID)
	}
	return nil, nil
}

type mockTrustMarkTypesStoreForOwners struct {
	model.TrustMarkTypesStore
	getFn func(id string) (*model.TrustMarkType, error)
}

func (m *mockTrustMarkTypesStoreForOwners) Get(id string) (*model.TrustMarkType, error) {
	if m.getFn != nil {
		return m.getFn(id)
	}
	return &model.TrustMarkType{ID: 1, TrustMarkType: "type-" + id}, nil
}

type mockTrustMarkIssuersStore struct {
	model.TrustMarkIssuersStore
	listFn       func() ([]model.TrustMarkIssuer, error)
	createFn     func(issuer model.AddTrustMarkIssuer) (*model.TrustMarkIssuer, error)
	getFn        func(id string) (*model.TrustMarkIssuer, error)
	updateFn     func(id string, issuer model.AddTrustMarkIssuer) (*model.TrustMarkIssuer, error)
	patchFn      func(id string, issuer model.PatchTrustMarkIssuer) (*model.TrustMarkIssuer, error)
	deleteFn     func(id string) error
	typesFn      func(id string) ([]uint, error)
	setTypesFn   func(id string, typeIdents []string) ([]uint, error)
	addTypeFn    func(id string, typeID uint) ([]uint, error)
	deleteTypeFn func(id string, typeID uint) ([]uint, error)
}

func (m *mockTrustMarkIssuersStore) List() ([]model.TrustMarkIssuer, error) {
	if m.listFn != nil {
		return m.listFn()
	}
	return nil, nil
}
func (m *mockTrustMarkIssuersStore) Create(issuer model.AddTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
	if m.createFn != nil {
		return m.createFn(issuer)
	}
	return &model.TrustMarkIssuer{Issuer: issuer.Issuer}, nil
}
func (m *mockTrustMarkIssuersStore) Get(id string) (*model.TrustMarkIssuer, error) {
	if m.getFn != nil {
		return m.getFn(id)
	}
	return nil, nil
}
func (m *mockTrustMarkIssuersStore) Update(id string, issuer model.AddTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
	if m.updateFn != nil {
		return m.updateFn(id, issuer)
	}
	return &model.TrustMarkIssuer{Issuer: issuer.Issuer}, nil
}
func (m *mockTrustMarkIssuersStore) Patch(id string, issuer model.PatchTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
	if m.patchFn != nil {
		return m.patchFn(id, issuer)
	}
	return &model.TrustMarkIssuer{}, nil
}
func (m *mockTrustMarkIssuersStore) Delete(id string) error {
	if m.deleteFn != nil {
		return m.deleteFn(id)
	}
	return nil
}
func (m *mockTrustMarkIssuersStore) Types(id string) ([]uint, error) {
	if m.typesFn != nil {
		return m.typesFn(id)
	}
	return nil, nil
}
func (m *mockTrustMarkIssuersStore) SetTypes(id string, typeIdents []string) ([]uint, error) {
	if m.setTypesFn != nil {
		return m.setTypesFn(id, typeIdents)
	}
	return nil, nil
}
func (m *mockTrustMarkIssuersStore) AddType(id string, typeID uint) ([]uint, error) {
	if m.addTypeFn != nil {
		return m.addTypeFn(id, typeID)
	}
	return nil, nil
}
func (m *mockTrustMarkIssuersStore) DeleteType(id string, typeID uint) ([]uint, error) {
	if m.deleteTypeFn != nil {
		return m.deleteTypeFn(id, typeID)
	}
	return nil, nil
}

// --- SETUP HELPERS ---

func setupTrustMarkOwnersApp(t *testing.T, ownersStore model.TrustMarkOwnersStore, typesStore model.TrustMarkTypesStore) *fiber.App {
	t.Helper()
	app := fiber.New()
	registerTrustMarkOwners(app, ownersStore, typesStore, false)
	return app
}

func setupTrustMarkIssuersApp(t *testing.T, issuersStore model.TrustMarkIssuersStore, typesStore model.TrustMarkTypesStore) *fiber.App {
	t.Helper()
	app := fiber.New()
	registerTrustMarkIssuers(app, issuersStore, typesStore, false)
	return app
}

// --- TESTS ---

func TestTrustMarkOwnersHandlers_List(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			listFn: func() ([]model.TrustMarkOwner, error) {
				return []model.TrustMarkOwner{{EntityID: "owner1"}}, nil
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/owners", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "owner1") {
			t.Errorf("Expected response to contain 'owner1'")
		}
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			listFn: func() ([]model.TrustMarkOwner, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/owners", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkOwnersHandlers_Create(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		body := `{"entity_id": "owner1", "jwks": {"keys": [{"kty": "RSA", "n": "` + testRSAKeyN + `", "e": "AQAB", "kid": "owner-k"}]}}`
		req := httptest.NewRequest("POST", "/trust-marks/owners", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)

		requireStatus(t, resp, respBody, http.StatusCreated)
		if !strings.Contains(string(respBody), "owner1") {
			t.Errorf("Expected response to contain 'owner1'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkOwnersApp(t, &mockTrustMarkOwnersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/owners", strings.NewReader(`invalid json`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("OwnerIDNotAllowed", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkOwnersApp(t, &mockTrustMarkOwnersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/owners", strings.NewReader(`{"owner_id": 123, "entity_id": "owner1"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("MissingEntityID", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkOwnersApp(t, &mockTrustMarkOwnersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/owners", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("MissingJWKS", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkOwnersApp(t, &mockTrustMarkOwnersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/owners", strings.NewReader(`{"entity_id": "owner1"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("AlreadyExists", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			createFn: func(_ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.AlreadyExistsError("exists")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/owners", strings.NewReader(`{"entity_id": "owner1", "jwks": {"keys": [{"kty": "RSA", "n": "`+testRSAKeyN+`", "e": "AQAB", "kid": "owner-k"}]}}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusConflict, "invalid_request")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			createFn: func(_ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/owners", strings.NewReader(`{"entity_id": "owner1", "jwks": {"keys": [{"kty": "RSA", "n": "`+testRSAKeyN+`", "e": "AQAB", "kid": "owner-k"}]}}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkOwnersHandlers_Get(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			getFn: func(_ string) (*model.TrustMarkOwner, error) {
				return &model.TrustMarkOwner{EntityID: "owner1"}, nil
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/owners/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "owner1") {
			t.Errorf("Expected response to contain 'owner1'")
		}
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			getFn: func(_ string) (*model.TrustMarkOwner, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/owners/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})
}

func TestTrustMarkOwnersHandlers_Update(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		body := `{"entity_id": "owner2"}`
		req := httptest.NewRequest("PUT", "/trust-marks/owners/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)

		requireStatus(t, resp, respBody, http.StatusOK)
		if !strings.Contains(string(respBody), "owner2") {
			t.Errorf("Expected response to contain 'owner2'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkOwnersApp(t, &mockTrustMarkOwnersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/owners/1", strings.NewReader(`invalid`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			updateFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/owners/1", strings.NewReader(`{"entity_id": "owner2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("AlreadyExists", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			updateFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.AlreadyExistsError("exists")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/owners/1", strings.NewReader(`{"entity_id": "owner2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusConflict, "invalid_request")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			updateFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/owners/1", strings.NewReader(`{"entity_id": "owner2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkOwnersHandlers_Delete(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("DELETE", "/trust-marks/owners/1", http.NoBody)
		resp, bodyBytes := doRequest(t, app, req)

		requireStatus(t, resp, bodyBytes, http.StatusNoContent)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			deleteFn: func(_ string) error {
				return model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("DELETE", "/trust-marks/owners/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})
}

func TestTrustMarkOwnersHandlers_TypesList(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			typesFn: func(_ string) ([]uint, error) {
				return []uint{1, 2}, nil
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/owners/1/types", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "type-1") || !strings.Contains(string(body), "type-2") {
			t.Errorf("Expected response to contain 'type-1' and 'type-2'")
		}
	})

	t.Run("OwnerNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			typesFn: func(_ string) ([]uint, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/owners/1/types", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("LoadTypesError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			typesFn: func(_ string) ([]uint, error) {
				return []uint{1, 2}, nil
			},
		}
		mockTypesStore := &mockTrustMarkTypesStoreForOwners{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, mockTypesStore)

		req := httptest.NewRequest("GET", "/trust-marks/owners/1/types", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkOwnersHandlers_TypesSet(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			setTypesFn: func(_ string, _ []string) ([]uint, error) {
				return []uint{3}, nil
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/owners/1/types", strings.NewReader(`["typeA"]`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "type-3") {
			t.Errorf("Expected response to contain 'type-3'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkOwnersApp(t, &mockTrustMarkOwnersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/owners/1/types", strings.NewReader(`invalid`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("OwnerNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			setTypesFn: func(_ string, _ []string) ([]uint, error) {
				return nil, errors.New("db error") // Generic error since SetTypes doesn't explicitly return NotFound yet
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/owners/1/types", strings.NewReader(`["typeA"]`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})

	t.Run("LoadTypesError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			setTypesFn: func(_ string, _ []string) ([]uint, error) {
				return []uint{1}, nil
			},
		}
		mockTypesStore := &mockTrustMarkTypesStoreForOwners{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, mockTypesStore)

		req := httptest.NewRequest("PUT", "/trust-marks/owners/1/types", strings.NewReader(`["typeA"]`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkOwnersHandlers_TypesAdd(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			addTypeFn: func(_ string, _ uint) ([]uint, error) {
				return []uint{4}, nil
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/owners/1/types", strings.NewReader("4"))
		req.Header.Set("Content-Type", "text/plain")
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusCreated)
		if !strings.Contains(string(body), "type-4") {
			t.Errorf("Expected response to contain 'type-4'")
		}
	})

	t.Run("InvalidBodyNotInt", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkOwnersApp(t, &mockTrustMarkOwnersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/owners/1/types", strings.NewReader("not_an_int"))
		req.Header.Set("Content-Type", "text/plain")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("OwnerNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			addTypeFn: func(_ string, _ uint) ([]uint, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/owners/1/types", strings.NewReader("4"))
		req.Header.Set("Content-Type", "text/plain")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})

	t.Run("LoadTypesError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			addTypeFn: func(_ string, _ uint) ([]uint, error) {
				return []uint{4}, nil
			},
		}
		mockTypesStore := &mockTrustMarkTypesStoreForOwners{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, mockTypesStore)

		req := httptest.NewRequest("POST", "/trust-marks/owners/1/types", strings.NewReader("4"))
		req.Header.Set("Content-Type", "text/plain")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkOwnersHandlers_TypesDelete(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			deleteTypeFn: func(_ string, _ uint) ([]uint, error) {
				return []uint{}, nil
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("DELETE", "/trust-marks/owners/1/types/2", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)

		var typeIDs []uint
		if err := json.Unmarshal(body, &typeIDs); err != nil {
			t.Fatalf("Failed to unmarshal response: %v", err)
		}
		if len(typeIDs) != 0 {
			t.Errorf("Expected empty type IDs list, got %d items", len(typeIDs))
		}
	})

	t.Run("TypeNotFound", func(t *testing.T) {
		t.Parallel()
		mockTypesStore := &mockTrustMarkTypesStoreForOwners{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkOwnersApp(t, &mockTrustMarkOwnersStore{}, mockTypesStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/owners/1/types/2", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("DeleteError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkOwnersStore{
			deleteTypeFn: func(_ string, _ uint) ([]uint, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkOwnersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("DELETE", "/trust-marks/owners/1/types/2", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestGlobalTrustMarkIssuersHandlers_List(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			listFn: func() ([]model.TrustMarkIssuer, error) {
				return []model.TrustMarkIssuer{{Issuer: "issuer1"}}, nil
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/issuers", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "issuer1") {
			t.Errorf("Expected response to contain 'issuer1'")
		}
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			listFn: func() ([]model.TrustMarkIssuer, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/issuers", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestGlobalTrustMarkIssuersHandlers_Create(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		body := `{"issuer": "issuer1"}`
		req := httptest.NewRequest("POST", "/trust-marks/issuers", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)

		requireStatus(t, resp, respBody, http.StatusCreated)
		if !strings.Contains(string(respBody), "issuer1") {
			t.Errorf("Expected response to contain 'issuer1'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkIssuersApp(t, &mockTrustMarkIssuersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/issuers", strings.NewReader(`invalid json`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("IssuerIDNotAllowed", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkIssuersApp(t, &mockTrustMarkIssuersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/issuers", strings.NewReader(`{"issuer_id": 123, "issuer": "issuer1"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("MissingIssuer", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkIssuersApp(t, &mockTrustMarkIssuersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/issuers", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("AlreadyExists", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			createFn: func(_ model.AddTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
				return nil, model.AlreadyExistsError("exists")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/issuers", strings.NewReader(`{"issuer": "issuer1"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusConflict, "invalid_request")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			createFn: func(_ model.AddTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/issuers", strings.NewReader(`{"issuer": "issuer1"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestGlobalTrustMarkIssuersHandlers_Get(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			getFn: func(_ string) (*model.TrustMarkIssuer, error) {
				return &model.TrustMarkIssuer{Issuer: "issuer1"}, nil
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/issuers/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "issuer1") {
			t.Errorf("Expected response to contain 'issuer1'")
		}
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			getFn: func(_ string) (*model.TrustMarkIssuer, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/issuers/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})
}

func TestGlobalTrustMarkIssuersHandlers_Update(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		body := `{"issuer": "issuer2"}`
		req := httptest.NewRequest("PUT", "/trust-marks/issuers/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)

		requireStatus(t, resp, respBody, http.StatusOK)
		if !strings.Contains(string(respBody), "issuer2") {
			t.Errorf("Expected response to contain 'issuer2'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkIssuersApp(t, &mockTrustMarkIssuersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/issuers/1", strings.NewReader(`invalid`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			updateFn: func(_ string, _ model.AddTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/issuers/1", strings.NewReader(`{"issuer": "issuer2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("AlreadyExists", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			updateFn: func(_ string, _ model.AddTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
				return nil, model.AlreadyExistsError("exists")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/issuers/1", strings.NewReader(`{"issuer": "issuer2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusConflict, "invalid_request")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			updateFn: func(_ string, _ model.AddTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/issuers/1", strings.NewReader(`{"issuer": "issuer2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestGlobalTrustMarkIssuersHandlers_Delete(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("DELETE", "/trust-marks/issuers/1", http.NoBody)
		resp, bodyBytes := doRequest(t, app, req)

		requireStatus(t, resp, bodyBytes, http.StatusNoContent)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			deleteFn: func(_ string) error {
				return model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("DELETE", "/trust-marks/issuers/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})
}

func TestGlobalTrustMarkIssuersHandlers_TypesList(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			typesFn: func(_ string) ([]uint, error) {
				return []uint{1, 2}, nil
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/issuers/1/types", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "type-1") || !strings.Contains(string(body), "type-2") {
			t.Errorf("Expected response to contain 'type-1' and 'type-2'")
		}
	})

	t.Run("IssuerNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			typesFn: func(_ string) ([]uint, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("GET", "/trust-marks/issuers/1/types", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("LoadTypesError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			typesFn: func(_ string) ([]uint, error) {
				return []uint{1, 2}, nil
			},
		}
		mockTypesStore := &mockTrustMarkTypesStoreForOwners{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, mockTypesStore)

		req := httptest.NewRequest("GET", "/trust-marks/issuers/1/types", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestGlobalTrustMarkIssuersHandlers_TypesSet(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			setTypesFn: func(_ string, _ []string) ([]uint, error) {
				return []uint{3}, nil
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/issuers/1/types", strings.NewReader(`["typeA"]`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "type-3") {
			t.Errorf("Expected response to contain 'type-3'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkIssuersApp(t, &mockTrustMarkIssuersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/issuers/1/types", strings.NewReader(`invalid`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("IssuerNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			setTypesFn: func(_ string, _ []string) ([]uint, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("PUT", "/trust-marks/issuers/1/types", strings.NewReader(`["typeA"]`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})

	t.Run("LoadTypesError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			setTypesFn: func(_ string, _ []string) ([]uint, error) {
				return []uint{1}, nil
			},
		}
		mockTypesStore := &mockTrustMarkTypesStoreForOwners{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, mockTypesStore)

		req := httptest.NewRequest("PUT", "/trust-marks/issuers/1/types", strings.NewReader(`["typeA"]`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestGlobalTrustMarkIssuersHandlers_TypesAdd(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			addTypeFn: func(_ string, _ uint) ([]uint, error) {
				return []uint{4}, nil
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/issuers/1/types", strings.NewReader("4"))
		req.Header.Set("Content-Type", "text/plain")
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusCreated)
		if !strings.Contains(string(body), "type-4") {
			t.Errorf("Expected response to contain 'type-4'")
		}
	})

	t.Run("InvalidBodyNotInt", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkIssuersApp(t, &mockTrustMarkIssuersStore{}, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/issuers/1/types", strings.NewReader("not_an_int"))
		req.Header.Set("Content-Type", "text/plain")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("IssuerNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			addTypeFn: func(_ string, _ uint) ([]uint, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("POST", "/trust-marks/issuers/1/types", strings.NewReader("4"))
		req.Header.Set("Content-Type", "text/plain")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})

	t.Run("LoadTypesError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			addTypeFn: func(_ string, _ uint) ([]uint, error) {
				return []uint{4}, nil
			},
		}
		mockTypesStore := &mockTrustMarkTypesStoreForOwners{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, mockTypesStore)

		req := httptest.NewRequest("POST", "/trust-marks/issuers/1/types", strings.NewReader("4"))
		req.Header.Set("Content-Type", "text/plain")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestGlobalTrustMarkIssuersHandlers_TypesDelete(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			deleteTypeFn: func(_ string, _ uint) ([]uint, error) {
				return []uint{}, nil
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("DELETE", "/trust-marks/issuers/1/types/2", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)

		var typeIDs []uint
		if err := json.Unmarshal(body, &typeIDs); err != nil {
			t.Fatalf("Failed to unmarshal response: %v", err)
		}
		if len(typeIDs) != 0 {
			t.Errorf("Expected empty type IDs list, got %d items", len(typeIDs))
		}
	})

	t.Run("TypeNotFound", func(t *testing.T) {
		t.Parallel()
		mockTypesStore := &mockTrustMarkTypesStoreForOwners{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkIssuersApp(t, &mockTrustMarkIssuersStore{}, mockTypesStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/issuers/1/types/2", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("DeleteError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkIssuersStore{
			deleteTypeFn: func(_ string, _ uint) ([]uint, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkIssuersApp(t, mockStore, &mockTrustMarkTypesStoreForOwners{})

		req := httptest.NewRequest("DELETE", "/trust-marks/issuers/1/types/2", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

// TestTrustMarkOwnersHandlers_Patch verifies PATCH partially updates an owner
// (merge-patch): description and jwks are passed to storage, trust_mark_types
// is applied via SetTypes, and the merged owner is returned.
func TestTrustMarkOwnersHandlers_Patch(t *testing.T) {
	t.Parallel()
	var gotPatch model.PatchTrustMarkOwner
	var gotTypes []string
	mockStore := &mockTrustMarkOwnersStore{
		patchFn: func(_ string, owner model.PatchTrustMarkOwner) (*model.TrustMarkOwner, error) {
			gotPatch = owner
			return &model.TrustMarkOwner{EntityID: "kept"}, nil
		},
		setTypesFn: func(_ string, typeIdents []string) ([]uint, error) {
			gotTypes = typeIdents
			return []uint{1}, nil
		},
	}
	app := setupTrustMarkOwnersApp(t, mockStore, nil)

	req := httptest.NewRequest("PATCH", "/trust-marks/owners/1", strings.NewReader(`{"description":"d1","trust_mark_types":["t1"]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	if gotPatch.Description == nil || *gotPatch.Description != "d1" {
		t.Errorf("patch description not forwarded, got %v", gotPatch.Description)
	}
	if len(gotTypes) != 1 || gotTypes[0] != "t1" {
		t.Errorf("trust_mark_types not forwarded, got %v", gotTypes)
	}
	if !strings.Contains(string(respBody), "kept") {
		t.Errorf("response must carry the patched owner, got %s", respBody)
	}

	// null clears description and jwks (merge-patch): description resolves to
	// empty string, jwks to an empty (clear) JWKS.
	req = httptest.NewRequest("PATCH", "/trust-marks/owners/1", strings.NewReader(`{"description":null,"jwks":null}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	if gotPatch.Description == nil || *gotPatch.Description != "" {
		t.Errorf("null description must resolve to empty string, got %v", gotPatch.Description)
	}
	if gotPatch.JWKS == nil || !gotPatch.JWKS.IsEmpty() {
		t.Errorf("null jwks must resolve to an empty (clear) JWKS, got %+v", gotPatch.JWKS)
	}

	// PATCH on a missing owner → 404.
	mockStore.patchFn = func(_ string, _ model.PatchTrustMarkOwner) (*model.TrustMarkOwner, error) {
		return nil, model.NotFoundError("not found")
	}
	req = httptest.NewRequest("PATCH", "/trust-marks/owners/1", strings.NewReader(`{"description":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	assertErrorResponse(t, resp, respBody, http.StatusNotFound, "not_found")
}

// TestTrustMarkIssuersHandlers_Patch verifies PATCH partially updates a global
// issuer (merge-patch): description is passed to storage stub and
// trust_mark_types is applied via SetTypes.
func TestTrustMarkIssuersHandlers_Patch(t *testing.T) {
	t.Parallel()
	var gotPatch model.PatchTrustMarkIssuer
	var gotTypes []string
	mockStore := &mockTrustMarkIssuersStore{
		patchFn: func(_ string, issuer model.PatchTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
			gotPatch = issuer
			return &model.TrustMarkIssuer{Issuer: "kept"}, nil
		},
		setTypesFn: func(_ string, typeIdents []string) ([]uint, error) {
			gotTypes = typeIdents
			return []uint{1}, nil
		},
	}
	app := setupTrustMarkIssuersApp(t, mockStore, nil)

	req := httptest.NewRequest("PATCH", "/trust-marks/issuers/1", strings.NewReader(`{"description":"d1","trust_mark_types":["t1"]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	if gotPatch.Description == nil || *gotPatch.Description != "d1" {
		t.Errorf("patch description not forwarded, got %v", gotPatch.Description)
	}
	if len(gotTypes) != 1 || gotTypes[0] != "t1" {
		t.Errorf("trust_mark_types not forwarded, got %v", gotTypes)
	}
	if !strings.Contains(string(respBody), "kept") {
		t.Errorf("response must carry the patched issuer, got %s", respBody)
	}

	// null clears the description (merge-patch): resolved to empty string.
	req = httptest.NewRequest("PATCH", "/trust-marks/issuers/1", strings.NewReader(`{"description":null}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	if gotPatch.Description == nil || *gotPatch.Description != "" {
		t.Errorf("null must resolve to empty description, got %v", gotPatch.Description)
	}

	// PATCH on a missing issuer → 404.
	mockStore.patchFn = func(_ string, _ model.PatchTrustMarkIssuer) (*model.TrustMarkIssuer, error) {
		return nil, model.NotFoundError("not found")
	}
	req = httptest.NewRequest("PATCH", "/trust-marks/issuers/1", strings.NewReader(`{"description":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	assertErrorResponse(t, resp, respBody, http.StatusNotFound, "not_found")
}
