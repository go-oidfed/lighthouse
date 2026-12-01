package adminapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

func seedPatchSubordinate(t *testing.T, backends model.Backends, entityID string) string {
	t.Helper()
	if err := backends.Subordinates.Add(
		model.ExtendedSubordinateInfo{BasicSubordinateInfo: model.BasicSubordinateInfo{EntityID: entityID}},
	); err != nil {
		t.Fatalf("seed subordinate: %v", err)
	}
	saved, err := backends.Subordinates.Get(entityID)
	if err != nil {
		t.Fatalf("get subordinate: %v", err)
	}
	return fmt.Sprintf("%d", saved.ID)
}

func patchJSON(t *testing.T, app *fiber.App, url, body string) {
	t.Helper()
	req := httptest.NewRequest("PATCH", url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	requireStatus(t, resp, respBody, http.StatusOK)
}

// TestPatchSubordinateConstraints covers PATCH on the subordinate-specific
// constraints: set a constraint, null clears it, non-object patch is rejected.
func TestPatchSubordinateConstraints(t *testing.T) {
	t.Parallel()
	app, backends := setupSubordinateConstraintsApp(t)
	id := seedPatchSubordinate(t, backends, "https://patch-constraints.example.org")

	patchJSON(t, app, "/subordinates/"+id+"/constraints", `{"max_path_length":3}`)
	upd, _ := backends.Subordinates.Get("https://patch-constraints.example.org")
	if upd.Constraints == nil || upd.Constraints.MaxPathLength == nil || *upd.Constraints.MaxPathLength != 3 {
		t.Fatalf("max_path_length not set via PATCH: %+v", upd.Constraints)
	}

	patchJSON(t, app, "/subordinates/"+id+"/constraints", `{"max_path_length":null}`)
	upd, _ = backends.Subordinates.Get("https://patch-constraints.example.org")
	if upd.Constraints == nil || upd.Constraints.MaxPathLength != nil {
		t.Errorf("max_path_length must be cleared by null, got %+v", upd.Constraints.MaxPathLength)
	}

	req := httptest.NewRequest("PATCH", "/subordinates/"+id+"/constraints", strings.NewReader(`[1,2]`))
	req.Header.Set("Content-Type", "application/json")
	resp, respBody := doRequest(t, app, req)
	assertStatus(t, resp, respBody, http.StatusBadRequest)
}

// TestPatchGeneralConstraints covers PATCH on the general (KV-backed)
// constraints.
func TestPatchGeneralConstraints(t *testing.T) {
	t.Parallel()
	app, backends := setupGeneralConstraintsApp(t)

	patchJSON(t, app, "/subordinates/constraints", `{"max_path_length":5}`)
	var cs oidfed.ConstraintSpecification
	if _, err := backends.KV.GetAs(model.KeyValueScopeSubordinateStatement, model.KeyValueKeyConstraints, &cs); err != nil {
		t.Fatalf("read constraints: %v", err)
	}
	if cs.MaxPathLength == nil || *cs.MaxPathLength != 5 {
		t.Errorf("general max_path_length not set via PATCH: %+v", cs.MaxPathLength)
	}

	patchJSON(t, app, "/subordinates/constraints", `{"max_path_length":null}`)
	cs = oidfed.ConstraintSpecification{}
	if _, err := backends.KV.GetAs(model.KeyValueScopeSubordinateStatement, model.KeyValueKeyConstraints, &cs); err != nil {
		t.Fatalf("read constraints: %v", err)
	}
	if cs.MaxPathLength != nil {
		t.Errorf("general max_path_length must be cleared by null, got %+v", cs.MaxPathLength)
	}
}

// TestPatchSubordinateMetadataPolicies covers PATCH on the subordinate-specific
// metadata policies: a claim merge and a null entity type deleting its
// policies.
func TestPatchSubordinateMetadataPolicies(t *testing.T) {
	t.Parallel()
	app, backends := setupSubordinateMetadataPoliciesApp(t)
	id := seedPatchSubordinate(t, backends, "https://patch-policy.example.org")

	patchJSON(t, app, "/subordinates/"+id+"/metadata-policies", `{"openid_relying_party":{"contacts":{"add":["new-admin@example.org"]}}}`)
	upd, _ := backends.Subordinates.Get("https://patch-policy.example.org")
	if upd.MetadataPolicy == nil || upd.MetadataPolicy.RelyingParty == nil {
		t.Fatalf("metadata policy not set via PATCH: %+v", upd.MetadataPolicy)
	}
	contacts, ok := upd.MetadataPolicy.RelyingParty["contacts"]
	if !ok {
		t.Fatalf("expected contacts claim after PATCH")
	}
	if add, ok := contacts["add"]; ok && len(contacts["add"].([]any)) > 0 && add.([]any)[0] == "new-admin@example.org" {
		// ok
	} else {
		t.Errorf("expected add operator with new-admin@example.org, got %#v", contacts["add"])
	}

	patchJSON(t, app, "/subordinates/"+id+"/metadata-policies", `{"openid_relying_party":null}`)
	upd, _ = backends.Subordinates.Get("https://patch-policy.example.org")
	if upd.MetadataPolicy == nil || upd.MetadataPolicy.RelyingParty != nil {
		t.Errorf("entity type must be deleted by null, got %+v", upd.MetadataPolicy.RelyingParty)
	}
}

// TestPatchGeneralMetadataPolicies covers PATCH on the general (KV-backed)
// metadata policies.
func TestPatchGeneralMetadataPolicies(t *testing.T) {
	t.Parallel()
	app, backends := setupGeneralMetadataPoliciesApp(t)

	seed := &oidfed.MetadataPolicies{
		RelyingParty: oidfed.MetadataPolicy{
			"contacts": oidfed.MetadataPolicyEntry{"add": []any{"global-admin@example.org"}},
		},
	}
	if err := backends.KV.SetAny(model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, seed); err != nil {
		t.Fatalf("seed KV policy: %v", err)
	}

	patchJSON(t, app, "/subordinates/metadata-policies", `{"openid_relying_party":{"contacts":{"add":["new@example.org"]}}}`)
	var mp oidfed.MetadataPolicies
	if _, err := backends.KV.GetAs(model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &mp); err != nil {
		t.Fatalf("read policy: %v", err)
	}
	// claim merged (recursive), so both operators remain.
	if mp.RelyingParty == nil {
		t.Fatalf("relying_party policies missing after merge: %+v", mp.RelyingParty)
	}
	add, ok := mp.RelyingParty["contacts"]["add"].([]any)
	if !ok || len(add) == 0 || add[0] != "new@example.org" {
		t.Errorf("expected merged add operator, got %#v", mp.RelyingParty["contacts"]["add"])
	}

	patchJSON(t, app, "/subordinates/metadata-policies", `{"openid_relying_party":null}`)
	mp = oidfed.MetadataPolicies{}
	if _, err := backends.KV.GetAs(model.KeyValueScopeSubordinateStatement, model.KeyValueKeyMetadataPolicy, &mp); err != nil {
		t.Fatalf("read policy: %v", err)
	}
	if mp.RelyingParty != nil {
		t.Errorf("entity type must be deleted by null, got %+v", mp.RelyingParty)
	}
}

// TestPatchSubordinateMetadata covers PATCH on the subordinate-specific
// metadata: set an entity type, null removes it.
func TestPatchSubordinateMetadata(t *testing.T) {
	t.Parallel()
	app, backends := setupSubordinateMetadataApp(t)
	id := seedPatchSubordinate(t, backends, "https://patch-metadata.example.org")

	patchJSON(t, app, "/subordinates/"+id+"/metadata", `{"openid_relying_party":{"client_name":"My App"}}`)
	upd, _ := backends.Subordinates.Get("https://patch-metadata.example.org")
	if upd.Metadata == nil || upd.Metadata.RelyingParty == nil {
		t.Fatalf("metadata not set via PATCH: %+v", upd.Metadata)
	}

	patchJSON(t, app, "/subordinates/"+id+"/metadata", `{"openid_relying_party":null}`)
	upd, _ = backends.Subordinates.Get("https://patch-metadata.example.org")
	if upd.Metadata == nil || upd.Metadata.RelyingParty != nil {
		t.Errorf("entity type metadata must be deleted by null, got %+v", upd.Metadata.RelyingParty)
	}
}
