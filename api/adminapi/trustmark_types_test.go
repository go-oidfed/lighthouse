package adminapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// --- MOCKS ---

type mockTrustMarkTypesStore struct {
	model.TrustMarkTypesStore
	listFn                 func() ([]model.TrustMarkType, error)
	createFn               func(req model.AddTrustMarkType) (*model.TrustMarkType, error)
	getFn                  func(id string) (*model.TrustMarkType, error)
	updateFn               func(id string, req model.AddTrustMarkType) (*model.TrustMarkType, error)
	deleteFn               func(id string) error
	listIssuersFn          func(id string) ([]model.TrustMarkIssuer, error)
	setIssuersFn           func(id string, issuers []model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error)
	addIssuerFn            func(id string, issuer model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error)
	deleteIssuerByIDFn     func(id string, issuerID uint) ([]model.TrustMarkIssuer, error)
	deleteIssuerByStringFn func(id string, issuer string) ([]model.TrustMarkIssuer, error)
	getOwnerFn             func(id string) (*model.TrustMarkOwner, error)
	createOwnerFn          func(id string, req model.AddTrustMarkOwner) (*model.TrustMarkOwner, error)
	updateOwnerFn          func(id string, req model.AddTrustMarkOwner) (*model.TrustMarkOwner, error)
	deleteOwnerFn          func(id string) error

	ownersByTypeFn  func() (oidfed.TrustMarkOwners, error)
	issuersByTypeFn func() (oidfed.AllowedTrustMarkIssuers, error)
}

func (m *mockTrustMarkTypesStore) List() ([]model.TrustMarkType, error) {
	if m.listFn != nil {
		return m.listFn()
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) Create(req model.AddTrustMarkType) (*model.TrustMarkType, error) {
	if m.createFn != nil {
		return m.createFn(req)
	}
	return &model.TrustMarkType{TrustMarkType: req.TrustMarkType}, nil
}
func (m *mockTrustMarkTypesStore) Get(id string) (*model.TrustMarkType, error) {
	if m.getFn != nil {
		return m.getFn(id)
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) Update(id string, req model.AddTrustMarkType) (*model.TrustMarkType, error) {
	if m.updateFn != nil {
		return m.updateFn(id, req)
	}
	return &model.TrustMarkType{TrustMarkType: "updated-" + id}, nil
}
func (m *mockTrustMarkTypesStore) Delete(id string) error {
	if m.deleteFn != nil {
		return m.deleteFn(id)
	}
	return nil
}
func (m *mockTrustMarkTypesStore) ListIssuers(id string) ([]model.TrustMarkIssuer, error) {
	if m.listIssuersFn != nil {
		return m.listIssuersFn(id)
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) SetIssuers(id string, issuers []model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
	if m.setIssuersFn != nil {
		return m.setIssuersFn(id, issuers)
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) AddIssuer(id string, issuer model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
	if m.addIssuerFn != nil {
		return m.addIssuerFn(id, issuer)
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) DeleteIssuerByID(id string, issuerID uint) ([]model.TrustMarkIssuer, error) {
	if m.deleteIssuerByIDFn != nil {
		return m.deleteIssuerByIDFn(id, issuerID)
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) DeleteIssuerByString(id string, issuer string) ([]model.TrustMarkIssuer, error) {
	if m.deleteIssuerByStringFn != nil {
		return m.deleteIssuerByStringFn(id, issuer)
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) GetOwner(id string) (*model.TrustMarkOwner, error) {
	if m.getOwnerFn != nil {
		return m.getOwnerFn(id)
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) CreateOwner(id string, req model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
	if m.createOwnerFn != nil {
		return m.createOwnerFn(id, req)
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) UpdateOwner(id string, req model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
	if m.updateOwnerFn != nil {
		return m.updateOwnerFn(id, req)
	}
	return nil, nil
}
func (m *mockTrustMarkTypesStore) DeleteOwner(id string) error {
	if m.deleteOwnerFn != nil {
		return m.deleteOwnerFn(id)
	}
	return nil
}

func (m *mockTrustMarkTypesStore) OwnersByType() (oidfed.TrustMarkOwners, error) {
	if m.ownersByTypeFn != nil {
		return m.ownersByTypeFn()
	}
	return nil, nil
}

func (m *mockTrustMarkTypesStore) IssuersByType() (oidfed.AllowedTrustMarkIssuers, error) {
	if m.issuersByTypeFn != nil {
		return m.issuersByTypeFn()
	}
	return nil, nil
}

// --- SETUP HELPERS ---

func setupTrustMarkTypesApp(t *testing.T, typesStore model.TrustMarkTypesStore) *fiber.App {
	t.Helper()
	app := fiber.New()
	backends := model.Backends{
		TrustMarkTypes: typesStore,
		Transaction: func(fn model.TransactionFunc) error {
			// for tests, just run the function with the same backends
			return fn(&model.Backends{TrustMarkTypes: typesStore})
		},
	}
	registerTrustMarkTypes(app, backends, false)
	return app
}

// --- TESTS ---

func TestTrustMarkTypesHandlers_List(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			listFn: func() ([]model.TrustMarkType, error) {
				return []model.TrustMarkType{{TrustMarkType: "type1"}}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "type1") {
			t.Errorf("Expected response to contain 'type1'")
		}
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			listFn: func() ([]model.TrustMarkType, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkTypesHandlers_Create(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{}
		app := setupTrustMarkTypesApp(t, mockStore)

		body := `{"trust_mark_type": "type1"}`
		req := httptest.NewRequest("POST", "/trust-marks/types", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)

		requireStatus(t, resp, respBody, http.StatusCreated)
		if !strings.Contains(string(respBody), "type1") {
			t.Errorf("Expected response to contain 'type1'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("POST", "/trust-marks/types", strings.NewReader(`invalid json`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("MissingType", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("POST", "/trust-marks/types", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("InlineOwnerMissingJWKS", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("POST", "/trust-marks/types", strings.NewReader(`{"trust_mark_type": "t1", "trust_mark_owner": {"entity_id": "owner1"}}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("AlreadyExists", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			createFn: func(_ model.AddTrustMarkType) (*model.TrustMarkType, error) {
				return nil, model.AlreadyExistsError("exists")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("POST", "/trust-marks/types", strings.NewReader(`{"trust_mark_type": "type1"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusConflict, "invalid_request")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			createFn: func(_ model.AddTrustMarkType) (*model.TrustMarkType, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("POST", "/trust-marks/types", strings.NewReader(`{"trust_mark_type": "type1"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkTypesHandlers_Get(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return &model.TrustMarkType{TrustMarkType: "type1"}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "type1") {
			t.Errorf("Expected response to contain 'type1'")
		}
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			getFn: func(_ string) (*model.TrustMarkType, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})
}

func TestTrustMarkTypesHandlers_Update(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{}
		app := setupTrustMarkTypesApp(t, mockStore)

		body := `{"trust_mark_type": "type2"}`
		req := httptest.NewRequest("PUT", "/trust-marks/types/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)

		requireStatus(t, resp, respBody, http.StatusOK)
		if !strings.Contains(string(respBody), "updated-1") { // Default mock return
			t.Errorf("Expected response to contain 'updated-1', got %s", string(respBody))
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("PUT", "/trust-marks/types/1", strings.NewReader(`invalid`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("MissingType", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("PUT", "/trust-marks/types/1", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("SuccessWithOwnerAndIssuers", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			updateFn: func(_ string, _ model.AddTrustMarkType) (*model.TrustMarkType, error) {
				return &model.TrustMarkType{TrustMarkType: "tx-updated"}, nil
			},
			updateOwnerFn: func(_ string, req model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return &model.TrustMarkOwner{EntityID: req.EntityID}, nil
			},
			setIssuersFn: func(_ string, _ []model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
				return []model.TrustMarkIssuer{}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		body := `{"trust_mark_type": "type3", "owner": {"entity_id": "owner1"}, "issuers": [{"issuer": "iss1"}]}`
		req := httptest.NewRequest("PUT", "/trust-marks/types/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)

		requireStatus(t, resp, respBody, http.StatusOK)
		if !strings.Contains(string(respBody), "tx-updated") {
			t.Errorf("Expected response to contain 'tx-updated'")
		}
	})

	t.Run("TxError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			updateFn: func(_ string, _ model.AddTrustMarkType) (*model.TrustMarkType, error) {
				return nil, errors.New("tx error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		body := `{"trust_mark_type": "type3", "owner": {"entity_id": "owner1"}}`
		req := httptest.NewRequest("PUT", "/trust-marks/types/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)

		assertErrorResponse(t, resp, respBody, http.StatusInternalServerError, "server_error")
	})

	t.Run("OwnerNotFound/AutoCreates", func(t *testing.T) {
		t.Parallel()
		createCalled := false
		mockStore := &mockTrustMarkTypesStore{
			updateFn: func(_ string, _ model.AddTrustMarkType) (*model.TrustMarkType, error) {
				return &model.TrustMarkType{TrustMarkType: "updated"}, nil
			},
			updateOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.NotFoundError("owner not found")
			},
			createOwnerFn: func(_ string, req model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				createCalled = true
				return &model.TrustMarkOwner{EntityID: req.EntityID}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		// OwnerID is nil → should auto-create
		body := `{"trust_mark_type": "t1", "trust_mark_owner": {"entity_id": "new-owner", "jwks": {"keys": [{"kty": "RSA", "n": "` + testRSAKeyN + `", "e": "AQAB", "kid": "owner-k"}]}}}`
		req := httptest.NewRequest("PUT", "/trust-marks/types/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, bodyBytes := doRequest(t, app, req)
		requireStatus(t, resp, bodyBytes, http.StatusOK)

		if !createCalled {
			t.Errorf("Expected CreateOwner to be called when UpdateOwner returns NotFound and OwnerID is nil")
		}
	})

	t.Run("OwnerNotFound/WithOwnerID", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			updateFn: func(_ string, _ model.AddTrustMarkType) (*model.TrustMarkType, error) {
				return &model.TrustMarkType{TrustMarkType: "updated"}, nil
			},
			updateOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.NotFoundError("owner not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		// OwnerID is set → should NOT auto-create, should return NotFound
		body := `{"trust_mark_type": "t1", "trust_mark_owner": {"entity_id": "owner1", "owner_id": "99"}}`
		req := httptest.NewRequest("PUT", "/trust-marks/types/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)
		assertErrorResponse(t, resp, respBody, http.StatusNotFound, "not_found")
	})

	t.Run("OwnerAutoCreate/Fails", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			updateFn: func(_ string, _ model.AddTrustMarkType) (*model.TrustMarkType, error) {
				return &model.TrustMarkType{TrustMarkType: "updated"}, nil
			},
			updateOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.NotFoundError("owner not found")
			},
			createOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, errors.New("db insert failed")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		body := `{"trust_mark_type": "t1", "trust_mark_owner": {"entity_id": "new-owner", "jwks": {"keys": [{"kty": "RSA", "n": "` + testRSAKeyN + `", "e": "AQAB", "kid": "owner-k"}]}}}`
		req := httptest.NewRequest("PUT", "/trust-marks/types/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)
		assertErrorResponse(t, resp, respBody, http.StatusInternalServerError, "server_error")
	})

	t.Run("AlreadyExists/Conflict", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			updateFn: func(_ string, _ model.AddTrustMarkType) (*model.TrustMarkType, error) {
				return nil, model.AlreadyExistsError("type already exists")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		body := `{"trust_mark_type": "duplicate-type"}`
		req := httptest.NewRequest("PUT", "/trust-marks/types/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, respBody := doRequest(t, app, req)
		assertErrorResponse(t, resp, respBody, http.StatusConflict, "invalid_request")
	})
}

func TestTrustMarkTypesHandlers_Delete(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			deleteFn: func(_ string) error {
				return nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1", http.NoBody)
		resp, bodyBytes := doRequest(t, app, req)

		requireStatus(t, resp, bodyBytes, http.StatusNoContent)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			deleteFn: func(_ string) error {
				return model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			deleteFn: func(_ string) error {
				return errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkIssuersHandlers_List(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			listIssuersFn: func(_ string) ([]model.TrustMarkIssuer, error) {
				return []model.TrustMarkIssuer{{Issuer: "iss1"}}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types/1/issuers", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "iss1") {
			t.Errorf("Expected response to contain 'iss1'")
		}
	})

	t.Run("TypeNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			listIssuersFn: func(_ string) ([]model.TrustMarkIssuer, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types/1/issuers", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			listIssuersFn: func(_ string) ([]model.TrustMarkIssuer, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types/1/issuers", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkIssuersHandlers_Set(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			setIssuersFn: func(_ string, _ []model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
				return []model.TrustMarkIssuer{{Issuer: "iss2"}}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/issuers", strings.NewReader(`[{"issuer": "iss2"}]`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "iss2") {
			t.Errorf("Expected response to contain 'iss2'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/issuers", strings.NewReader(`invalid`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("TypeNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			setIssuersFn: func(_ string, _ []model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/issuers", strings.NewReader(`[{"issuer": "iss2"}]`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			setIssuersFn: func(_ string, _ []model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/issuers", strings.NewReader(`[{"issuer": "iss2"}]`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkIssuersHandlers_Add(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			addIssuerFn: func(_ string, _ model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
				return []model.TrustMarkIssuer{{Issuer: "iss3"}}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("POST", "/trust-marks/types/1/issuers", strings.NewReader(`{"issuer": "iss3"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusCreated)
		if !strings.Contains(string(body), "iss3") {
			t.Errorf("Expected response to contain 'iss3'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("POST", "/trust-marks/types/1/issuers", strings.NewReader(`invalid`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("TypeNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			addIssuerFn: func(_ string, _ model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("POST", "/trust-marks/types/1/issuers", strings.NewReader(`{"issuer": "iss3"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			addIssuerFn: func(_ string, _ model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("POST", "/trust-marks/types/1/issuers", strings.NewReader(`{"issuer": "iss3"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkIssuersHandlers_Delete(t *testing.T) {
	t.Parallel()
	t.Run("SuccessNumericID", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			deleteIssuerByIDFn: func(_ string, _ uint) ([]model.TrustMarkIssuer, error) {
				return []model.TrustMarkIssuer{}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1/issuers/42", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)

		var issuers []model.TrustMarkIssuer
		if err := json.Unmarshal(body, &issuers); err != nil {
			t.Fatalf("Failed to unmarshal response: %v", err)
		}
		if len(issuers) != 0 {
			t.Errorf("Expected empty issuers list, got %d items", len(issuers))
		}
	})

	t.Run("SuccessStringIssuer", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			addIssuerFn: func(_ string, _ model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
				return []model.TrustMarkIssuer{{ID: 42, Issuer: "notanumber"}}, nil
			},
			listIssuersFn: func(_ string) ([]model.TrustMarkIssuer, error) {
				return []model.TrustMarkIssuer{{ID: 42, Issuer: "notanumber"}}, nil
			},
			deleteIssuerByIDFn: func(_ string, _ uint) ([]model.TrustMarkIssuer, error) {
				return []model.TrustMarkIssuer{}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1/issuers/notanumber", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)

		var issuers []model.TrustMarkIssuer
		if err := json.Unmarshal(body, &issuers); err != nil {
			t.Fatalf("Failed to unmarshal response: %v", err)
		}
		if len(issuers) != 0 {
			t.Errorf("Expected empty issuers list, got %d items", len(issuers))
		}
	})

	t.Run("IssuerNotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			deleteIssuerByIDFn: func(_ string, _ uint) ([]model.TrustMarkIssuer, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1/issuers/42", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("DeleteError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			deleteIssuerByIDFn: func(_ string, _ uint) ([]model.TrustMarkIssuer, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1/issuers/42", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})

	t.Run("ResolveIssuerIDToZero", func(t *testing.T) {
		t.Parallel()
		// When resolveIssuerID can't find the issuer string in the list after AddIssuer,
		// it returns (0, nil), which the delete handler maps to 404.
		mockStore := &mockTrustMarkTypesStore{
			addIssuerFn: func(_ string, _ model.AddTrustMarkIssuer) ([]model.TrustMarkIssuer, error) {
				// AddIssuer succeeds but the issuer won't appear in ListIssuers
				return []model.TrustMarkIssuer{}, nil
			},
			listIssuersFn: func(_ string) ([]model.TrustMarkIssuer, error) {
				// Return a list that doesn't contain the requested issuer string
				return []model.TrustMarkIssuer{{ID: 1, Issuer: "some-other-issuer"}}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		// Use a non-numeric issuer param to trigger the resolve-by-string path
		req := httptest.NewRequest("DELETE", "/trust-marks/types/1/issuers/nonexistent-issuer", http.NoBody)
		resp, body := doRequest(t, app, req)
		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})
}

func TestTrustMarkOwnerHandlers_Get(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			getOwnerFn: func(_ string) (*model.TrustMarkOwner, error) {
				return &model.TrustMarkOwner{EntityID: "owner1"}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types/1/owner", http.NoBody)
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "owner1") {
			t.Errorf("Expected response to contain 'owner1'")
		}
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			getOwnerFn: func(_ string) (*model.TrustMarkOwner, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types/1/owner", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			getOwnerFn: func(_ string) (*model.TrustMarkOwner, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("GET", "/trust-marks/types/1/owner", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkOwnerHandlers_Update(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			updateOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return &model.TrustMarkOwner{EntityID: "owner2"}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/owner", strings.NewReader(`{"entity_id": "owner2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), "owner2") {
			t.Errorf("Expected response to contain 'owner2'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/owner", strings.NewReader(`invalid`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("MissingFields", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/owner", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			updateOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/owner", strings.NewReader(`{"entity_id": "owner2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("AlreadyExists", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			updateOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.AlreadyExistsError("exists")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/owner", strings.NewReader(`{"entity_id": "owner2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusConflict, "invalid_request")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			updateOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("PUT", "/trust-marks/types/1/owner", strings.NewReader(`{"entity_id": "owner2"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkOwnerHandlers_Create(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			createOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return &model.TrustMarkOwner{EntityID: "owner3"}, nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("POST", "/trust-marks/types/1/owner", strings.NewReader(`{"entity_id": "owner3", "jwks": {"keys": [{"kty": "RSA", "n": "`+testRSAKeyN+`", "e": "AQAB", "kid": "owner-k"}]}}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		requireStatus(t, resp, body, http.StatusCreated)
		if !strings.Contains(string(body), "owner3") {
			t.Errorf("Expected response to contain 'owner3'")
		}
	})

	t.Run("InvalidBody", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("POST", "/trust-marks/types/1/owner", strings.NewReader(`invalid`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("MissingEntityID", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("POST", "/trust-marks/types/1/owner", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("MissingJWKS", func(t *testing.T) {
		t.Parallel()
		app := setupTrustMarkTypesApp(t, &mockTrustMarkTypesStore{})

		req := httptest.NewRequest("POST", "/trust-marks/types/1/owner", strings.NewReader(`{"entity_id": "owner3"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusBadRequest, "invalid_request")
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			createOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("POST", "/trust-marks/types/1/owner", strings.NewReader(`{"entity_id": "owner3", "jwks": {"keys": [{"kty": "RSA", "n": "`+testRSAKeyN+`", "e": "AQAB", "kid": "owner-k"}]}}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("AlreadyExists", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			createOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, model.AlreadyExistsError("exists")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("POST", "/trust-marks/types/1/owner", strings.NewReader(`{"entity_id": "owner3", "jwks": {"keys": [{"kty": "RSA", "n": "`+testRSAKeyN+`", "e": "AQAB", "kid": "owner-k"}]}}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusConflict, "invalid_request")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			createOwnerFn: func(_ string, _ model.AddTrustMarkOwner) (*model.TrustMarkOwner, error) {
				return nil, errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("POST", "/trust-marks/types/1/owner", strings.NewReader(`{"entity_id": "owner3", "jwks": {"keys": [{"kty": "RSA", "n": "`+testRSAKeyN+`", "e": "AQAB", "kid": "owner-k"}]}}`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

func TestTrustMarkOwnerHandlers_Delete(t *testing.T) {
	t.Parallel()
	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			deleteOwnerFn: func(_ string) error {
				return nil
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1/owner", http.NoBody)
		resp, bodyBytes := doRequest(t, app, req)

		requireStatus(t, resp, bodyBytes, http.StatusNoContent)
	})

	t.Run("NotFound", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			deleteOwnerFn: func(_ string) error {
				return model.NotFoundError("not found")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1/owner", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusNotFound, "not_found")
	})

	t.Run("StoreError", func(t *testing.T) {
		t.Parallel()
		mockStore := &mockTrustMarkTypesStore{
			deleteOwnerFn: func(_ string) error {
				return errors.New("db error")
			},
		}
		app := setupTrustMarkTypesApp(t, mockStore)

		req := httptest.NewRequest("DELETE", "/trust-marks/types/1/owner", http.NoBody)
		resp, body := doRequest(t, app, req)

		assertErrorResponse(t, resp, body, http.StatusInternalServerError, "server_error")
	})
}

// TestTrustMarkTypesHandlers_Patch verifies PATCH partially updates a trust
// mark type (merge-patch) against the real storage.
func TestTrustMarkTypesHandlers_Patch(t *testing.T) {
	t.Parallel()
	store := newTestStorage(t)
	typesStore := store.TrustMarkTypesStorage()
	if _, err := typesStore.Create(model.AddTrustMarkType{TrustMarkType: "patch-type", Description: "orig"}); err != nil {
		t.Fatalf("seed type: %v", err)
	}
	app := setupTrustMarkTypesApp(t, typesStore)

	req := httptest.NewRequest("PATCH", "/trust-marks/types/patch-type", strings.NewReader(`{"description":"updated"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	if !strings.Contains(string(respBody), `"description":"updated"`) {
		t.Errorf("response must carry the patched description, got %s", respBody)
	}
	if strings.Contains(string(respBody), `"trust_mark_type":"patch-type"`) == false {
		t.Errorf("identity must stay patch-type, got %s", respBody)
	}

	// null clears the description (merge-patch).
	req = httptest.NewRequest("PATCH", "/trust-marks/types/patch-type", strings.NewReader(`{"description":null}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	item, err := typesStore.Get("patch-type")
	if err != nil {
		t.Fatalf("get type: %v", err)
	}
	if item.Description != "" {
		t.Errorf("description must be cleared by null, got %q", item.Description)
	}

	// PATCH on missing type → 404.
	req = httptest.NewRequest("PATCH", "/trust-marks/types/nope", strings.NewReader(`{"description":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	assertStatus(t, resp, respBody, http.StatusNotFound)
}

// TestTrustMarkTypesHandlers_PatchRenameV2 verifies PATCH trust_mark_type
// renames the type on the v2 API, with a 409 on collision.
func TestTrustMarkTypesHandlers_PatchRenameV2(t *testing.T) {
	t.Parallel()
	store := newTestStorage(t)
	typesStore := store.TrustMarkTypesStorage()
	if _, err := typesStore.Create(model.AddTrustMarkType{TrustMarkType: "rename-type"}); err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if _, err := typesStore.Create(model.AddTrustMarkType{TrustMarkType: "taken-type"}); err != nil {
		t.Fatalf("seed taken type: %v", err)
	}
	app := setupTrustMarkTypesApp(t, typesStore)

	// Collision → 409.
	req := httptest.NewRequest("PATCH", "/trust-marks/types/rename-type", strings.NewReader(`{"trust_mark_type":"taken-type"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	assertStatus(t, resp, respBody, http.StatusConflict)

	// Rename to a free value → 200 and persisted.
	req = httptest.NewRequest("PATCH", "/trust-marks/types/rename-type", strings.NewReader(`{"trust_mark_type":"renamed-type"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody = doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
	if !strings.Contains(string(respBody), `"trust_mark_type":"renamed-type"`) {
		t.Errorf("response must carry the renamed identity, got %s", respBody)
	}
	if _, err := typesStore.Get("rename-type"); err == nil {
		t.Error("old identity must no longer resolve")
	}
	if got, err := typesStore.Get("renamed-type"); err != nil || got.TrustMarkType != "renamed-type" {
		t.Errorf("renamed type not persisted: got=%+v err=%v", got, err)
	}
}

// TestTrustMarkTypesHandlers_PatchOwnerClear verifies PATCH can link an owner
// and clear it with an explicit `trust_mark_owner: null` (previously absent
// was indistinguishable from null, so "none" could never be persisted).
func TestTrustMarkTypesHandlers_PatchOwnerClear(t *testing.T) {
	t.Parallel()
	store := newTestStorage(t)
	typesStore := store.TrustMarkTypesStorage()
	if _, err := typesStore.Create(model.AddTrustMarkType{TrustMarkType: "own-type"}); err != nil {
		t.Fatalf("seed type: %v", err)
	}
	app := setupTrustMarkTypesApp(t, typesStore)

	// Link an owner by relinking to a freshly created one.
	ownersStore := store.TrustMarkOwnersStorage()
	created, err := ownersStore.Create(model.AddTrustMarkOwner{EntityID: "https://own.example.org", JWKS: relationsTestJWKS(t)})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	body := fmt.Sprintf(`{"trust_mark_owner":{"owner_id":%d}}`, created.ID)
	req := httptest.NewRequest("PATCH", "/trust-marks/types/own-type", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, rb := doRequest(t, app, req)
	requireStatus(t, resp, rb, http.StatusOK)
	item, _ := typesStore.Get("own-type")
	if item.Owner == nil || item.Owner.EntityID != "https://own.example.org" {
		t.Fatalf("owner must be linked, got %+v", item.Owner)
	}

	// Explicit null clears it.
	req = httptest.NewRequest("PATCH", "/trust-marks/types/own-type", strings.NewReader(`{"trust_mark_owner":null}`))
	req.Header.Set("Content-Type", "application/json")
	resp, rb = doRequest(t, app, req)
	requireStatus(t, resp, rb, http.StatusOK)
	item, _ = typesStore.Get("own-type")
	if item.Owner != nil || item.OwnerID != nil {
		t.Fatalf("owner must be cleared on null, got owner=%+v ownerID=%v", item.Owner, item.OwnerID)
	}
}
