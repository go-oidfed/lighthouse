package adminapi

import (
	"embed"
	"encoding/json"
	"fmt"
	"net"
	neturl "net/url"
	"strconv"
	"time"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"
	"github.com/pkg/errors"
	"gopkg.in/yaml.v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

//go:embed swagger.html swagger-users.html openapi.yaml openapi-v2.yaml openapi-users.yaml
var assets embed.FS

// routePaths carries the group-relative base paths that differ between the
// v1 and v2 admin API versions. The remaining registration functions mount
// group-relative literals identical in both versions.
type routePaths struct {
	AuthorityHints              string
	Keys                        string
	ECTrustMarks                string
	GeneralMetadataPolicies     string
	SubordinateMetadataPolicies string
}

// v1Paths returns the route paths of the v1 admin API.
func v1Paths() routePaths {
	return routePaths{
		AuthorityHints:              "/entity-configuration/authority-hints",
		Keys:                        "/entity-configuration/keys",
		ECTrustMarks:                "/entity-configuration/trust-marks",
		GeneralMetadataPolicies:     "/subordinates/metadata-policies",
		SubordinateMetadataPolicies: "/subordinates/:subordinateID/metadata-policies",
	}
}

// v2Paths returns the route paths of the v2 admin API. The subordinate
// variant keeps the :subordinateID segment: it is the fiber group base inside
// subordinates_metadata_policies.go.
func v2Paths() routePaths {
	return routePaths{
		AuthorityHints:              "/authorities",
		Keys:                        "/keys",
		ECTrustMarks:                "/entity-configuration/config/trust-marks",
		GeneralMetadataPolicies:     "/subordinates/metadata-policy",
		SubordinateMetadataPolicies: "/subordinates/:subordinateID/metadata-policy",
	}
}

// VersionMode names an admin API version that Register can mount.
type VersionMode string

const (
	// VersionV1 is the legacy v1 admin API (/api/v1/admin), which keeps the
	// subordinate event history.
	VersionV1 VersionMode = "v1"
	// VersionV2 is the v2 admin API (/api/admin/v2), which uses the admin
	// audit log (GET /auditlog) and GET /info.
	VersionV2 VersionMode = "v2"
)

// Options controls optional features of the admin API registration.
type Options struct {
	// Versions lists which admin API versions Register mounts, each a member
	// of {"v1", "v2"}. An empty list selects both v1 and v2 (backward
	// compatible). Duplicates are rejected.
	Versions []VersionMode
	// UsersEnabled controls whether the user management API is mounted.
	// Default behavior: enabled when left at zero value via a nil *Options in Register.
	UsersEnabled bool
	// Port, when > 0, is used to adapt the serverURL to the admin API port for docs.
	Port int
	// TrustMarkConfigInvalidator is called when entity configuration trust marks are modified
	// to invalidate any cached configurations. Can be nil if not using trust mark refresh.
	TrustMarkConfigInvalidator TrustMarkConfigInvalidator
	// TrustMarkCacheInvalidator is called after trust mark subjects or specs are
	// modified to invalidate the trust mark endpoint's cached eligibility
	// results and issued trust marks. Can be nil if there are no such caches.
	TrustMarkCacheInvalidator TrustMarkCacheInvalidator
	// JWKSUpdateHookApplier, when non-nil, is invoked after each authority-hint
	// mutation so that outbound JWKS-sync hooks can be re-attached at runtime.
	// A returned error is logged, not returned to the API client (the DB write
	// already succeeded).
	JWKSUpdateHookApplier func() error
	// Actor holds configuration for actor extraction from requests.
	// The actor is recorded in subordinate event history.
	Actor ActorConfig
	// SessionTTL is the lifetime of a session token issued by POST /login.
	// Zero uses the default (8 hours). Not used when Tokens is nil.
	SessionTTL time.Duration
	// StatsDetailedRetentionDays / StatsAggregatedRetentionDays expose the
	// stats retention config via GET /stats/retention so clients know which
	// ranges are backed by per-request logs (filterable) vs daily rollups.
	// Zero values make NewStatsAPI fall back to the defaults.
	StatsDetailedRetentionDays   int
	StatsAggregatedRetentionDays int
	// EnrollChecker, when set, is read lazily at each /enroll-check request
	// and returns the entity checker the enroll endpoint is configured with
	// (nil when none). Timeout/concurrency bounds live in the handler.
	EnrollChecker func() EnrollChecker
}

// sessionTTL returns the configured session token lifetime (nil-safe).
func (o *Options) sessionTTL() time.Duration {
	if o == nil {
		return 0
	}
	return o.SessionTTL
}

// statsRetentionDays returns the configured stats retention (nil-safe).
func (o *Options) statsRetentionDays() (int, int) {
	if o == nil {
		return 0, 0
	}
	return o.StatsDetailedRetentionDays, o.StatsAggregatedRetentionDays
}

// trustMarkCacheInvalidator returns the configured trust mark cache invalidator (nil-safe).
func (o *Options) trustMarkCacheInvalidator() TrustMarkCacheInvalidator {
	if o == nil {
		return nil
	}
	return o.TrustMarkCacheInvalidator
}

// jwksUpdateHookApplier returns the configured JWKS-sync hook applier (nil-safe).
func (o *Options) jwksUpdateHookApplier() func() error {
	if o == nil {
		return nil
	}
	return o.JWKSUpdateHookApplier
}

// Register mounts the admin API routes under the provided admin router for the
// versions in opts.Versions ("v1", "v2"). An empty or nil opts selects both
// versions for backward compatibility. A duplicate or unknown version fails
// registration.
func Register(
	r fiber.Router, serverURL string, storages model.Backends, fedEntity oidfed.FederationEntity,
	keyManagement KeyManagement, ctrl LighthouseController, opts *Options,
) error {
	modes := []VersionMode{VersionV1, VersionV2}
	if opts != nil && len(opts.Versions) > 0 {
		modes = opts.Versions
	}
	seen := make(map[VersionMode]bool, len(modes))
	for _, mode := range modes {
		if seen[mode] {
			return fmt.Errorf("adminapi: duplicate api version %q in options.Versions", mode)
		}
		seen[mode] = true
		switch mode {
		case VersionV1:
			if err := RegisterV1(r.Group("/api/v1/admin"), serverURL, storages, fedEntity, keyManagement, ctrl, opts); err != nil {
				return err
			}
		case VersionV2:
			if err := RegisterV2(r.Group("/api/admin/v2"), serverURL, storages, fedEntity, keyManagement, ctrl, opts); err != nil {
				return err
			}
		default:
			return fmt.Errorf(
				"adminapi: invalid api version %q (want %q or %q)", mode, VersionV1, VersionV2,
			)
		}
	}
	return nil
}

// RegisterV1 mounts the v1 admin API routes under the provided group.
func RegisterV1(
	r fiber.Router, serverURL string, storages model.Backends, fedEntity oidfed.FederationEntity,
	keyManagement KeyManagement, ctrl LighthouseController, opts *Options,
) error {
	return registerAPI(r, v1Paths(), "openapi.yaml", serverURL, storages, fedEntity, keyManagement, ctrl, opts, true)
}

// RegisterV2 mounts the v2 admin API routes under the provided group, then
// registers GET /info (the v2 spec includes users and stats paths).
func RegisterV2(
	r fiber.Router, serverURL string, storages model.Backends, fedEntity oidfed.FederationEntity,
	keyManagement KeyManagement, ctrl LighthouseController, opts *Options,
) error {
	if err := registerAPI(
		r, v2Paths(), "openapi-v2.yaml", serverURL, storages, fedEntity, keyManagement, ctrl, opts, false,
	); err != nil {
		return err
	}
	registerInfo(r, keyManagement, ctrl, func() bool { return storages.Stats != nil })
	return nil
}

// registerAPI mounts the admin API routes shared by both API versions under
// the provided group. specYAMLFile names the embedded OpenAPI document served
// at /openapi.yaml (and /openapi.json, /docs); paths carries the version's
// renamed group bases. mountLegacyOnly controls the v1-only surfaces: the
// users docs and the users/stats routes (users, tokens, and stats are mounted
// on both versions).
func registerAPI(
	r fiber.Router, paths routePaths, specYAMLFile, serverURL string,
	storages model.Backends, fedEntity oidfed.FederationEntity,
	keyManagement KeyManagement, ctrl LighthouseController, opts *Options, mountLegacyOnly bool,
) error {
	// If an admin port is provided in options, adapt the serverURL to include/override the port
	if opts != nil && opts.Port > 0 {
		serverURL = adaptServerURLPort(serverURL, opts.Port)
	}

	if err := serveSpecAssets(r, specYAMLFile, serverURL); err != nil {
		return err
	}

	// Serve users OpenAPI under dedicated paths (v1 only)
	if mountLegacyOnly {
		r.Get(
			"/openapi-users.yaml", func(c fiber.Ctx) error {
				data, err := assets.ReadFile("openapi-users.yaml")
				if err != nil {
					return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
				}
				c.Set(fiber.HeaderContentType, "application/yaml")
				return c.Send(data)
			},
		)

		// Serve users OpenAPI spec as JSON
		r.Get(
			"/openapi-users.json", func(c fiber.Ctx) error {
				data, err := assets.ReadFile("openapi-users.yaml")
				if err != nil {
					return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
				}
				jsonData, err := yamlToJSON(data)
				if err != nil {
					return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
				}
				c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
				return c.Send(jsonData)
			},
		)

		// Users docs page
		r.Get(
			"/docs/users", func(c fiber.Ctx) error {
				html, err := assets.ReadFile("swagger-users.html")
				if err != nil {
					return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
				}
				c.Set(fiber.HeaderContentType, fiber.MIMETextHTML)
				return c.Send(html)
			},
		)
	}
	var actorCfg ActorConfig
	if opts != nil {
		actorCfg = opts.Actor
	}

	if mountLegacyOnly {
		// v1: HTTP Basic plus plain actor extraction (unchanged).
		r.Use(authMiddleware(storages.Users))
		r.Use(actorMiddleware(actorCfg))
	} else {
		// v2: the audit middleware runs first so /login and /logout (mounted
		// below, before authentication) are themselves audited. Auth accepts
		// HTTP Basic or a session/service bearer token and sets the actor,
		// principal and auth method directly (no separate actor middleware).
		r.Use(auditMiddleware(storages.AuditLog))
		if storages.Tokens != nil {
			registerAuth(r, storages.Users, storages.Tokens, opts.sessionTTL())
		}
		r.Use(tokenAuthMiddleware(authDeps{
			users:       storages.Users,
			tokens:      storages.Tokens,
			actorHeader: actorCfg.Header,
		}))

		// Privilege enforcement (v2 only): runs after auth so the principal's
		// grants are in locals; gates each route group by path + method.
		r.Use(privilegeMiddleware("/api/admin/v2"))
	}

	// Subordinate event history is recorded only on v1 (its
	// /subordinates/{id}/history endpoint reads those events); v2 uses the
	// admin audit log instead. The flag rides the request context so the
	// shared mutation handlers record events only for v1.
	r.Use(subordinateEventsMiddleware(mountLegacyOnly))

	// Audit message header intake (validates X-Audit-Message on mutations).
	r.Use(auditMessageMiddleware())

	// Audit log (GET) — v2 only (v1 keeps the subordinate history endpoint).
	if !mountLegacyOnly {
		registerAuditLog(r, "/auditlog", storages.AuditLog)
	}

	// Entity Configuration
	registerEntityConfiguration(r, storages.AdditionalClaims, storages.KV, fedEntity, storages.PublishedTrustMarks, mountLegacyOnly)
	// Authority Hints
	registerAuthorityHints(r, paths.AuthorityHints, storages.AuthorityHints, opts.jwksUpdateHookApplier(), mountLegacyOnly)
	// Keys (with transaction support for key rotation)
	registerKeys(r, keyManagement, storages.KV, storages, paths.Keys)
	// Entity Configuration Trust Marks
	var trustMarkInvalidator TrustMarkConfigInvalidator
	if opts != nil {
		trustMarkInvalidator = opts.TrustMarkConfigInvalidator
	}
	registerEntityTrustMarks(r, paths.ECTrustMarks, storages.PublishedTrustMarks, trustMarkInvalidator, mountLegacyOnly)
	// Subordinates - all handlers registered via single entry point (with transaction support)
	RegisterSubordinateHandlers(r, paths, storages, fedEntity, ctrl, mountLegacyOnly)
	// Enroll check: preview the enroll entity checker's decision for a
	// subordinate (v2 only; the v1 spec has no such route).
	var enrollChecker func() EnrollChecker
	if opts != nil {
		enrollChecker = opts.EnrollChecker
	}
	if !mountLegacyOnly {
		registerEnrollCheck(r, storages, enrollChecker)
	}
	// Trust Mark Types and Issuance (with transaction support)
	registerTrustMarkTypes(r, storages, mountLegacyOnly)
	// Global Owners and Issuers
	registerTrustMarkOwners(r, storages.TrustMarkOwners, storages.TrustMarkTypes, mountLegacyOnly)
	registerTrustMarkIssuers(r, storages.TrustMarkIssuers, storages.TrustMarkTypes, mountLegacyOnly)
	registerTrustMarkIssuance(r, storages.TrustMarkSpecs, opts.trustMarkCacheInvalidator())
	// Issued trust mark instances list (iteration 6a) — v2 only.
	if !mountLegacyOnly {
		registerTrustMarkInstances(r, storages.TrustMarkInstances)
	}
	// Trust Anchors (TA repository management)
	registerTrustAnchors(r, storages.TrustAnchors, ctrl, mountLegacyOnly)
	// Federation Endpoints (dynamic endpoint management)
	registerFederationEndpoints(r, storages.FederationEndpoints, ctrl)
	// Users management is mounted on both API versions (v2 gained it for the
	// login/operator flow). Stats routes stay v1-only.
	if opts == nil || opts.UsersEnabled {
		registerUsers(r, storages.Users)
	}
	// Service token management — v2 only, with a token store.
	if !mountLegacyOnly && storages.Tokens != nil {
		registerTokens(r, storages.Tokens)
	}
	// Stats API (if stats storage is available) — mounted on both versions;
	// the v2 spec documents /stats under /api/admin/v2.
	if storages.Stats != nil {
		detailedDays, aggregatedDays := opts.statsRetentionDays()
		statsAPI := NewStatsAPI(storages.Stats, detailedDays, aggregatedDays)
		statsAPI.RegisterRoutes(r.Group("/stats"))
	}
	return nil
}

// serveSpecAssets serves an embedded OpenAPI document at the version's
// /openapi.yaml, its JSON conversion at /openapi.json, and the Swagger UI at
// /docs.
func serveSpecAssets(r fiber.Router, yamlFile, serverURL string) error {
	openapiRaw, err := assets.ReadFile(yamlFile)
	if err != nil {
		return errors.Wrap(err, "adminapi: failed to read "+yamlFile)
	}
	// Update servers section to point to this instance
	openapiData := updateOpenAPIServers(openapiRaw, serverURL)
	// The v2 spec additionally advertises the session/service bearer schemes;
	// v1 remains HTTP Basic only.
	openapiData = ensureAuthSecurity(openapiData, yamlFile == "openapi-v2.yaml")
	swaggerHTML, err := assets.ReadFile("swagger.html")
	if err != nil {
		return errors.Wrap(err, "adminapi: failed to read swagger.html")
	}

	r.Get(
		"/openapi.yaml", func(c fiber.Ctx) error {
			c.Set(fiber.HeaderContentType, "application/yaml")
			return c.Send(openapiData)
		},
	)

	// Serve OpenAPI spec as JSON (for client-side manipulation)
	openapiJSON, err := yamlToJSON(openapiData)
	if err != nil {
		return errors.Wrap(err, "adminapi: failed to convert "+yamlFile+" to JSON")
	}
	r.Get(
		"/openapi.json", func(c fiber.Ctx) error {
			c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			return c.Send(openapiJSON)
		},
	)

	r.Get(
		"/docs", func(c fiber.Ctx) error {
			c.Set(fiber.HeaderContentType, fiber.MIMETextHTML)
			return c.Send(swaggerHTML)
		},
	)
	return nil
}

func updateOpenAPIServers(doc []byte, serverURL string) []byte {
	if serverURL == "" {
		return doc
	}
	// Unmarshal full doc
	var full map[string]any
	if err := yaml.Unmarshal(doc, &full); err != nil {
		return doc
	}
	full["servers"] = []map[string]any{
		{
			"url":         serverURL,
			"description": "This instance",
		},
	}
	res, err := yaml.Marshal(full)
	if err != nil {
		return doc
	}
	return res
}

// adaptServerURLPort updates or adds the port to the provided serverURL.
// If the input is invalid, it returns the original serverURL.
func adaptServerURLPort(serverURL string, port int) string {
	if serverURL == "" || port <= 0 {
		return serverURL
	}
	u, err := neturl.Parse(serverURL)
	if err != nil {
		return serverURL
	}
	host := u.Host
	if host == "" {
		return serverURL
	}
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		// no port present, just append
		u.Host = net.JoinHostPort(host, strconv.Itoa(port))
		return u.String()
	}
	// replace existing port
	u.Host = net.JoinHostPort(name, strconv.Itoa(port))
	return u.String()
}

// ensureAuthSecurity injects the HTTP security schemes and a global security
// requirement into the OpenAPI document, if not already present. Basic auth is
// always advertised; when includeTokens is true the v2 session/service bearer
// schemes are advertised as alternatives too.
func ensureAuthSecurity(doc []byte, includeTokens bool) []byte {
	var full map[string]any
	if err := yaml.Unmarshal(doc, &full); err != nil {
		return doc
	}
	// Ensure components.securitySchemes.basicAuth
	components, _ := full["components"].(map[string]any)
	if components == nil {
		components = map[string]any{}
		full["components"] = components
	}
	securitySchemes, _ := components["securitySchemes"].(map[string]any)
	if securitySchemes == nil {
		securitySchemes = map[string]any{}
		components["securitySchemes"] = securitySchemes
	}
	if _, exists := securitySchemes["basicAuth"]; !exists {
		securitySchemes["basicAuth"] = map[string]any{
			"type":   "http",
			"scheme": "basic",
		}
	}
	if includeTokens {
		securitySchemes["sessionToken"] = map[string]any{
			"type":   "http",
			"scheme": "bearer",
		}
		securitySchemes["serviceToken"] = map[string]any{
			"type":   "http",
			"scheme": "bearer",
		}
	}
	// Set global security if absent (a list of alternatives: any one scheme).
	if _, exists := full["security"]; !exists {
		security := []map[string]any{{"basicAuth": []any{}}}
		if includeTokens {
			security = append(security,
				map[string]any{"sessionToken": []any{}},
				map[string]any{"serviceToken": []any{}},
			)
		}
		full["security"] = security
	}
	res, err := yaml.Marshal(full)
	if err != nil {
		return doc
	}
	return res
}

// yamlToJSON converts a YAML document to JSON.
func yamlToJSON(yamlData []byte) ([]byte, error) {
	var data any
	if err := yaml.Unmarshal(yamlData, &data); err != nil {
		return nil, err
	}
	// Convert map[string]any recursively (yaml.v3 uses map[string]any)
	data = convertMapKeysToStrings(data)
	return json.Marshal(data)
}

// convertMapKeysToStrings recursively converts map keys to strings for JSON compatibility.
// YAML allows non-string keys, but JSON requires string keys.
func convertMapKeysToStrings(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, val := range x {
			m[k] = convertMapKeysToStrings(val)
		}
		return m
	case map[any]any:
		m := make(map[string]any, len(x))
		for k, val := range x {
			key, _ := k.(string)
			m[key] = convertMapKeysToStrings(val)
		}
		return m
	case []any:
		for i, val := range x {
			x[i] = convertMapKeysToStrings(val)
		}
		return x
	default:
		return v
	}
}
