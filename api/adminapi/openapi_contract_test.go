package adminapi

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestOpenAPIUsesFullReplacementPUTSchema locks the PUT/PATCH contract:
//
//   - PUT request bodies reference dedicated full-replacement schemas (never
//     the shared create schemas) and require their identity field
//     (entity_id / type / issuer / trust_mark_type). Identity is never derived
//     from the path; sending the same identity keeps it, a new value renames
//     (409 on collision).
//   - Claim-row PUTs use UpdateAdditionalClaim, which requires the `claim`
//     identity field (rename supported, 409 on collision).
//   - authority-hints and subordinates expose PATCH partial-update operations
//     distinct from their full-replacement PUT.
func TestOpenAPIUsesFullReplacementPUTSchema(t *testing.T) {
	raw, err := assets.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi.yaml: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)

	// PUT route → required schema + identity field ("" = no identity in body).
	putIdentities := map[string]struct {
		schema   string
		identity string
	}{
		"/api/v1/admin/trust-anchors/{id}":                                                        {"UpdateTrustAnchor", "entity_id"},
		"/api/v1/admin/federation-endpoints/{type}":                                               {"UpdateFederationEndpoint", "type"},
		"/api/v1/admin/entity-configuration/authority-hints/{authorityHintID}":                    {"UpdateAuthorityHint", "entity_id"},
		"/api/v1/admin/trust-marks/types/{trustMarkTypeID}":                                       {"UpdateTrustMarkType", "trust_mark_type"},
		"/api/v1/admin/trust-marks/types/{trustMarkTypeID}/owner":                                 {"UpdateTrustMarkOwner", "entity_id"},
		"/api/v1/admin/trust-marks/owners/{ownerID}":                                              {"UpdateTrustMarkOwner", "entity_id"},
		"/api/v1/admin/trust-marks/issuers/{issuerID}":                                            {"UpdateTrustMarkIssuer", "issuer"},
		"/api/v1/admin/trust-marks/issuance-spec/{trustMarkSpecID}":                               {"UpdateTrustMarkSpec", "trust_mark_type"},
		"/api/v1/admin/trust-marks/issuance-spec/{trustMarkSpecID}/subjects/{trustMarkSubjectID}": {"UpdateTrustMarkSubject", "entity_id"},
		"/api/v1/admin/subordinates/{subordinateID}":                                              {"ReplaceSubordinate", ""},
	}

	for p, want := range putIdentities {
		got := requestSchema(pathOp(paths, p, "put"))
		if got != want.schema {
			t.Errorf("%s PUT requestBody = %q, want %s", p, got, want.schema)
			continue
		}
		if want.identity == "" {
			continue
		}
		scheme, _ := schemas[want.schema].(map[string]any)
		required, _ := scheme["required"].([]any)
		found := false
		for _, r := range required {
			if r == want.identity {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s PUT schema %s must require identity field %q", p, want.schema, want.identity)
		}
	}

	// Claim-row PUTs must use UpdateAdditionalClaim, whose `claim` identity
	// field is required (rename supported, 409 on collision).
	claimRowPuts := []string{
		"/api/v1/admin/entity-configuration/additional-claims/{additionalClaimsID}",
		"/api/v1/admin/subordinates/additional-claims/{additionalClaimsID}",
		"/api/v1/admin/subordinates/{subordinateID}/additional-claims/{additionalClaimsID}",
	}
	for _, p := range claimRowPuts {
		if got := requestSchema(pathOp(paths, p, "put")); got != "UpdateAdditionalClaim" {
			t.Errorf("%s PUT requestBody = %q, want UpdateAdditionalClaim", p, got)
		}
	}
	addClaim, _ := schemas["UpdateAdditionalClaim"].(map[string]any)
	required, _ := addClaim["required"].([]any)
	claimRequired := false
	for _, r := range required {
		if r == "claim" {
			claimRequired = true
			break
		}
	}
	if !claimRequired {
		t.Error("UpdateAdditionalClaim must require the claim identity field")
	}

	// authority-hints: PUT = full replacement, PATCH = partial (no identity).
	const ahPath = "/api/v1/admin/entity-configuration/authority-hints/{authorityHintID}"
	if got := requestSchema(pathOp(paths, ahPath, "put")); got != "UpdateAuthorityHint" {
		t.Errorf("authority hints PUT requestBody = %q, want UpdateAuthorityHint", got)
	}
	if got := requestSchema(pathOp(paths, ahPath, "patch")); got != "PatchAuthorityHint" {
		t.Errorf("authority hints PATCH requestBody = %q, want PatchAuthorityHint", got)
	}

	// subordinates: PUT = full replacement, PATCH = partial.
	const subPath = "/api/v1/admin/subordinates/{subordinateID}"
	if got := requestSchema(pathOp(paths, subPath, "patch")); got != "UpdateSubordinate" {
		t.Errorf("subordinates PATCH requestBody = %q, want UpdateSubordinate", got)
	}
}

// TestOpenAPIV2RenamedPaths locks the embedded v2 spec (openapi-v2.yaml):
// the paths renamed by the v1→v2 migration resolve, their PUT request bodies
// follow the full-replacement contract (identity in body where the spec has
// it), and the document advertises apiVersionV2.
func TestOpenAPIV2RenamedPaths(t *testing.T) {
	raw, err := assets.ReadFile("openapi-v2.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi-v2.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi-v2.yaml: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)

	// Renamed paths must resolve in the v2 spec.
	renamedPaths := []string{
		"/api/admin/v2/authorities/{authorityHintID}",
		"/api/admin/v2/keys/{kid}",
		"/api/admin/v2/entity-configuration/config/trust-marks/{trustMarkID}",
		"/api/admin/v2/subordinates/metadata-policy/{entityType}",
		"/api/admin/v2/subordinates/{subordinateID}/metadata-policy/{entityType}",
	}
	for _, p := range renamedPaths {
		if _, ok := paths[p]; !ok {
			t.Errorf("v2 spec missing path %s", p)
		}
	}

	// PUT route → required schema + identity field ("" = no identity in body).
	putIdentities := map[string]struct {
		schema   string
		identity string
	}{
		"/api/admin/v2/authorities/{authorityHintID}": {"UpdateAuthorityHint", "entity_id"},
		// keys/{kid} PUT only sets the key expiry; inline schema, no identity.
		"/api/admin/v2/keys/{kid}": {"", ""},
		"/api/admin/v2/entity-configuration/config/trust-marks/{trustMarkID}": {"AddTrustMark", ""},
		"/api/admin/v2/subordinates/metadata-policy/{entityType}":             {"EntityTypedMetadataPolicy", ""},
		"/api/admin/v2/subordinates/{subordinateID}/metadata-policy/{entityType}": {
			"EntityTypedMetadataPolicy",
			"",
		},
	}
	for p, want := range putIdentities {
		got := requestSchema(pathOp(paths, p, "put"))
		if got != want.schema {
			t.Errorf("%s PUT requestBody = %q, want %s", p, got, want.schema)
			continue
		}
		if want.identity == "" {
			continue
		}
		scheme, _ := schemas[want.schema].(map[string]any)
		required, _ := scheme["required"].([]any)
		found := false
		for _, r := range required {
			if r == want.identity {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s PUT schema %s must require identity field %q", p, want.schema, want.identity)
		}
	}

	// The v2 document must advertise the apiVersionV2 constant.
	info, _ := doc["info"].(map[string]any)
	if got, _ := info["version"].(string); got != apiVersionV2 {
		t.Errorf("openapi-v2.yaml info.version = %q, want %q", got, apiVersionV2)
	}

	// The info contract: features is a map of Feature → FeatureState.
	stateSchema, _ := schemas["FeatureState"].(map[string]any)
	stateEnum, _ := stateSchema["enum"].([]any)
	for _, want := range []any{"supported", "disabled", "unsupported"} {
		if !slices.Contains(stateEnum, want) {
			t.Errorf("FeatureState enum must contain %q, got %v", want, stateEnum)
		}
	}
	infoSchema, _ := schemas["Info"].(map[string]any)
	infoProps, _ := infoSchema["properties"].(map[string]any)
	featuresSchema, _ := infoProps["features"].(map[string]any)
	if got := featuresSchema["type"]; got != "object" {
		t.Errorf("Info.features type = %v, want object", got)
	}
	additional, _ := featuresSchema["additionalProperties"].(map[string]any)
	ref, _ := additional["$ref"].(string)
	if !strings.HasSuffix(ref, "FeatureState") {
		t.Errorf("Info.features additionalProperties $ref = %q, want FeatureState", ref)
	}

	// Status CAS contract: SubordinateStatusChange requires status and carries
	// expected_status; the subordinate status PUT body uses it.
	statusChange, _ := schemas["SubordinateStatusChange"].(map[string]any)
	if required, _ := statusChange["required"].([]any); !slices.Contains(required, "status") {
		t.Errorf("SubordinateStatusChange must require status")
	}
	if props, _ := statusChange["properties"].(map[string]any); props["expected_status"] == nil {
		t.Error("SubordinateStatusChange must have expected_status")
	}
	if got := requestSchema(pathOp(paths, "/api/admin/v2/subordinates/{subordinateID}/status", "put")); got != "SubordinateStatusChange" {
		t.Errorf("/subordinates/{id}/status PUT requestBody = %q, want SubordinateStatusChange", got)
	}

	// Subject writes support expected_status (compare-and-swap).
	updateSubject, _ := schemas["UpdateTrustMarkSubject"].(map[string]any)
	if props, _ := updateSubject["properties"].(map[string]any); props["expected_status"] == nil {
		t.Error("UpdateTrustMarkSubject must have expected_status")
	}
	patchSubject, _ := schemas["PatchTrustMarkSubject"].(map[string]any)
	if props, _ := patchSubject["properties"].(map[string]any); props["expected_status"] == nil {
		t.Error("PatchTrustMarkSubject must have expected_status")
	}
	if got := requestSchema(
		pathOp(paths, "/api/admin/v2/trust-marks/issuance-spec/{trustMarkSpecID}/subjects/{trustMarkSubjectID}", "patch"),
	); got != "PatchTrustMarkSubject" {
		t.Errorf("subject PATCH requestBody = %q, want PatchTrustMarkSubject", got)
	}

	// 2b merge-patch routes: each must declare its Patch* request schema and
	// the schemas must resolve.
	patchBodies := map[string]string{
		"/api/admin/v2/trust-anchors/{id}":                           "PatchTrustAnchor",
		"/api/admin/v2/trust-marks/types/{trustMarkTypeID}":          "PatchTrustMarkType",
		"/api/admin/v2/trust-marks/owners/{ownerID}":                 "PatchTrustMarkOwner",
		"/api/admin/v2/trust-marks/issuers/{issuerID}":               "PatchTrustMarkIssuer",
		"/api/admin/v2/federation-endpoints/{type}":                  "PatchFederationEndpoint",
		"/api/admin/v2/subordinates/constraints":                     "PatchConstraints",
		"/api/admin/v2/subordinates/{subordinateID}/constraints":     "PatchConstraints",
		"/api/admin/v2/subordinates/metadata-policy":                 "PatchMetadataPolicy",
		"/api/admin/v2/subordinates/{subordinateID}/metadata-policy": "PatchMetadataPolicy",
		"/api/admin/v2/subordinates/{subordinateID}/metadata":        "Metadata",
	}
	for p, want := range patchBodies {
		if got := requestSchema(pathOp(paths, p, "patch")); got != want {
			t.Errorf("%s PATCH requestBody = %q, want %s", p, got, want)
		}
		if _, ok := schemas[want]; !ok {
			t.Errorf("v2 spec missing schema %s", want)
		}
	}

	// Relation response bodies: owner and issuer must carry trust_mark_types,
	// and a trust mark type must carry trust_mark_issuers + trust_mark_owner.
	for name, wantProps := range map[string][]string{
		"TrustMarkOwner":  {"trust_mark_types"},
		"TrustMarkIssuer": {"trust_mark_types"},
		"TrustMarkType":   {"trust_mark_issuers", "trust_mark_owner"},
	} {
		s, _ := schemas[name].(map[string]any)
		props, _ := s["properties"].(map[string]any)
		for _, wantProp := range wantProps {
			if props[wantProp] == nil {
				t.Errorf("%s response schema missing property %s", name, wantProp)
			}
		}
	}

	// Iteration 5: the v2 audit log GET operation and its schemas resolve, and
	// the audit log entry exposes the audit fields.
	const auditPath = "/api/admin/v2/auditlog"
	auditOp := pathOp(paths, auditPath, "get")
	if auditOp == nil {
		t.Fatalf("v2 spec missing GET %s", auditPath)
	}
	if got, _ := auditOp["operationId"].(string); got != "getAuditLog" {
		t.Errorf("GET %s operationId = %q, want getAuditLog", auditPath, got)
	}
	for name, wantProps := range map[string][]string{
		"AuditLog":      {"events", "pagination"},
		"AuditLogEntry": {"id", "timestamp", "type", "resource_type", "resource_id", "entity_id", "auth_method", "outcome", "actor", "message", "http_method", "http_path", "data_before", "data_after"},
	} {
		s, _ := schemas[name].(map[string]any)
		if s == nil {
			t.Errorf("v2 spec missing schema %s", name)
			continue
		}
		props, _ := s["properties"].(map[string]any)
		for _, prop := range wantProps {
			if props[prop] == nil {
				t.Errorf("AuditLog schema %s missing property %s", name, prop)
			}
		}
	}

	// The auditlog query contract: repeatable type (array + explode), an
	// entity_id filter, and the 10,000 limit cap.
	params, _ := auditOp["parameters"].([]any)
	paramByName := make(map[string]map[string]any, len(params))
	for _, raw := range params {
		p, _ := raw.(map[string]any)
		if name, _ := p["name"].(string); name != "" {
			paramByName[name] = p
		}
	}
	if p := paramByName["type"]; p == nil {
		t.Error("GET /auditlog missing type query parameter")
	} else {
		schema, _ := p["schema"].(map[string]any)
		if got, _ := schema["type"].(string); got != "array" {
			t.Errorf("auditlog type query schema type = %q, want array", got)
		}
		if explode, _ := p["explode"].(bool); !explode {
			t.Errorf("auditlog type query explode = %v, want true", p["explode"])
		}
	}
	if p := paramByName["entity_id"]; p == nil {
		t.Error("GET /auditlog missing entity_id query parameter")
	}
	if p := paramByName["limit"]; p == nil {
		t.Error("GET /auditlog missing limit query parameter")
	} else {
		schema, _ := p["schema"].(map[string]any)
		if got, ok := schema["maximum"].(int); !ok || got != 10000 {
			t.Errorf("auditlog limit schema maximum = %v, want 10000", schema["maximum"])
		}
	}
}

// pathOp returns the operation map for path+method, or nil.
func pathOp(paths map[string]any, path, method string) map[string]any {
	p, _ := paths[path].(map[string]any)
	op, _ := p[method].(map[string]any)
	return op
}

// requestSchema returns the first $ref schema name in the operation's
// requestBody, or "" when absent.
func requestSchema(op map[string]any) string {
	if op == nil {
		return ""
	}
	rb, _ := op["requestBody"].(map[string]any)
	content, _ := rb["content"].(map[string]any)
	for _, v := range content {
		media, _ := v.(map[string]any)
		s, _ := media["schema"].(map[string]any)
		ref, _ := s["$ref"].(string)
		if ref != "" {
			return ref[strings.LastIndex(ref, "/")+1:]
		}
	}
	return ""
}

// TestOpenAPIV1KeepsLegacyHistory verifies the v1 spec retains the legacy
// subordinate history endpoint + schemas (v1 keeps its old behavior) and does
// NOT advertise the v2 audit log.
func TestOpenAPIV1KeepsLegacyHistory(t *testing.T) {
	raw, err := assets.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi.yaml: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)

	// The subordinate history endpoint and its schemas are retained.
	if _, ok := paths["/api/v1/admin/subordinates/{subordinateID}/history"]; !ok {
		t.Error("v1 spec must keep the subordinate history endpoint")
	}
	op := pathOp(paths, "/api/v1/admin/subordinates/{subordinateID}/history", "get")
	if op == nil {
		t.Fatal("v1 spec missing GET /api/v1/admin/subordinates/{subordinateID}/history")
	}
	for _, name := range []string{"SubordinateEvent", "SubordinateHistory"} {
		if _, ok := schemas[name]; !ok {
			t.Errorf("v1 spec must retain schema %s", name)
		}
	}

	// The audit log is v2-only; v1 must not advertise it.
	if _, ok := paths["/api/v1/admin/auditlog"]; ok {
		t.Error("v1 spec must not advertise GET /auditlog (v2-only)")
	}
	if _, ok := schemas["AuditLog"]; ok {
		t.Error("v1 spec must not advertise AuditLog")
	}
}

// TestOpenAPIV2EntityConfigurationConfig locks the v2 entity-configuration
// aggregate contract: /entity-configuration/config exposes GET/PUT/PATCH/DELETE
// with PUT→EntityConfigurationConfig (full replacement) and
// PATCH→PatchEntityConfigurationConfig (partial), and both schemas define the
// aggregate fields (lifetime, additional_claims, crit, metadata, trust_marks).
func TestOpenAPIV2EntityConfigurationConfig(t *testing.T) {
	raw, err := assets.ReadFile("openapi-v2.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi-v2.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi-v2.yaml: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)

	const cfgPath = "/api/admin/v2/entity-configuration/config"
	for _, m := range []string{"get", "put", "patch", "delete"} {
		if op := pathOp(paths, cfgPath, m); op == nil {
			t.Errorf("v2 spec must define %s %s", m, cfgPath)
		}
	}
	if got := requestSchema(pathOp(paths, cfgPath, "put")); got != "EntityConfigurationConfig" {
		t.Errorf("%s PUT requestBody = %q, want EntityConfigurationConfig", cfgPath, got)
	}
	if got := requestSchema(pathOp(paths, cfgPath, "patch")); got != "PatchEntityConfigurationConfig" {
		t.Errorf("%s PATCH requestBody = %q, want PatchEntityConfigurationConfig", cfgPath, got)
	}

	for _, name := range []string{"EntityConfigurationConfig", "PatchEntityConfigurationConfig"} {
		scheme, ok := schemas[name].(map[string]any)
		if !ok {
			t.Errorf("v2 spec must define schema %s", name)
			continue
		}
		props, _ := scheme["properties"].(map[string]any)
		for _, field := range []string{"lifetime", "additional_claims", "crit", "metadata", "trust_marks"} {
			if _, ok := props[field]; !ok {
				t.Errorf("schema %s must define property %s", name, field)
			}
		}
	}
}

// TestOpenAPIV2SubordinateConfig locks the v2 subordinates/config aggregate
// contract: GET/PUT/PATCH/DELETE on /api/admin/v2/subordinates/config with
// PUT→SubordinateConfig (full replacement) and PATCH→PatchSubordinateConfig
// (partial), and both schemas define the aggregate fields.
func TestOpenAPIV2SubordinateConfig(t *testing.T) {
	raw, err := assets.ReadFile("openapi-v2.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi-v2.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi-v2.yaml: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)

	const cfgPath = "/api/admin/v2/subordinates/config"
	for _, m := range []string{"get", "put", "patch", "delete"} {
		if op := pathOp(paths, cfgPath, m); op == nil {
			t.Errorf("v2 spec must define %s %s", m, cfgPath)
		}
	}
	if got := requestSchema(pathOp(paths, cfgPath, "put")); got != "SubordinateConfig" {
		t.Errorf("%s PUT requestBody = %q, want SubordinateConfig", cfgPath, got)
	}
	if got := requestSchema(pathOp(paths, cfgPath, "patch")); got != "PatchSubordinateConfig" {
		t.Errorf("%s PATCH requestBody = %q, want PatchSubordinateConfig", cfgPath, got)
	}
	for _, name := range []string{"SubordinateConfig", "PatchSubordinateConfig"} {
		scheme, ok := schemas[name].(map[string]any)
		if !ok {
			t.Errorf("v2 spec must define schema %s", name)
			continue
		}
		props, _ := scheme["properties"].(map[string]any)
		for _, field := range []string{"lifetime", "additional_claims", "crit", "constraints", "metadata_policy"} {
			if _, ok := props[field]; !ok {
				t.Errorf("schema %s must define property %s", name, field)
			}
		}
	}
}

// TestOpenAPIV2ExtendedSubordinateWriteModel locks iteration-4c: the v2
// ReplaceSubordinate (PUT) and UpdateSubordinate (PATCH) schemas define the
// extended write fields (additional_claims, crit, jwks, metadata,
// metadata_policy, constraints) beyond the legacy flat fields.
func TestOpenAPIV2ExtendedSubordinateWriteModel(t *testing.T) {
	raw, err := assets.ReadFile("openapi-v2.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi-v2.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi-v2.yaml: %v", err)
	}
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)

	ext := []string{"additional_claims", "crit", "jwks", "metadata", "metadata_policy", "constraints"}
	for _, name := range []string{"ReplaceSubordinate", "UpdateSubordinate"} {
		scheme, ok := schemas[name].(map[string]any)
		if !ok {
			t.Errorf("v2 spec must define schema %s", name)
			continue
		}
		props, _ := scheme["properties"].(map[string]any)
		for _, f := range ext {
			if _, ok := props[f]; !ok {
				t.Errorf("schema %s must define property %s", name, f)
			}
		}
	}
}

// TestOpenAPIV2EnrollCheck locks the v2 enroll-check contract: POST
// /subordinates/{subordinateID}/enroll-check (no request body) resolves and
// the EnrollCheckResult schema requires configured/ok/entity_types.
func TestOpenAPIV2EnrollCheck(t *testing.T) {
	raw, err := assets.ReadFile("openapi-v2.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi-v2.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi-v2.yaml: %v", err)
	}
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)

	const p = "/api/admin/v2/subordinates/{subordinateID}/enroll-check"
	op := pathOp(docPathMap(doc), p, "post")
	if op == nil {
		t.Fatalf("v2 spec must define POST %s", p)
	}
	if rb, _ := op["requestBody"].(map[string]any); rb != nil {
		t.Errorf("POST %s must have no request body", p)
	}
	for _, want := range []string{"configured", "ok", "entity_types"} {
		scheme, _ := schemas["EnrollCheckResult"].(map[string]any)
		required, _ := scheme["required"].([]any)
		found := false
		for _, r := range required {
			if r == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("EnrollCheckResult must require %q", want)
		}
	}
	// The response must reference EnrollCheckResult.
	content, _ := op["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	s, _ := media["schema"].(map[string]any)
	if got := s["$ref"].(string); !strings.Contains(got, "EnrollCheckResult") {
		t.Errorf("POST %s 200 schema = %q, want EnrollCheckResult", p, got)
	}
}

// docPathMap returns doc["paths"] as a map[string]any (helper for the v2 spec).
func docPathMap(doc map[string]any) map[string]any {
	p, _ := doc["paths"].(map[string]any)
	return p
}

// TestOpenAPIV2TrustMarkInstances locks the v2 issued-instances contract:
// GET /trust-marks/instances resolves with the state/limit/offset filters,
// and TrustMarkInstance requires jti/trust_mark_type/subject/issued_at/
// expires_at/state.
func TestOpenAPIV2TrustMarkInstances(t *testing.T) {
	raw, err := assets.ReadFile("openapi-v2.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi-v2.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi-v2.yaml: %v", err)
	}
	paths := docPathMap(doc)
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)

	const p = "/api/admin/v2/trust-marks/instances"
	op := pathOp(paths, p, "get")
	if op == nil {
		t.Fatalf("v2 spec must define GET %s", p)
	}
	for _, param := range []string{"trust_mark_type", "sub", "state", "limit", "offset"} {
		params, _ := op["parameters"].([]any)
		found := false
		for _, pp := range params {
			m, _ := pp.(map[string]any)
			if n, _ := m["name"].(string); n == param {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("GET %s must define query param %q", p, param)
		}
	}
	scheme, _ := schemas["TrustMarkInstance"].(map[string]any)
	required, _ := scheme["required"].([]any)
	for _, want := range []string{"jti", "trust_mark_type", "subject", "issued_at", "expires_at", "state"} {
		found := false
		for _, r := range required {
			if r == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("TrustMarkInstance must require %q", want)
		}
	}
}

// TestOpenAPIV2UsersAndSecuritySchemes locks that the user-management routes
// are merged into the v2 spec and that every security scheme referenced in a
// path operation is actually declared (the v2 auth schemes are basicAuth,
// sessionToken and serviceToken; leaving them undeclared is a dangling-ref
// bug).
func TestOpenAPIV2UsersAndSecuritySchemes(t *testing.T) {
	raw, err := assets.ReadFile("openapi-v2.yaml")
	if err != nil {
		t.Fatalf("failed to read openapi-v2.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("failed to parse openapi-v2.yaml: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	components, _ := doc["components"].(map[string]any)
	schemes, _ := components["securitySchemes"].(map[string]any)

	// The user routes must be in the v2 spec (not a separate document).
	for _, p := range []string{
		"/api/admin/v2/users/",
		"/api/admin/v2/users/{username}",
	} {
		if _, ok := paths[p]; !ok {
			t.Errorf("v2 spec missing user path %s (users must be merged into the v2 spec)", p)
		}
	}
	// User mgmt must be optional: the users feature plus the classic auth.
	for _, p := range []string{"/api/admin/v2/users/", "/api/admin/v2/users/{username}"} {
		for _, method := range []string{"get", "post", "put", "delete"} {
			op := pathOp(paths, p, method)
			if op == nil {
				continue // not every method on every path; only check declared ones
			}
			sec, _ := op["security"].([]any)
			if len(sec) == 0 {
				t.Errorf("%s %s must declare security", p, method)
			}
		}
	}

	// Every security scheme name referenced by any operation must resolve.
	docSchemes := map[string]bool{}
	for name := range schemes {
		docSchemes[name] = true
	}
	referenced := map[string]bool{}
	for _, path := range paths {
		pmap, _ := path.(map[string]any)
		for _, method := range pmap {
			op, _ := method.(map[string]any)
			secs, _ := op["security"].([]any)
			for _, sec := range secs {
				secMap, _ := sec.(map[string]any)
				for name := range secMap {
					referenced[name] = true
				}
			}
		}
	}
	if len(referenced) == 0 {
		t.Fatal("expected at least one security scheme reference in the v2 spec")
	}
	// The required auth schemes must be declared and referenced.
	for _, want := range []string{"basicAuth", "sessionToken", "serviceToken"} {
		if _, ok := docSchemes[want]; !ok {
			t.Errorf("v2 spec must declare security scheme %q", want)
		}
	}
	for name := range referenced {
		if !docSchemes[name] {
			t.Errorf("v2 spec references security scheme %q that is not declared", name)
		}
	}
}
