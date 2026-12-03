package adminapi

import (
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/internal/version"
)

// apiVersionV2 is the admin API contract version served by the v2 mount. It
// must equal info.version of the embedded openapi-v2.yaml.
const apiVersionV2 = "0.2.0"

// FeatureState is the state of an API feature reported by GET /info,
// matching FeatureState in the v2 spec: supported = routes implemented and
// functional, disabled = implemented by this software version but not
// enabled for this instance, unsupported = not implemented by this software
// version.
type FeatureState string

const (
	FeatureStateSupported   FeatureState = "supported"
	FeatureStateDisabled    FeatureState = "disabled"
	FeatureStateUnsupported FeatureState = "unsupported"
)

// infoResponse is the body of GET /info.
type infoResponse struct {
	SoftwareVersion string            `json:"software_version"`
	APIVersion      string            `json:"api_version"`
	Features        map[string]string `json:"features"`
	// Privileges is the caller's effective per-group access (absent for
	// anonymous requests). Reports the highest mode (ro|rw) each gated group
	// grants, including implication-derived grants.
	Privileges map[string]string `json:"privileges,omitempty"`
}

// infoFeatureDeps carries the runtime pieces the feature state functions read.
type infoFeatureDeps struct {
	keyManagement KeyManagement
	// trustMarkEndpointEnabled reports whether the instance's trust mark
	// endpoint is enabled (whether the instance itself can issue trust
	// marks), evaluated per request.
	trustMarkEndpointEnabled func() bool
	// statsEnabled reports whether the instance has a statistics storage
	// backend (whether the /stats routes are mounted).
	statsEnabled func() bool
}

// infoFeaturesFixedOrder lists every Feature value in the enum order of the
// v2 spec.
var infoFeaturesFixedOrder = []string{
	"conditional_status",
	"audit_log",
	"authority_hints",
	"entity_configuration",
	"published_trust_marks",
	"keys",
	"kms",
	"kms_rotation",
	"federation_endpoints",
	"subordinates",
	"subordinate_config",
	"subordinate_status",
	"subordinate_jwks",
	"subordinate_metadata",
	"subordinate_metadata_entity_type",
	"subordinate_metadata_policy",
	"subordinate_metadata_policy_entity_type",
	"subordinate_constraints",
	"subordinate_statement",
	"general_metadata_policy",
	"general_metadata_policy_entity_type",
	"general_constraints",
	"metadata_policy_crit",
	"enroll_check",
	"trust_anchors",
	"trust_mark_types",
	"trust_mark_issuers",
	"trust_mark_owners",
	"trust_mark_issuance",
	"trust_mark_subjects",
	"trust_mark_instances",
	"eligibility_check",
	"stats",
	"users",
	"auth:basic",
	"auth:session_tokens",
	"auth:service_tokens",
	"auth:actor_overwrite",
	"auth:privileges",
}

// supportedState reports a feature as supported regardless of configuration.
func supportedState(infoFeatureDeps) FeatureState { return FeatureStateSupported }

// infoFeatureStates maps each feature this software version implements for
// the v2 API to its per-request state. Features absent from this map (and so
// from the response) are unsupported: per the v2 spec, a client MUST treat a
// feature absent from the features map as unsupported. Each later iteration
// turns a feature on by adding its state function here — the single point of
// truth for feature availability.
var infoFeatureStates = map[string]func(infoFeatureDeps) FeatureState{
	// Iteration-1 route groups: mounted and functional regardless of
	// configuration.
	"authority_hints":                  supportedState,
	"published_trust_marks":            supportedState,
	"keys":                             supportedState,
	"kms":                              supportedState,
	"federation_endpoints":             supportedState,
	"subordinates":                     supportedState,
	"audit_log":                        supportedState,
	"entity_configuration":             supportedState,
	"subordinate_config":               supportedState,
	"enroll_check":                     supportedState,
	"subordinate_jwks":                 supportedState,
	"subordinate_metadata":             supportedState,
	"subordinate_metadata_entity_type": supportedState,
	"subordinate_metadata_policy":      supportedState,
	"subordinate_metadata_policy_entity_type": supportedState,
	"subordinate_constraints":                 supportedState,
	"subordinate_statement":                   supportedState,
	"general_metadata_policy":                 supportedState,
	"general_metadata_policy_entity_type":     supportedState,
	"general_constraints":                     supportedState,
	"metadata_policy_crit":                    supportedState,
	"trust_anchors":                           supportedState,
	"trust_mark_types":                        supportedState,
	"trust_mark_issuers":                      supportedState,
	"trust_mark_owners":                       supportedState,
	"eligibility_check":                       supportedState,
	"trust_mark_instances":                    supportedState,

	// Status-changing routes accept expected_status (compare-and-swap; a
	// mismatch answers 409 and changes nothing) and PUT /status is
	// implemented.
	"conditional_status": supportedState,
	"subordinate_status": supportedState,

	// kms_rotation requires a key management system driving rotation;
	// without one the routes are implemented but not enabled.
	"kms_rotation": func(d infoFeatureDeps) FeatureState {
		if d.keyManagement.Keys != nil {
			return FeatureStateSupported
		}
		return FeatureStateDisabled
	},

	// The instance can issue trust marks iff its trust mark endpoint is
	// enabled — its own issuance capability, independent of any externally
	// registered trust mark issuers.
	"trust_mark_issuance": func(d infoFeatureDeps) FeatureState {
		if d.trustMarkEndpointEnabled() {
			return FeatureStateSupported
		}
		return FeatureStateDisabled
	},
	"trust_mark_subjects": func(d infoFeatureDeps) FeatureState {
		if d.trustMarkEndpointEnabled() {
			return FeatureStateSupported
		}
		return FeatureStateDisabled
	},

	// The statistics API is mounted iff the instance has a statistics storage
	// backend.
	"stats": func(d infoFeatureDeps) FeatureState {
		if d.statsEnabled() {
			return FeatureStateSupported
		}
		return FeatureStateDisabled
	},

	// User management, its authentication capabilities, and per-feature
	// privileges are implemented on the v2 mount. Session tokens inherit
	// their user's privileges; service tokens carry their own.
	"users":                supportedState,
	"auth:basic":           supportedState,
	"auth:session_tokens":  supportedState,
	"auth:service_tokens":  supportedState,
	"auth:actor_overwrite": supportedState,
	"auth:privileges":      supportedState,
}

// infoHandlers serves GET /info.
type infoHandlers struct {
	deps infoFeatureDeps
}

func (h *infoHandlers) get(c fiber.Ctx) error {
	features := make(map[string]string, len(infoFeaturesFixedOrder))
	for _, f := range infoFeaturesFixedOrder {
		if state, ok := infoFeatureStates[f]; ok {
			features[f] = string(state(h.deps))
		}
	}
	resp := infoResponse{
		SoftwareVersion: version.VERSION,
		APIVersion:      apiVersionV2,
		Features:        features,
	}
	// Report the caller's effective privileges when authenticated; absent for
	// anonymous requests (the open no-users bootstrap).
	if authed, _ := c.Locals(localsKeyAuthenticated).(bool); authed {
		resp.Privileges = effectivePrivileges(principalPrivileges(c))
	}
	return c.JSON(resp)
}

// registerInfo registers GET /info on the v2 mount (the v1 spec has no /info
// path). statsEnabled reports whether the instance has a statistics storage
// backend (whether the /stats routes are mounted).
func registerInfo(r fiber.Router, keyManagement KeyManagement, ctrl LighthouseController, statsEnabled func() bool) {
	r.Get(
		"/info", (&infoHandlers{
			deps: infoFeatureDeps{
				keyManagement:            keyManagement,
				trustMarkEndpointEnabled: ctrl.CanIssueTrustMarks,
				statsEnabled:             statsEnabled,
			},
		}).get,
	)
}
