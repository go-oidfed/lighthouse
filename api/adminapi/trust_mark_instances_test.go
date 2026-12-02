package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// setupTrustMarkInstancesApp builds an app with the real issued-instance store
// and returns it plus the store for seeding.
func setupTrustMarkInstancesApp(t *testing.T) (*fiber.App, model.IssuedTrustMarkInstanceStore) {
	t.Helper()
	store := newSubordinateTestStorage(t)
	backs, err := store.Backends("")
	if err != nil {
		t.Fatalf("failed to create backends: %v", err)
	}
	app := fiber.New()
	registerTrustMarkInstances(app, backs.TrustMarkInstances)
	return app, backs.TrustMarkInstances
}

func seedInstance(
	t *testing.T, store model.IssuedTrustMarkInstanceStore,
	jti, trustMarkType, subject string, expiresAt int, revoked bool,
) {
	t.Helper()
	err := store.Create(&model.IssuedTrustMarkInstance{
		JTI:           jti,
		ExpiresAt:     expiresAt,
		Revoked:       revoked,
		TrustMarkType: trustMarkType,
		Subject:       subject,
	})
	if err != nil {
		t.Fatalf("seed instance %s: %v", jti, err)
	}
}

type instListResp struct {
	Instances []trustMarkInstanceResponse `json:"instances"`
	Total     int                         `json:"total"`
	Limit     int                         `json:"limit"`
	Offset    int                         `json:"offset"`
}

func getInstances(t *testing.T, app *fiber.App, path string) (int, instListResp, []byte) {
	t.Helper()
	resp, body := doRequest(t, app, httptest.NewRequest("GET", path, nil))
	var r instListResp
	if resp.StatusCode == http.StatusOK {
		var env struct {
			Instances  []trustMarkInstanceResponse `json:"instances"`
			Pagination struct {
				Total  int `json:"total"`
				Limit  int `json:"limit"`
				Offset int `json:"offset"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("parse instances response: %v (body %s)", err, body)
		}
		r.Instances = env.Instances
		r.Total = env.Pagination.Total
		r.Limit = env.Pagination.Limit
		r.Offset = env.Pagination.Offset
	}
	return resp.StatusCode, r, body
}

func TestTrustMarkInstancesListAndState(t *testing.T) {
	t.Parallel()
	app, store := setupTrustMarkInstancesApp(t)
	now := int(time.Now().Unix())
	seedInstance(t, store, "tm-active", "https://tm.example.org/op", "https://op.example.org", 0, false)
	seedInstance(t, store, "tm-expired", "https://tm.example.org/op", "https://op.example.org", now-10, false)
	seedInstance(t, store, "tm-revoked", "https://tm.example.org/op", "https://op.example.org", 0, true)
	seedInstance(t, store, "tm-other", "https://tm.example.org/rp", "https://rp.example.org", 0, false)

	status, r, _ := getInstances(t, app, "/trust-marks/instances")
	if status != http.StatusOK {
		t.Fatalf("list status = %d, want 200", status)
	}
	if r.Total != 4 {
		t.Errorf("total = %d, want 4", r.Total)
	}
	stateByJTI := map[string]string{}
	for _, i := range r.Instances {
		stateByJTI[i.JTI] = i.State
	}
	if stateByJTI["tm-active"] != "active" {
		t.Errorf("tm-active state = %q, want active", stateByJTI["tm-active"])
	}
	if stateByJTI["tm-expired"] != "expired" {
		t.Errorf("tm-expired state = %q, want expired", stateByJTI["tm-expired"])
	}
	if stateByJTI["tm-revoked"] != "revoked" {
		t.Errorf("tm-revoked state = %q, want revoked", stateByJTI["tm-revoked"])
	}
	if stateByJTI["tm-other"] != "active" {
		t.Errorf("tm-other state = %q, want active", stateByJTI["tm-other"])
	}
	// issued_at maps to created_at.
	for _, i := range r.Instances {
		if i.IssuedAt == 0 {
			t.Errorf("instance %s missing issued_at", i.JTI)
		}
	}
}

func TestTrustMarkInstancesFilters(t *testing.T) {
	t.Parallel()
	app, store := setupTrustMarkInstancesApp(t)
	now := int(time.Now().Unix())
	seedInstance(t, store, "a", "https://tm/op", "sub-a", 0, false)     // active
	seedInstance(t, store, "b", "https://tm/op", "sub-b", 0, false)     // active
	seedInstance(t, store, "c", "https://tm/op", "sub-a", now-1, false) // expired
	seedInstance(t, store, "d", "https://tm/rp", "sub-a", 0, false)     // active other type

	cases := []struct {
		query string
		jtis  []string
		total int
	}{
		{"?state=active", []string{"a", "b", "d"}, 3},
		{"?state=expired", []string{"c"}, 1},
		{"?state=revoked", nil, 0},
		{"?trust_mark_type=" + "https://tm/op", []string{"a", "b", "c"}, 3},
		{"?sub=sub-a", []string{"a", "c", "d"}, 3},
		{"?trust_mark_type=" + "https://tm/op" + "&state=active", []string{"a", "b"}, 2},
	}
	for _, tc := range cases {
		status, r, _ := getInstances(t, app, "/trust-marks/instances"+tc.query)
		if status != http.StatusOK {
			t.Errorf("%s status = %d, want 200", tc.query, status)
			continue
		}
		if r.Total != tc.total {
			t.Errorf("%s total = %d, want %d", tc.query, r.Total, tc.total)
		}
		got := map[string]bool{}
		for _, i := range r.Instances {
			got[i.JTI] = true
		}
		for _, jti := range tc.jtis {
			if !got[jti] {
				t.Errorf("%s missing jti %s, got %v", tc.query, jti, got)
			}
		}
		if len(r.Instances) != len(tc.jtis) {
			t.Errorf("%s instance count = %d, want %d (got %v)", tc.query, len(r.Instances), len(tc.jtis), got)
		}
	}
}

func TestTrustMarkInstancesPagination(t *testing.T) {
	t.Parallel()
	app, store := setupTrustMarkInstancesApp(t)
	for i := range 3 {
		seedInstance(t, store, "jti"+string(rune('a'+i)), "https://tm/op", "sub", 0, false)
	}
	_, r, _ := getInstances(t, app, "/trust-marks/instances?limit=2&offset=1")
	if r.Limit != 2 || r.Offset != 1 {
		t.Errorf("limit/offset echoed = %d/%d, want 2/1", r.Limit, r.Offset)
	}
	if r.Total != 3 {
		t.Errorf("total = %d, want 3", r.Total)
	}
	if len(r.Instances) != 2 {
		t.Errorf("page size = %d, want 2", len(r.Instances))
	}
}

func TestTrustMarkInstancesBadParams(t *testing.T) {
	t.Parallel()
	app, _ := setupTrustMarkInstancesApp(t)
	for _, query := range []string{"?state=bogus", "?limit=0", "?limit=abc", "?offset=-1", "?offset=abc"} {
		resp, body := doRequest(t, app, httptest.NewRequest("GET", "/trust-marks/instances"+query, nil))
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400 (body %s)", query, resp.StatusCode, body)
		}
	}
}

// TestTrustMarkInstancesV2Mount exercises the real v2 mount + feature flip via
// setupV1V2App (empty store → empty list with pagination envelope).
func TestTrustMarkInstancesV2Mount(t *testing.T) {
	t.Parallel()
	app := setupV1V2App(t)
	resp, body := doRequest(t, app, httptest.NewRequest("GET", "/api/admin/v2/trust-marks/instances", nil))
	requireStatus(t, resp, body, http.StatusOK)
	var env struct {
		Instances  []json.RawMessage `json:"instances"`
		Pagination struct {
			Total int `json:"total"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("parse v2 instances: %v (body %s)", err, body)
	}
	if env.Instances == nil || len(env.Instances) != 0 {
		t.Errorf("v2 instances = %v, want empty non-null array", env.Instances)
	}
}
