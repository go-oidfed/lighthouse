---
icon: material/api
---

# Admin API

The Admin API provides a comprehensive REST interface for managing your LightHouse federation entity at runtime. It enables programmatic control over entity configuration, subordinate management, trust mark issuance, key management, and more.

## Accessing the API

The Admin API is served at the base path `/api/v1/admin/` (optionally on a 
separate port) and can require HTTP Basic Authentication.

!!! info "Separate Port Configuration"
    The Admin API can be configured to run on a separate port from the main federation endpoints. 
    See [Admin API Configuration](../config/static/api.md) for details.

## Interactive API Documentation

LightHouse includes built-in interactive API documentation via Swagger UI. When the Admin API is enabled, 
you can access the full API reference at:

| Documentation      | Path                               |
|--------------------|------------------------------------|
| Main API           | `/api/v1/admin/docs`               |
| Users API          | `/api/v1/admin/docs/users`         |
| OpenAPI Spec       | `/api/v1/admin/openapi.yaml`       |
| Users OpenAPI Spec | `/api/v1/admin/openapi-users.yaml` |

The Swagger UI provides an interactive interface where you can explore all endpoints, view request/response 
schemas, and test API calls directly from your browser.

!!! tip "Quick Access"
    If your LightHouse instance is running at `https://federation.example.com`, access the API documentation at:
    
    - `https://federation.example.com/api/v1/admin/docs`

## Endpoint Categories

The Admin API is organized into the following functional areas:

### Keys

Manage the cryptographic keys used for signing federation statements and entity configurations.

- **JWKS Management** - View and manage the JSON Web Key Set published in your entity configuration
- **Public Key Operations** - Add, rotate, revoke, and delete signing keys
- **KMS Configuration** - Configure signing algorithm, RSA key length, and automatic key rotation settings

### Entity Configuration

Manage your federation entity's published configuration.

- **Metadata** - Update metadata for different entity types (federation_entity, openid_provider, etc.)
- **Authority Hints** - Manage the list of superior entities in your trust chain
- **Additional Claims** - Add custom claims to your entity configuration
- **Trust Marks** - Configure trust marks to be included in your entity configuration (external, self-issued, or directly provided)
- **Lifetime** - Configure the validity period of your entity configuration

### Subordinates

Full lifecycle management of subordinate entities in your federation.

- **Registration** - Add new subordinate entities
- **Status Management** - Approve, suspend, or remove subordinates
- **JWKS** - Manage subordinate signing keys
- **JWKS Refreshing** - Enable periodic JWKS refresh per subordinate (`enable_jwks_update`, `jwks_poll_interval`); see [Subordinate JWKS Refreshing](subordinate_jwks_refresh.md)
- **Metadata** - Configure subordinate-specific metadata
- **Metadata Policies** - Define policies that apply to subordinate metadata
- **Constraints** - Set constraints on subordinate trust chains
- **Additional Claims** - Add custom claims to subordinate statements
- **Statement Preview** - Preview the subordinate statement that would be issued
- **Event History** - View the history of changes for a subordinate

### Federation Trust Marks

Configure trust mark issuance for your federation.

- **Trust Mark Types** - Define the types of trust marks your entity can issue
- **Owners & Issuers** - Configure trust mark delegation (owners and authorized issuers)
- **Issuance Specifications** - Define issuance parameters for each trust mark type
- **Subjects** - Manage which entities are entitled to receive specific trust marks

### Trust Anchors

Manage the [Trust Anchor Repository](trust_anchors.md) — the single source of
truth for all trust anchors and their JWKS.

- **CRUD** - Create, read, update, and delete trust anchors
- **JWKS Refreshing** - Enable or disable automatic JWKS refreshing per trust anchor
- **Polling Interval** - Configure how often each trust anchor's entity configuration is polled for key changes

Endpoints:

| Operation | Method | Path |
|-----------|--------|------|
| List all trust anchors | `GET` | `/api/v1/admin/trust-anchors` |
| Get a trust anchor | `GET` | `/api/v1/admin/trust-anchors/{entityID}` |
| Create a trust anchor | `POST` | `/api/v1/admin/trust-anchors` |
| Update a trust anchor | `PUT` | `/api/v1/admin/trust-anchors/{entityID}` |
| Delete a trust anchor | `DELETE` | `/api/v1/admin/trust-anchors/{entityID}` |

### Federation Endpoints

Manage federation endpoint paths, URLs, authentication, and type-specific
configuration at runtime. See [Endpoints](endpoints.md) for details.

- **CRUD** - Create, read, update, and delete federation endpoints by type
- **Authentication** - Enable/disable `private_key_jwt` auth and assign trust anchors
- **Type-Specific Config** - Configure resolve settings, entity collection, enroll checkers, etc.
- **Dynamic Reload** - Changes take effect immediately without restart

Endpoints:

| Operation | Method | Path |
|-----------|--------|------|
| List all endpoints | `GET` | `/api/v1/admin/federation-endpoints` |
| Get an endpoint by type | `GET` | `/api/v1/admin/federation-endpoints/{type}` |
| Create an endpoint | `POST` | `/api/v1/admin/federation-endpoints` |
| Update an endpoint | `PUT` | `/api/v1/admin/federation-endpoints/{type}` |
| Delete an endpoint | `DELETE` | `/api/v1/admin/federation-endpoints/{type}` |
| Set auth trust anchors | `PUT` | `/api/v1/admin/federation-endpoints/{type}/auth-trust-anchors` |

### Users

Manage admin users for API access. This functionality is available at a separate Swagger UI endpoint (`/api/v1/admin/docs/users`) when user management is enabled.

- **User CRUD** - Create, read, update, and delete admin users
- **Password Management** - Set and update user passwords
- **Privileges** - Assign per-feature access (`privileges`) to a user; see
  [Privileges](#privileges-v2)

!!! info "Authentication Behavior"
    The whole Admin API has the following authentication behavior for initial setup:
    
    - **No users exist**: The API does not require authentication, allowing you to create the first admin user
    - **At least one user exists**: All API requests require HTTP Basic Authentication with valid credentials

The v2 Admin API (`/api/admin/v2`) additionally accepts bearer tokens and
enforces per-feature privileges — see below.

## Authentication (v2)

The v2 Admin API (`/api/admin/v2`) authenticates requests with **HTTP Basic
or a bearer token** (session or service). v1 accepts HTTP Basic only.

### Session tokens

`POST /api/admin/v2/login` with Basic credentials (an admin user) returns a
**session bearer token** for later requests. It has a fixed lifetime
(`api.admin.session_ttl`, default `8h`) and is revoked by
`POST /api/admin/v2/logout`. A session token is tied to its user: it stops
working immediately when that user is disabled or deleted.

### Service tokens

`POST /api/admin/v2/tokens` creates a **service token** for automation. Its
lifetime is set at creation (`expires_at`, may be omitted for unlimited), and
the raw value is returned only once. Service tokens are independent of users.

### Actor and principal

Every mutating request is recorded in the admin audit log
(`GET /api/admin/v2/auditlog`) with:

- **`actor`** — the name the action is attributed to (see below).
- **`principal`** — the *credential* that authenticated: the user's username,
  or the service token's `name`. The principal is always recorded, so the
  audit trail always shows *which credential spoke* even when the actor was
  overridden.

### Actor override (`X-Actor`)

For a service token created with `allow_actor_override: true`, a request may
set `X-Actor: <name>` to replace the token's actor. This is the delegation
case where the operator directory lives in the calling service, not in
LightHouse (e.g. a console holds one service token and attributes each call to
one of its own users). The name is recorded **as-is, unvalidated** — LightHouse
does not verify it — and the audit entry still records the token as
`principal`. Without the header the token's own `actor` is used; session
tokens and tokens without the flag ignore `X-Actor`. Minting a token with the
flag requires the `tokens:rw` privilege.

## Privileges (v2)

Each gated route group requires a privilege with an access mode:
`ro` (read; GET/HEAD) or `rw` (read + write; mutating methods). A principal
with **no explicit grants is a full admin** (legacy behavior). Service tokens
carry their own grants (set at creation, requires `tokens:rw`); session tokens
and Basic users inherit their user's `users.privileges` (set via `users:rw`).

| privilege | routes | implies |
|---|---|---|
| `users` | `/users` | — |
| `keys` | `/keys`, `/entity-configuration/jwks` | — |
| `kms` | `/kms…` | `keys` |
| `subordinates` | `/subordinates…` | — |
| `enroll_check` | `/subordinates/{id}/enroll-check` | `subordinates` |
| `trust_marks` | `/trust-marks…` | — |
| `trust_anchors` | `/trust-anchors` | — |
| `federation_endpoints` | `/federation-endpoints` | — |
| `auditlog` | `/auditlog` | — |
| `tokens` | `/tokens` | — |
| `stats` | `/stats` (read-only analytics) | — |

`implies` means a grant of the broader privilege also satisfies the narrower
group's checks (e.g. `kms:rw` allows `/keys` writes).

## Capability reporting (`GET /info`)

`GET /api/admin/v2/info` reports the software/API version, the state of every
**feature** (`features` map: `supported` / `disabled` / absent = unsupported),
and — for authenticated requests — the caller's effective **`privileges`
object** (the highest mode each gated group grants, absent for anonymous
requests). Clients use this to negotiate UI affordances rather than probing
endpoints.


## Security Considerations

!!! warning "Production Deployments"
    
    When deploying the Admin API in production:
    
    - **Use HTTPS** - Always serve the Admin API over TLS to protect credentials and data in transit
    - **Network Isolation** - Consider running the Admin API on a separate port accessible only from trusted networks
    - **Strong Credentials** - Use strong, unique passwords for admin users
    - **Firewall Rules** - Restrict access to the Admin API endpoints using firewall rules

For configuration options including separate port binding and password hashing settings, see 
[Admin API Configuration](../config/static/api.md).
