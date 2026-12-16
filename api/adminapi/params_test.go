package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// Trust mark specs are named by their trust mark type and subjects by their
// entity ID, both usually URLs, which a client percent-encodes to fit them
// into one path segment.
func TestTrustMarkIssuance_PercentEncodedIdentifiers(t *testing.T) {
	t.Parallel()
	const tmType = "https://ta.example.org/trust-marks/member"
	const entity = "https://member.example.org"
	app, _ := setupRealTrustMarkIssuanceApp(t)

	spec := "/trust-marks/issuance-spec/" + url.PathEscape(tmType)
	subject := spec + "/subjects/" + url.PathEscape(entity)

	do := func(method, target, body string, want int) {
		t.Helper()
		var req *http.Request
		if body == "" {
			req = httptest.NewRequest(method, target, http.NoBody)
		} else {
			req = httptest.NewRequest(method, target, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		}
		resp, respBody := doRequest(t, app, req)
		requireStatusMsg(t, resp, respBody, want, method+" "+target)
	}

	do(http.MethodPost, "/trust-marks/issuance-spec", `{"trust_mark_type":"`+tmType+`"}`, http.StatusCreated)
	do(http.MethodGet, spec, "", http.StatusOK)
	do(http.MethodPost, spec+"/subjects", `{"entity_id":"`+entity+`"}`, http.StatusCreated)
	do(http.MethodGet, subject, "", http.StatusOK)
	do(http.MethodPut, subject, `{"entity_id":"`+entity+`","description":"updated"}`, http.StatusOK)
	do(http.MethodDelete, subject, "", http.StatusNoContent)
	do(http.MethodGet, subject, "", http.StatusNotFound)
	do(http.MethodDelete, spec, "", http.StatusNoContent)
}

// Other resources that can be addressed by an entity ID or trust mark type.
func TestPercentEncodedIdentifiers(t *testing.T) {
	t.Parallel()
	const id = "https://example.org/a"
	st := newTestStorage(t)
	types := st.TrustMarkTypesStorage()
	issuers := st.TrustMarkIssuersStorage()
	hints := st.AuthorityHintsStorage()
	anchors := storage.NewTrustAnchorStorage(st.DB())

	app := fiber.New()
	registerTrustMarkTypes(app, model.Backends{TrustMarkTypes: types}, false)
	registerTrustMarkIssuers(app, issuers, types, false)
	registerAuthorityHints(app, "/entity-configuration/authority-hints", hints, nil, false)
	registerTrustAnchors(app, anchors, mockLighthouseController{}, false)

	if _, err := types.Create(model.AddTrustMarkType{TrustMarkType: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := issuers.Create(model.AddTrustMarkIssuer{Issuer: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := hints.Create(model.AddAuthorityHint{EntityID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := anchors.Create(model.AddTrustAnchor{EntityID: id}); err != nil {
		t.Fatal(err)
	}

	for _, base := range []string{
		"/trust-marks/types/",
		"/trust-marks/issuers/",
		"/entity-configuration/authority-hints/",
		"/trust-anchors/",
	} {
		target := base + url.PathEscape(id)
		resp, body := doRequest(t, app, httptest.NewRequest(http.MethodGet, target, http.NoBody))
		assertStatus(t, resp, body, http.StatusOK)
		if !strings.Contains(string(body), `"`+id+`"`) {
			t.Errorf("GET %s: body does not name %s: %s", target, id, body)
		}
	}
}

// Metadata claim names are free-form strings; a URI or a name with a space
// must be percent-encoded in the path and is stored under its decoded name.
func TestEntityConfigurationMetadata_PercentEncodedClaimName(t *testing.T) {
	t.Parallel()
	st := newTestStorage(t)
	app := setupEntityConfigTestApp(newStubFedEntity(), st.AdditionalClaimsStorage(), st.KeyValue())

	for _, claim := range []string{"https://example.org/claims/level", "display name"} {
		target := "/entity-configuration/metadata/federation_entity/" + url.PathEscape(claim)
		req := httptest.NewRequest(http.MethodPut, target, strings.NewReader(`"high"`))
		req.Header.Set("Content-Type", "application/json")
		resp, body := doRequest(t, app, req)
		requireStatusMsg(t, resp, body, http.StatusOK, "PUT "+target)

		resp, body = doRequest(t, app, httptest.NewRequest(http.MethodGet, "/entity-configuration/metadata", http.NoBody))
		requireStatus(t, resp, body, http.StatusOK)
		var meta map[string]map[string]any
		if err := json.Unmarshal(body, &meta); err != nil {
			t.Fatal(err)
		}
		if _, ok := meta["federation_entity"][claim]; !ok {
			t.Errorf("claim %q not stored under its name: %s", claim, body)
		}
	}
}
