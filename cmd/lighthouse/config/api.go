package config

import (
	"time"

	"github.com/go-oidfed/lighthouse"
	"github.com/go-oidfed/lighthouse/storage"
)

// apiConf holds API-related configuration.
//
// Environment variables (with prefix LH_API_):
//   - LH_API_ADMIN_ENABLED: Enable admin API
//   - LH_API_ADMIN_USERS_ENABLED: Enable user management
//   - LH_API_ADMIN_PORT: Admin API port (0 = use main server)
//   - LH_API_ADMIN_PASSWORD_HASHING_TIME: Argon2id time parameter
//   - LH_API_ADMIN_PASSWORD_HASHING_MEMORY_KIB: Argon2id memory in KiB
//   - LH_API_ADMIN_PASSWORD_HASHING_PARALLELISM: Argon2id parallelism
//   - LH_API_ADMIN_PASSWORD_HASHING_KEY_LEN: Argon2id key length
//   - LH_API_ADMIN_PASSWORD_HASHING_SALT_LEN: Argon2id salt length
type apiConf struct {
	// Admin holds admin API configuration.
	// Env prefix: LH_API_ADMIN_
	Admin adminAPIConf `yaml:"admin" envconfig:"ADMIN"`
}

// adminAPIConf holds admin API configuration.
//
// Environment variables (with prefix LH_API_ADMIN_):
//   - LH_API_ADMIN_ENABLED: Enable admin API
//   - LH_API_ADMIN_VERSIONS: Admin API versions to mount (comma-separated: v1,v2)
//   - LH_API_ADMIN_USERS_ENABLED: Enable user management
//   - LH_API_ADMIN_PORT: Admin API port (0 = use main server)
//   - LH_API_ADMIN_PASSWORD_HASHING_*: Password hashing parameters
//   - LH_API_ADMIN_ACTOR_HEADER: HTTP header name for actor extraction
//   - LH_API_ADMIN_ACTOR_SOURCE: Preferred actor source ("basic_auth" or "header")
//   - LH_API_ADMIN_CORS_*: CORS configuration (see CORSConf)
//   - LH_API_ADMIN_TLS_ENABLED: Enable TLS for admin API
//   - LH_API_ADMIN_TLS_CERT: Path to TLS certificate for admin API
//   - LH_API_ADMIN_TLS_KEY: Path to TLS private key for admin API
type adminAPIConf struct {
	// Enabled enables the admin API.
	// Env: LH_API_ADMIN_ENABLED
	Enabled bool `yaml:"enabled" envconfig:"ENABLED"`
	// Versions lists which admin API versions are mounted: any subset of "v1"
	// and "v2"; empty (default) mounts both. v1 keeps the legacy subordinate
	// event history; v2 uses the admin audit log and GET /info.
	// Env: LH_API_ADMIN_VERSIONS (comma-separated)
	Versions []string `yaml:"versions" envconfig:"ADMIN_VERSIONS"`
	// UsersEnabled enables user management.
	// Env: LH_API_ADMIN_USERS_ENABLED
	UsersEnabled bool `yaml:"users_enabled" envconfig:"USERS_ENABLED"`
	// Port is the admin API port (0 = use main server).
	// Env: LH_API_ADMIN_PORT
	Port int `yaml:"port" envconfig:"PORT"`
	// Argon2idParams holds password hashing parameters.
	// Env prefix: LH_API_ADMIN_PASSWORD_HASHING_
	Argon2idParams storage.Argon2idParams `yaml:"password_hashing" envconfig:"PASSWORD_HASHING"`
	// ActorHeader is the HTTP header name to extract the actor from.
	// Env: LH_API_ADMIN_ACTOR_HEADER
	ActorHeader string `yaml:"actor_header" envconfig:"ACTOR_HEADER"`
	// ActorSource is the preferred source for actor extraction.
	// Valid values: "basic_auth" (default), "header".
	// The system tries the preferred source first, then falls back to the other.
	// Env: LH_API_ADMIN_ACTOR_SOURCE
	ActorSource string `yaml:"actor_source" envconfig:"ACTOR_SOURCE"`
	// CORS holds CORS configuration for the admin API.
	// Env prefix: LH_API_ADMIN_CORS_
	CORS lighthouse.CORSConf `yaml:"cors" envconfig:"CORS"`
	// TLS holds TLS configuration for the admin API.
	// When enabled with a custom port, the admin API will serve HTTPS instead of HTTP.
	// Env prefix: LH_API_ADMIN_TLS_
	TLS lighthouse.TLSConf `yaml:"tls" envconfig:"TLS"`
	// SessionTTL is the lifetime of a session token issued by POST /login to
	// the v2 admin API. Zero means the default (8 hours).
	// Env: LH_API_ADMIN_SESSION_TTL
	SessionTTL time.Duration `yaml:"session_ttl" envconfig:"SESSION_TTL"`
}

var defaultAPIConf = apiConf{
	Admin: adminAPIConf{
		Enabled:      true,
		UsersEnabled: true,
		Versions:     []string{"v1", "v2"},
		Port:         0, // 0 means use main server
		Argon2idParams: storage.Argon2idParams{
			Time:        1,
			MemoryKiB:   64 * 1024,
			Parallelism: 4,
			KeyLen:      64,
			SaltLen:     32,
		},
		ActorHeader: "X-Actor",
		ActorSource: "basic_auth",
		CORS: lighthouse.CORSConf{
			Enabled:          false,
			AllowOrigins:     "*",
			AllowMethods:     "GET,POST,HEAD,PUT,DELETE,PATCH,OPTIONS",
			AllowHeaders:     "Origin,Content-Type,Accept,Authorization",
			AllowCredentials: true,
			MaxAge:           3600,
		},
		TLS: lighthouse.TLSConf{
			Enabled:      false,
			RedirectHTTP: false,
			Cert:         "",
			Key:          "",
		},
		SessionTTL: 8 * time.Hour,
	},
}
