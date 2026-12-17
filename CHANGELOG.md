## LightHouse 0.30.0

### Features

- **Admin API v2 (`/api/admin/v2`) alongside v1 (`/api/v1/admin`).** The
  v2 admin API implements the draft-kodden-oidfed-admin v2 contract
  (`api/adminapi/openapi-v2.yaml`, served at `/api/admin/v2/docs`):
  - `GET /api/admin/v2/info` capability discovery with per-feature states.
  - Merge-patch (RFC 7386) PATCH on trust anchors, trust mark
    owners/issuers/types/subjects, federation endpoints, constraints,
    metadata policies and subordinate metadata; `expected_status`
    compare-and-swap on subordinate and trust mark subject status changes.
  - Aggregate config resources: `GET/PUT/PATCH/DELETE
    /api/admin/v2/entity-configuration/config` and
    `/api/admin/v2/subordinates/config` (translation layers over the
    existing per-piece storage).
  - Extended subordinate PUT/PATCH: `ReplaceSubordinate`/`UpdateSubordinate`
    accept `additional_claims`, `crit`, `jwks`, `metadata`, `metadata_policy`
    and `constraints` (v1 keeps its flat fields).
  - `GET /api/admin/v2/trust-marks/instances`: list issued trust marks with
    query-time derived `state`, type/subject/state filters and pagination.
  - `POST /api/admin/v2/subordinates/{subordinateID}/enroll-check`: preview
    the enroll entity checker's decision (no body; server-side EC fetch with
    a 20s bound; 503 `enroll_check_busy` under load).
- **Admin audit log (v2).** `GET /api/admin/v2/auditlog` records every
  mutation with actor, outcome, `X-Audit-Message` and `data_before`/`data_after`
  snapshots. The admin API surfaces are version-selectable via the
  `admin.versions` config list (`v1`, `v2`, both — the default).
- **Level-capped audit-log reads (v2).** `GET /api/admin/v2/auditlog` now
  shows a capped viewer only entries whose resource's privilege group it holds
  (page contents and `pagination.total` included); legacy full admins are
  unchanged. Each entry records its privilege group at capture time via the new
  internal `admin_events.privilege_group` column
  (`MIGRATION_auditlog_privilege_group.sql`); ungated entries (`/login`,
  `/logout`) and pre-existing rows are full-admin-only, and a principal
  holding no operational group (e.g. only `auditlog:ro`) sees an empty log.
- **v1 keeps its legacy subordinate history.** `GET
  /api/v1/admin/subordinates/{id}/history` and the subordinate event system
  are retained on v1; audit logging and the new aggregate/feature routes
  (`/…/config`, `/trust-marks/instances`, `/enroll-check`) are v2-only.
- **Stats API server-side filters.** `GET /stats/summary`, `/stats/top/*`,
  `/stats/timeseries` and `/stats/latency` accept `status`, `client_ip`,
  `user_agent`, `param_key` and `param_value` query parameters and narrow the
  per-request-log queries accordingly (exact matching; the user agent matches
  via its FNV-1a index, query parameters inside the captured JSON). Filtering
  only applies within the detailed-log retention window — the daily rollup
  endpoint (`/stats/daily`) is unchanged. Retention periods remain exposed via
  `GET /stats/retention`.
- **Proactive resolve responses are stored in the lighthouse DB.** Precomputed
  resolve responses (unsigned JSON and/or signed JWT) now live in the
  `resolve_responses` table (created automatically by `AutoMigrate`) instead
  of a filesystem directory, so multi-replica deployments share one cache
  without a mounted volume. The `response_storage_dir` proactive-resolver
  config key is removed (existing values are ignored). The background entity
  collector now feeds the proactive resolver, so the cache is actually
  populated for deployments that enable proactive resolution; use
  `response_storage_store_json`/`response_storage_store_jwt` on the resolve
  endpoint plus an entity collection endpoint with `interval_seconds > 0`.
  Enabling the resolver without a periodic entity collection (no collection
  endpoint, or `interval_seconds: 0`) logs a start-up warning — the cache
  stays empty and requests fall back to live resolution.

### Bugfixes

- **Audit-log snapshots no longer expose GORM-managed timestamps, and
  no-op mutations are not recorded.** `data_before`/`data_after` on
  `GET /api/admin/v2/auditlog` omit `created_at`/`updated_at` (at any nesting
  depth), and a mutation whose before/after snapshots are identical (an
  effective no-op — a PATCH/PUT that writes the same state, where GORM only
  bumped `updated_at`) produces no audit entry at all. Creates, deletes, and
  genuine changes are still logged.
- **Trust mark types with no linked issuers are now published as issuable by
  all entities.** The Entity Configuration's `trust_mark_issuers` now emits
  `"*"` for a type that has no authorized issuers (previously the type was
  omitted entirely, silently restricting issuance). Types with explicit
  issuers still list their entity IDs.
- **Trust mark owner creation now requires a JWKS.** Creating an owner
  through the admin API (`POST /trust-marks/owners`, v1
  `POST /trust-mark-types/{id}/owner`, or an inline `trust_mark_owner` on
  type create/update) without a JWKS is rejected with a 400 — matching the
  OpenAPI `required` lists. Previously it silently created a jwks-less owner
  (which a `jwks_id = 0` insert had misreported as 409 "owner already
  exists" on SQLite). The `owner_id` link branch of the v1 type-scoped route
  still works without a JWKS, and `lhsetup`/config migration are unaffected
  (they write storage directly).
- **Admin token and user grants are capped to the grantor's own privileges.**
  In the v2 admin API, a principal may no longer create a service token
  (`POST /api/admin/v2/tokens/`) or a user (`POST /api/admin/v2/users/`,
  `PUT /api/admin/v2/users/:username`) with privileges it does not itself
  hold — such requests are refused with 403, and an omitted/blank grant list
  on a capped creator now inherits the creator's grants instead of silently
  meaning full admin. Token reads are scoped in step: a caller without a
  `users` grant sees only its own tokens, a caller with a `users` grant sees
  tokens capped to its own level, and user reads are level-capped the same
  way. Full admins (no explicit grants) keep the legacy behavior unchanged.

### Breaking Changes

- **Composite (PQC-hybrid) signatures now follow**
  `draft-ietf-jose-pq-composite-sigs-07` / RFC 10073, and `ML-DSA-65-Ed25519`
  and `ML-DSA-87-Ed448` are no longer supported. Signatures produced by older
  releases no longer verify by default, and new signatures do not verify under
  older library versions; re-sign issued artifacts while older tokens remain in
  circulation. Existing composite private keys still load and are written in
  the draft-07 format on the next export. `ML-DSA-65-ES384` was added.
- **Composite private keys stored in the legacy encoding are migrated
  automatically.** The legacy raw-scalar ECDSA key encoding is rewritten to the
  draft-07 encoding on first load from the filesystem or database KMS,
  including a single `filesystem.key_file`. No manual key migration is
  required.

### Deprecated

- **Temporary legacy composite signature verification.** The new
  `signing.legacy_composite_wire_format` option
  (`LH_SIGNING_LEGACY_COMPOSITE_WIRE_FORMAT`, default `false`) also verifies
  composite-signed tokens produced before the draft-07 wire-format change. It
  affects verification only; signing always uses the current format. This
  option will be removed in a future release; see `docs/migration/0.30.md`.

- **The v1 admin API** (`/api/v1/admin`) is deprecated and will be removed in
  a future release; configure `admin.versions: ["v2"]` and use v2. Migrate
  existing subordinate history into the audit log with
  `lhmigrate subordinate-events` (see `docs/migration/0.30.md`).

### Internal

- **Admin API writes are transactional across stores.** Every multi-store
  write path now runs in a single DB transaction: trust mark subject delete /
  status change (revoke + delete/save), trust mark type/owner/issuer relation
  replacements, federation endpoint auth trust anchor replaces, and the
  `/subordinates/config` aggregate (all four KV pieces in one transaction, so
  a partial failure can no longer leave a mixed configuration).
- **Storage fixes.** Full-replacement `Set` on the entity configuration and
  per-subordinate additional claims now purges tombstones with a hard delete,
  so re-setting the same claim names no longer collides with the unique
  index left by soft-deleted rows.
- **Issued trust mark instances list** backed by
  `IssuedTrustMarkInstanceStore.List` (query-time state derivation, no stored
  state column).
- Dependency bumps:
  - `github.com/go-oidfed/lib` 0.15.0 -> 0.16.0
  - `github.com/lestrrat-go/jwx/v4` 4.7.0 -> 4.7.2
  - `github.com/jwx-go/compsig/v4` 4.0.6 -> 4.1.0
  - `github.com/lestrrat-go/dsig` 1.4.0 -> 1.5.0
  - `github.com/coreos/go-oidc/v3` 3.21.0 -> 3.22.0
  - `github.com/go-jose/go-jose/v4` 4.1.7 -> 4.1.8
  - `github.com/lithammer/fuzzysearch` 1.1.8 -> 1.1.9

## LightHouse 0.24.1

### Bugfixes

- **Federation endpoint `private_key_jwt` authentication now enforces stricter
  client assertion checks.** A client assertion is accepted only when its `aud`
  claim contains exactly the endpoint's entity ID, its lifetime (`exp - iat`)
  is at most 5 minutes, and its `jti` claim is at most 255 characters. The
  assertion's JTI is recorded atomically and authentication fails closed when
  the JTI cannot be recorded, preventing concurrent or repeated use of the same
  assertion.
- **Cache-based JTI replay prevention remains effective when the shared cache
  cannot retain entries long enough.** When
  `storage.endpoint_auth.jti_backend` is `cache` and either caching is disabled
  or `cache.max_lifetime` is shorter than 6 minutes (the assertion lifetime
  plus the clock-skew buffer), LightHouse logs a warning at startup and uses a
  dedicated in-memory JTI cache that retains entries for 6 minutes.
- **Admin API trust mark writes now take effect immediately on the trust mark
  endpoint.** The endpoint's eligibility and issued-trust-mark caches were only
  ever dropped on TTL expiry, so a subject blocked (or a spec edited) through
  the Admin API could keep being served a cached trust mark — or an eligibility
  result — until the cache expired. Now every admin write invalidates the
  affected entries:
  - Subject writes (create, update, status change, delete, additional claims)
    drop that subject's cached eligibility result and issued trust mark.
  - Spec writes (update, patch, delete) drop the cached results of every
    subject of the affected trust mark type, including on a trust mark type
    rename (both the old and new type).
  - Failed writes invalidate nothing.
- **Trust anchor JWKS replacement and deletion no longer fail with foreign-key
  errors.** Replacing or deleting a trust anchor's JWKS deleted the old JWKS row
  while `trust_anchors.jwks_id` still referenced it, which the foreign-key
  constraint rejected. The trust anchor is now relinked or unlinked before the
  old JWKS row is deleted. `TrustAnchorStorage.Update` and the reactivation
  branch of `Create` also save the trust anchor and replace its JWKS in one
  transaction, so a failed replacement no longer leaves a partially updated row.
- **Deleting a trust anchor now removes it from runtime state by entity ID.**
  The Admin API delete handler passed the numeric path ID to the JWKS refresher
  and in-memory trust anchor repository, which are keyed by entity ID, so both
  removals were no-ops. The handler now resolves the row first and removes the
  trust anchor by its entity ID after a successful delete.
- **Authenticated POST requests to the subordinate listing endpoint now honor
  their parameters.** With client authentication enabled the endpoint is
  registered for POST and clients send `entity_type`, `trust_marked`,
  `trust_mark_type`, and `intermediate` in the form body next to
  `client_assertion`. The request fields now have form tags and the
  `intermediate` check uses the parsed request value, so filters are applied
  instead of returning the full subordinate list.
- **Admin API path parameters are now percent-decoded.** Fiber keeps escapes of
  characters that are not unreserved, so `c.Params` returned values such as
  `https:%2F%2Fexample.org` or `display%20name`. All Admin API handlers now read
  path parameters through `pathParam`, so metadata claim names, entity IDs, and
  trust mark types are stored and looked up under their decoded values. A
  malformed escape is passed through unchanged.
- **Enrollment no longer overwrites operator-managed subordinate fields or
  conflicts on existing inactive or soft-deleted subordinates.** Both enrollment
  endpoints now use a transactional `SubordinateStorage.Enroll` operation that
  preserves `description`, metadata, metadata policy, constraints,
  `enable_jwks_update`, `jwks_poll_interval`, and additional claims, while
  overwriting only status, JWKS, and the entity type set. Soft-deleted
  subordinates are reactivated instead of conflicting, and the enroll endpoint
  returns a statement built from the persisted row. Blocked subordinates still
  receive `403`; active and pending behavior is unchanged.

### Internal

- **Trust mark endpoint caches are shared and reload-safe.** The eligibility
  and issued-trust-mark caches now live on the `LightHouse` for the process
  lifetime and are reused across endpoint reloads, so a legacy path still being
  served by a previous handler shares the same caches the Admin API
  invalidates. The caches are created under a lock (`trustMarkEndpointCaches`),
  so concurrent endpoint loads converge on one pair, and a nil cache pair from
  a legacy registration can no longer drop the live caches.
- **Deprecated `AddTrustMarkEndpoint`** in favor of
  `AddTrustMarkEndpointWithConfig`: the wrapper attaches no eligibility or
  issued-trust-mark caches and does not share the DB-loaded endpoints' cache
  pair. Existing callers keep working.
- Dependency bumps:
  - `github.com/go-oidfed/lib` 0.14.0 -> 0.15.0
  - `github.com/gofiber/fiber/v3` 3.6.1 -> 3.7.0
  - `github.com/lestrrat-go/jwx/v4` 4.6.0 -> 4.7.0
  - `github.com/redis/go-redis/v9` 9.23.0 -> 9.24.1
  - `golang.org/x/crypto` 0.58.0 -> 0.61.0

## LightHouse 0.24.0

### Features

- **Outbound JWKS sync to superiors (`authority_hints[].jwks_sync`).**
  When LightHouse rotates its own federation keys it can notify each superior
  (authority hint) so the superior keeps the stored JWKS fresh. Two modes map
  onto the go-oidfed lib hooks: `push` (`JWKSUpdateHook`, posts a signed JWK Set
  to the superior's `federation_jwks_update_endpoint`) and `trigger`
  (`TriggerUpdateHook`, POSTs the entity_id authenticated with `private_key_jwt`
  to the superior's `federation_jwks_update_trigger_endpoint`). Omitted/`none` =
  no syncing (default).
  - Configured per authority hint in the DB; the Admin API
    (`POST`/`PUT`/`DELETE /api/v1/admin/entity-configuration/authority-hints`)
    and `lhsetup` accept a `jwks_sync` object with `mode`, `jwt_lifetime`
    (push), `timeout`, and `headers`.
  - Hooks are re-attached at runtime after each authority-hint mutation, so
    `jwks_sync` changes take effect without a restart. Endpoint URLs and
    algorithms are resolved dynamically from each superior's Entity
    Configuration.
  - Hooks fire on scheduled and manual rotation (KMS `db`, `filesystem`,
    `pkcs11`); first-boot key seeding does not notify superiors. This is
    outbound-only and never published in the entity configuration.
  - The federation KMS is now loaded without starting automatic rotation;
    `NewLightHouse` attaches hooks and then starts rotation.

### Enhancements

- **Resolve endpoint now resolves through `LocalMetadataResolver`.**
  `createResolveResponse` delegates to the library's canonical local
  resolution pipeline — trust tree build, signature verification, metadata
  policy, shortest-chain selection, trust mark verification — instead of
  reimplementing it inline. New behavior:
  - Resolution is deadline-bounded: go-oidfed/lib 0.14 runs the build in
    parallel and imposes its own ~15s deadline on the trust tree build and
    HTTP fetches, aborting them at that bound instead of running out each
    fetch's timeout. (The request context is not wired into Fiber v3, so the
    build no longer aborts early on client disconnect.)
  - The response now includes the resolved `trust_anchor` claim.
  - Failure stages are preserved via the library's exported resolver errors
    (`ErrNoTrustChainFound` / `ErrNoTrustChainWithValidMetadata`, matched with
    `errors.Is`), so the endpoint still answers `404 invalid_trust_chain` and
    `404 invalid_metadata` as before.

### Bugfixes

- **Federation endpoints with broken client-auth config are no longer
  advertised-but-dead.** Each `Add*Endpoint` built its `private_key_jwt` auth
  middleware *after* publishing the endpoint URL in the Entity Configuration.
  If auth was enabled without the required `auth_trust_anchors` (or another
  middleware prerequisite), the constructor failed and the endpoint was
  silently skipped from the dispatcher, and every call returned
  `404 "no endpoint registered for path ..."` while the EC still advertised the
  URL. The auth middleware is now constructed *before* the URL is published, so
  such a misconfiguration fails loudly at load time (`failed to load endpoint
  from DB`) and advertises nothing. Fixed for fetch, list, resolve, entity
  collection, enroll, enroll request, historical keys, JWKS update triggers,
  and all trust mark endpoints.

- A `kid` must uniquely identify a key in a JWKS. Two keys sharing a `kid`
  could previously be stored and published together in an Entity Configuration
  or signed JWKS, producing an invalid value.
  - `DBPublicKeyStorage.Add` now returns a `public.DuplicateKIDError` when a
    key's `kid` is already present (previously it silently did nothing);
    `AddAll` rejects conflicting batches atomically (adding none).
  - The Entity Configuration, admin `GET /entity-configuration/jwks`, and
    historical keys JWKS sets now merge the KMS-managed and API-managed
    storages into a single kid-unique set via `PublicKeyEntryList.JWKS()`
    (which keeps the deterministic earliest-`nbf`/earliest-`iat` winner on a
    collision), instead of blindly appending every key.
  - Migrations (`NewDBPublicKeyStorageFromStorage`,
    `NewFilesystemPublicKeyStorageFromStorage`) now fail loudly on a legacy
    source containing duplicate `kid` claims rather than silently dropping
    keys.
  - The admin API returns **409** (`invalid_request`) when a key with an
    already-present `kid` is posted, instead of a generic 500.
- **PUT/PATCH contract.** `PUT` is now consistently a full replacement:
  identity fields (`entity_id`, endpoint `type`, issuer, `trust_mark_type`,
  additional-claim names)
  are **required** in the body (never derived from the URL path or DB id)
  and may be changed — a value colliding with another resource returns 409;
  optional data fields omitted from the body are reset to their
  zero/default. `PATCH` is the partial-update verb. Affected routes:
  - `PATCH …/authority-hints/{id}`), to enable/disable
    `jwks_sync` on an existing hint is a one-field PATCH
  - `PUT …/subordinates/{id}` is a true full replacement (`ReplaceSubordinate`);
    the old partial-update behavior lives on as `PATCH`, which was already
    the documented preference.
  - `PUT …/trust-anchors/{id}`, `PUT …/federation-endpoints/{type}`,
    `PUT …/trust-marks/issuers/{id}` now require their identity field and
    no longer auto-derive it from the path; renames write through (409 on
    collision).

- Subordinate JWKS refreshing no longer accepts expired material.
  - An expired (or not-yet-valid) Entity Configuration is rejected: the
    `federation_jwks_update_trigger_endpoint` (and periodic refresh) refuse a
    fetched EC that is not time-valid (502 `server_error`).
  - Expired stored federation keys are excluded from verification. Both the
    EC refresh/trigger path and the `federation_jwks_update_endpoint` verify
    the incoming signature only against non-expired stored keys (401
    `invalid_client` when only expired keys remain), so a subordinate must
    publish its new key (or signed JWK Set) signed with an old key that is
    still valid. The stored JWKS still retains expired keys for publishing
    history, but they are publish-only and no longer usable for verification.
  - A fetched Entity Configuration whose `iss`/`sub` do not equal the
    subordinate's entity ID is rejected (502 `server_error`) — an EC must be
    self-issued for the subordinate being refreshed.

### Internal

- **Upgraded `github.com/gofier/fiber/v2` → `v3.6.1`.**

## LightHouse 0.23.1

### Bugfixes

- Fixed application of metadata policy for custom entity types

## LightHouse 0.23.0

- Upgraded to Go **1.27**


### Enhancements

- Added `lhmigrate keys mldsa` to re-encode ML-DSA private keys written by
  earlier versions (legacy PKCS#8 encoding) in the interoperable RFC 9935
  seed-only PKCS#8 encoding. See the [migration guide](docs/migration/0.23.md).
- Added a `disable_delegated_collection` config option to the entity
  collection endpoint. When `true`, collection does not use a subordinate's
  published `federation_collection_endpoint` to enumerate its subtree
  (delegation), falling back to recursive subordinate listing. Default is
  `false` (delegation enabled).

### Internal

- Upgraded the underlying federation library to 0.13.0, which changes the
  PEM encoding of ML-DSA private keys (see enhancement above).

### Bug Fixes

- Fixed authenticated federation endpoint requests failing with a spurious
  `404 Cannot <method> <path>` although client authentication succeeded
  (affected all endpoints with `auth_enabled: true`, e.g. the trust mark
  status endpoint). See issue #123.
- Fixed authentication error responses (e.g. `401 invalid_client`) being
  overwritten by the endpoint handler's own response body.

## LightHouse 0.22.5

### Enhancements

- Lighthouse now uses a custom user agent string (`LightHouse <version>`)
  for its outbound HTTP requests.

### Internal

- Upgraded the underlying federation library to 0.11.4.
- Dependency bumps:
  - `github.com/lestrrat-go/jwx/v4` 4.4.0 -> 4.5.0
  - `golang.org/x/crypto` 0.56.0 -> 0.57.0
  - `gorm.io/driver/postgres` 1.6.2 -> 1.6.3

## LightHouse 0.22.4

### Bug Fixes

- Fixed a bug where issued trust marks were not persisted to the `issued_trust_marks` tracking table. A stale
  foreign key on `issued_trust_mark_instances.trust_mark_subject_id` (introduced by a removed/now-unused GORM
  `TrustMarkSubject` association) rejected inserts for subjects that were not pre-registered, leaving their issued
  trust marks untracked and un-revocable. The dead association was removed and a startup migration now drops the
  stale constraint on existing databases.
  - This fixes (potential) empty trust mark listings
  - This fixes (potential) revocation failures
  - This fixes (potential) trust mark status queries
- Fixed `lhsetup` so that providing the entity ID of an existing trust anchor in "Add/update a trust anchor" now
  updates it instead of failing with a "trust anchor already exists" error.
- Fixed `lhsetup` so that trust anchors set for authentication on federation endpoints are actually stored. Existing
  trust anchors can be picked by index from the numbered list, and any entity ID that is not yet a stored trust
  anchor is auto-created (without a JWKS) before the endpoint is saved.
- Fixed the Admin API so trust anchors can be read, updated, and deleted by their internal numeric id via
  `GET/PUT/DELETE /api/v1/admin/trust-anchors/{id}` (the previous `{entityID}` path parameter could not match URL
  entity IDs and reported "trust anchor not found"). The OpenAPI spec for this path was updated accordingly.
- Fixed the OpenAPI spec so endpoint authentication trust anchors (`/federation-endpoints/{type}/auth-trust-anchors`
  and `AddFederationEndpoint.auth_trust_anchors`) are documented as arrays of trust anchor entity IDs (strings)
  instead of integers, matching the actual API.

## LightHouse 0.22.3

### Enhancements

- DB-backed entity checker configs (trust mark `eligibility_config` and enroll checkers) now accept `trust_anchors` 
  given as both the entity-ID string form and the object form; object entries are normalized to entity-ID references.

### Bug Fixes

- Fixed a bug where issued trust marks omitted the trust mark spec's general `additional_claims`.

## LightHouse 0.22.2

### Bug Fixes

- Fixed a bug where the subrodinate fetch endpoint would return valid subordinate statements for non-active entities (e.g. blocked).
- Fixed a bug where deleting a trust mark type's owner did not release its `entity_id` for reuse.
- Fixed the trust mark status endpoint reporting expired trust marks as `invalid` instead of `expired`.
- Fixed a bug where writing constraints (or other subordinate-specific values such as metadata or a metadata policy) on a subordinate without its own metadata policy silently materialized the general metadata policy into the subordinate's row, freezing it and decoupling it from future general-policy changes. Subordinate-specific writes now persist only what is explicitly set; unaffected values keep live-following the general policy until explicitly synced via `POST /subordinates/{id}/metadata-policies` or `POST /subordinates/{id}/constraints`.

## LightHouse 0.22.1

### Features
- Added two new Entity Checkers:
  - **`cmd`** — runs an external command per entity; writes the Entity Configuration payload to stdin and exposes `ENTITY_ID`/`ENTITY_TYPES` env vars. Exit 0 allows; non-zero denies (stderr used as description).
  - **`http`** — sends a per-entity HTTP request to a decision service (default `POST`, default body_mode `entity_configuration`). 2xx allows; 4xx denies with status passthrough; 5xx/network errors return 502. Unlike `http_list`, this delegates the decision to the remote service on every request (no caching).

---

## LightHouse 0.22.0

This is a major release. Federation endpoints and trust anchors have moved from the config file into the database and are now managed at runtime via the Admin API. A new `lhsetup` tool, subordinate JWKS refreshing, post-quantum signing, and a zerolog-based logging stack round out the headline changes.

> **You must be on at least 0.20.0 to migrate to 0.22.x.** See the [migration guide](docs/migration/0.22.md). Back up your config file and database before migrating.

### Breaking Changes

#### Trust Anchor Repository
Trust anchors are no longer configured in the config file. They are now stored once in the database as a single source of truth, referenced by entity ID, and resolved live at request time. All former config locations (`federation_data.trust_anchors`, `endpoints.auth.trust_anchors`, per-endpoint `auth_trust_anchors`, entity checker `trust_anchors`, `allowed_trust_anchors`) are consolidated into the `trust_anchors` table. Manage them via `GET/POST/PUT/DELETE /api/v1/admin/trust-anchors`. Trust anchors can optionally auto-refresh their JWKS (`enable_jwks_update`, `key_poll_interval`).

#### Dynamic Federation Endpoints
Federation endpoints (fetch, list, resolve, trust mark, entity collection, enroll, etc.) are now database-managed. Paths, URLs, auth settings, and type-specific config are stored in the `federation_endpoints` table and can be changed at runtime via the Admin API without restarting. Endpoints are served through a single catch-all dispatcher backed by an in-memory registry that reloads atomically on Admin-API changes (with entity-configuration cache invalidation). The `endpoints` section has been removed from the config file; only JTI storage settings remain, now under `storage.endpoint_auth`.

#### Prefork Mode Removed
`server.prefork` and `LH_SERVER_PREFORK` are removed. LightHouse always runs as a single process (prefork caused inconsistencies with in-memory caches, the trust anchor repository, and the endpoint registry). Existing `prefork: true` entries are silently ignored — remove them.

#### Environment Variable Rename
JTI env vars renamed:
- `LH_ENDPOINTS_AUTH_JTI_BACKEND` → `LH_STORAGE_ENDPOINT_AUTH_JTI_BACKEND`
- `LH_ENDPOINTS_AUTH_JTI_CLEANUP_INTERVAL` → `LH_STORAGE_ENDPOINT_AUTH_JTI_CLEANUP_INTERVAL`

### New Features

#### Subordinate JWKS Refreshing
Three complementary mechanisms keep a subordinate's JWKS current after key rotation:
- **Periodic refreshing** — LightHouse polls the subordinate's entity configuration on a schedule (opt-in per subordinate via `enable_jwks_update` / `jwks_poll_interval`).
- **JWKS Update Trigger endpoint** (`jwks_update_trigger`) — a subordinate POSTs to request LightHouse re-fetches its JWKS.
- **JWKS Update endpoint** (`jwks_update`) — a subordinate POSTs a signed JWK Set (`application/jwk-set+jwt`) with its new keys directly.

Each mechanism records events (`jwks_refreshed`, `jwks_update_triggered`, `jwks_updated`) in the subordinate's history.

#### Expired Key Filtering & Statement Expiration Capping
Subordinate statements now omit keys whose `exp` has passed (publish-only; stored JWKS retains all keys for 
verification during rotation). The statement's own `exp` is capped to the latest published key expiration so it never outlives advertised keys.

#### Subordinate Statement Caching
Fetch-endpoint subordinate statements are now cached, keyed by entity ID, with key-based invalidation. Admin routes that modify subordinate state resolve the DB ID → entity ID to invalidate the precise cache entry.

#### Post-Quantum & Hybrid Signing Algorithms
Added support for ML-DSA (FIPS 204) and composite PQC-hybrid signatures. Also added `Ed448`, `ES256K`, and curve-specific `Ed25519` (the polymorphic `EdDSA` form is deprecated).

#### Key Announcement Lead Time
Two new key-rotation options control how far in advance a new key is published before becoming active: 
`key_announcement_lead_time` (fixed) and `key_announcement_lead_time_ec_multiplier` (multiplier on EC lifetime; takes precedence).
Default is `max(5 × EC lifetime, 24h)`.

#### Interactive Setup Tool (`lhsetup`)
A new `lhsetup` binary interactively prompts for all DB-managed configuration and writes it to the database — an alternative to `lhmigrate config2db` (automated) or the Admin API (runtime). Includes a `show` command for read-only inspection. Shipped in the Docker image.

#### Stats Aggregator with Backfill
Daily statistics aggregation now backfills missing days on startup (within the detailed-log retention window) so `/stats/daily` is populated immediately rather than only after the next 2 AM tick. Safe to run repeatedly; existing rows and already-purged data are never overwritten.

#### New `except` metadata policy operator
The [`except` metadata policy operator](https://zachmann.github.io/federation-except-operator/main.html) is now supported.

### Improvements

- **Logging migrated from logrus to zerolog.** New `logging.internal.stderr_format` (`console`/`json`) and `dir_format` (`json`/`console`) let stderr and file outputs use different formats independently. The dead "smart logger" config was removed.
- **PATCH support** for partial subordinate updates (preferred over PUT for partial changes).

### Bug Fixes

- **Soft-deleted subordinates are reactivated** when updated via the Admin API (mirrors Add behavior).
- **Stats middleware fix:** response status is now logged correctly for error codes set by Fiber (e.g. 404).

### Dependencies / Build

- Go **1.26** (with `GOEXPERIMENT=jsonv2` in the Docker build).
- `lestrrat-go/jwx` upgraded v3 → **v4**.
- `go-oidfed/lib` upgraded to 0.11.1.
- `badger/v4` 4.9.2 → 4.9.4, `fiber/v2` 2.52.13 → 2.52.14, `go-redis/v9` 9.20.1 → 9.21.0, plus `golang.org/x/crypto`, `gorm` dependency bumps.

### Migration

Run `lhmigrate config2db --only=trust_anchors,endpoints --update-config` to migrate trust anchors and endpoints to the database (use `--dry-run -v` to preview). Update any JTI environment variables manually. See `docs/migration/0.22.md` for full details.

---

## LightHouse 0.21.0

#### Features
- Added new KMS backend that stores private keys in the database
- Federation Endpoint can now support client authentication (with POST)


**Full Changelog**: https://github.com/go-oidfed/lighthouse/compare/v0.20.4...v0.21.0

## LightHouse 0.20.4

#### What's Changed
- Added support for TLS on admin api with separate port
- Fix the endpoints logging on the statistics
- fixed a problem on the admin API when re-adding a subordinate that was previously deleted.

## LightHouse 0.20.3

- Fixed problems with mysql db indices
- Fixed a bug with unmarshalling custom entity type metadata policies

## LightHouse 0.20.2

#### Overview

This release includes improvements to the admin API, database schema fixes, soft-delete handling enhancements, and extensive test coverage additions.

---

#### Enhancements

##### Admin API Improvements

- **Additional Claims Format**: Changed `additional_claims` response format from array of objects to simple key-value object for better usability
  - Before: `[{"claim": "name", "value": "org", "crit": false}]`
  - After: `{"name": "org"}`
  - Affected endpoints: All subordinate GET endpoints

- **Conflict Detection**: Added proper 409 Conflict responses for duplicate resource creation attempts
  - Subordinate creation now returns 409 when entity_id already exists
  - OpenAPI spec updated to document 409 responses

---

#### 🐛 Bug Fixes

##### JWKS Requirement for Pending Subordinates
**Issue**: Creating subordinates with status=pending could fail with foreign key constraint error when no JWKS was provided.

##### Soft-Delete Reactivation Issues
**Issue**: Re-creating deleted resources after soft-delete caused nil pointer dereferences or unexpected behavior across multiple entity types.

**Affected Resources**:
- Subordinates
- Trust Mark Types
- Trust Mark Owners
- Trust Mark Issuers
- Trust Mark Specs
- Authority Hints
- Entity Configuration Additional Claims
- Published Trust Marks

#### 📊 Test Coverage Improvements

* Extended test coverage for admin api endpoints

---

#### 📝 API Changes

##### OpenAPI Specification Updates

###### Added Response Codes
- `409 Conflict` for POST `/api/v1/admin/subordinates`
  - Triggered when entity_id already exists
  - Response: `{"error": "invalid_request", "error_description": "subordinate with entity_id X already exists"}`

###### Schema Changes
- `AdditionalClaims`: Changed from array to object type
  ```yaml
  # Before
  type: array
  items:
    $ref: '#/components/schemas/AdditionalClaim'
  
  # After
  type: object
  additionalProperties: true
  example:
    organization_name: Example Organization
    homepage_uri: https://example.org
  ```

##### Backwards Compatibility

⚠️ **Breaking Change**: The `additional_claims` field format change may affect clients expecting array format.

**Migration Path**:
- Clients should update to expect object format: `{"claim_name": "value"}`
- Old array format will no longer be returned
- This aligns with OIDC Federation specification expectations

---


**Full Changelog**: https://github.com/go-oidfed/lighthouse/compare/v0.20.1...v0.20.2

## LightHouse 0.20.1

#### Bugfixes
* Fixed a bug in the admin api when PATCHing TrustMarkSpecs json fields.
* Fixed a bug where the `essential=true` metadata policy would not correctly produce a metadata policy error on array claims (e.g. `contacts`) when the claim was not provided.
#### Dependencies
* bump github.com/go-oidfed/lib from 0.10.4 to 0.10.9
* bump github.com/lestrrat-go/jwx/v3 from 3.1.0 to 3.1.1
* bump golang.org/x/crypto from 0.50.0 to 0.51.0
* bump github.com/go-oidfed/lib from 0.10.5 to 0.10.6


**Full Changelog**: https://github.com/go-oidfed/lighthouse/compare/v0.20.0...v0.20.1

## LightHouse 0.20.0

LightHouse 0.20.0 is a major release introducing a comprehensive Admin API, database-backed storage with GORM,
and a migration tool for upgrading from v0.8.x. It has breaking changes and major changes. Therefore, a prerelease was published 7 weeks ago. No major complaints where submitted since then.

#### Highlights        

- **Admin API**: Full management API for dynamic federation configuration
- **Database Storage**: GORM-based storage with SQLite, MySQL, and PostgreSQL support
- **Migration Tool**: `lhmigrate` CLI for seamless upgrades from v0.8.x
- **Trust Mark Management**: Issuance tracking, status endpoints, and revocation
- **Statistics System**: Collection and aggregation of usage metrics
- **Prefork Mode**: Improved performance with multi-process support (#36)

#### ⚠️ Breaking Changes

- Configuration file format has changed.
  - There are renamed and dropped options.
  - [**Migration needed!**](https://go-oidfed.github.io/lighthouse/migration/)

#### ✨ Features

##### Admin API

- User management and authentication
- Full CRUD for subordinate entities (metadata, JWKS, policies, constraints, additional claims)
- Subordinate status management and statement preview
- Trust mark type management with ownership and issuer aggregation
- Trust mark issuance management via API
- Entity configuration trust marks management
- Event logging and subordinate history API
- Key management and KMS integration
- Global metadata policy crit management
- Actor extraction for event recording (configurable via `ActorHeader` and `ActorSource`)
- ...

##### Trust Marks

- Issued trust marks tracking with status endpoint
- Trust mark revocation support
- Caching for issued trust marks (configurable `CacheTTL`)
- Enhanced trust marked entities listing with instance-level validation

##### Migration Tool (`lhmigrate`)

https://go-oidfed.github.io/lighthouse/migration/

- `all` subcommand for sequential migration of all steps
- Config transformation with `--update-config` for auto-cleanup
- Database-backed public key storage migration
- Trust marks migration
- Metadata policies migration (file-based with `MetadataPolicyFile`)
- Extra entity configuration claims migration
- Multiple database driver support (`--db-type`, `--db-dsn`, `--db-dir`)
- Included in Docker image

##### Server & Configuration

- Prefork mode support (closes #36)
- Environment variable support for configuration
- Cache invalidation middleware for entity configuration and subordinate statements

##### Storage

- Database-backed public key storage
- Transactional support for multi-backend operations
- Statistics storage and aggregation system

#### 🐛 Bug Fixes

- **Server**: ProxyHeader is now only set when TrustedProxies are configured, 
  fixing empty `c.IP()` returns for direct connections
- Introduced new bugs to fix in future releases.

#### 📚 Documentation

- Updated deployment guides (Caddy, Docker, PostgreSQL setup)
- Admin API documentation with configuration options
- Migration guide with detailed CLI examples and workflows
- Entity checkers and trust marks feature documentation
- CLI and deployment documentation

## LightHouse 0.8.4

Upgraded various dependencies

## LightHouse 0.8.3

#### What's Changed
- Fixed the expiration time of subordinate statements
- Add  a startup banner including logo and version
- Add support to disable cache (testing only!)
- Add support to set a maximum lifetime for cache entries.
- Bumped several dependencies

## LightHouse 0.8.2

#### What's Changed
* Bump github.com/redis/go-redis/v9 from 9.16.0 to 9.17.0 by @dependabot[bot] in https://github.com/go-oidfed/lighthouse/pull/35
* Bump lib to 0.8.4


**Full Changelog**: https://github.com/go-oidfed/lighthouse/compare/v0.8.1...v0.8.2

## LightHouse 0.8.1

- Hopefully fixed a bug that could lead to an invalid resolve response.
- Redis cache can now be configured with username and password, as well as db index.
- Updated the go-oidfed lib to 0.8.3, this includes:
  - Better logging
  - Fixed a bug in the TrustResolver that could prevent caching

## LightHouse 0.8.0

#### Features
- Add support for setting redis as cache
- Entity Collection Endpoint now supports limiting the allowed trust anchors
- Entity Collection Endpoint now supports periodic collection runs
- Entity Collection Endpoint now support pagination
- Resolve Endpoint now supports limiting the allowed trust anchors
- Resolve Endpoint now supports pre-resolving all entities

#### Others
- Added multi-platform docker builds

#### Dependencies
- Bump github.com/spf13/cobra from 1.9.1 to 1.10.1
- Bump github.com/lestrrat-go/jwx/v3 from 3.0.10 to 3.0.12
- Bump github.com/go-oidfed/lib from 0.7.1 to 0.8.1

## LightHouse 0.7.0

#### Endpoints
##### Entity Collection
- Added multi language support

#### Enhancements
- Docker container now stops gracefully
- Added support to log remote client IP instead of proxy IP if behind a proxy
- Added config option to disable automatic generation of signing keys
- Verify Entity Configuration signature on enrollment
- Added option to `lhcli` to pass the jwks of an entity that should be used to verify the Entity Configuration
- Removed error log messages when loading the config file.

#### Bug Fixes
- Fixed a bug in the badger storage backend, that for example did not allow to enroll entities

## LightHouse 0.6.0

#### Important Config Changes
- `signing.key_file` is no longer support. `signing.key_dir` must be used instead. To keep the existing signing key it must be renamed. See https://go-oidfed.github.io/lighthouse/config/signing/#key_file

#### What's Changed
- Added support for signing key rotation and historical keys endpoint
- Updated entity collection endpoint

## LightHouse 0.5.1

- Searches on more locations for `config.yaml`

## LightHouse 0.5.0

This is the first release of LightHouse. LightHouse has moved from the zachmann/go-oidfed example TA into its own repo.

#### Configuration Changes

Compared to the example TA the configuration format was reworked.

###### Bad News
I broke the config file format; you need to update your configuration file

###### Good News
I can help you with that. The attached python script eases transition. While I cannot guarantee that everything will be perfect, it should help a lot - and in most cases the script should do the work and you are good to go - hopefully.

Just download the attached script and run it on your old config file like this:
```shell
python migrate-config.py config.yaml new-config.yaml
```

For more information about the configuration, refer to the [documentation](https://go-oidfed.github.io/lighthouse/config/)

#### What is New
- Renamed `trust_mark_id` to `trust_mark_type` per draft 43
- You can now choose another signing algorithm than ES512
- You can add much more metadata to the entity configuration, e.g. the new UI related claims
- We have nice documentation:
