package storage

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/go-oidfed/lib/jwx/keymanagement/public"
	"github.com/pkg/errors"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// DriverType represents the type of database driver
type DriverType string

const (
	// DriverSQLite is the SQLite driver
	DriverSQLite DriverType = "sqlite"
	// DriverMySQL is the MySQL driver
	DriverMySQL DriverType = "mysql"
	// DriverPostgres is the PostgreSQL driver
	DriverPostgres DriverType = "postgres"
)

var SupportedDrivers = []DriverType{
	DriverSQLite,
	DriverMySQL,
	DriverPostgres,
}

// ParseDriverType parses a string to a DriverType.
// Returns an error if the string doesn't match a supported driver.
func ParseDriverType(s string) (DriverType, error) {
	switch DriverType(s) {
	case DriverSQLite:
		return DriverSQLite, nil
	case DriverMySQL:
		return DriverMySQL, nil
	case DriverPostgres:
		return DriverPostgres, nil
	default:
		return "", fmt.Errorf("unsupported database driver: %s (supported: sqlite, mysql, postgres)", s)
	}
}

// DSN creates and returns a dsn connection string for the passed DriverType and DSNConf
func DSN(driver DriverType, conf DSNConf) (string, error) {
	switch driver {
	case DriverSQLite:
		return "", errors.Errorf("driver %s does not use dsn", driver)
	case DriverMySQL:
		if conf.Port == 0 {
			conf.Port = 3306
		}
		return fmt.Sprintf(
			"%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True", conf.User, conf.Password, conf.Host, conf.Port,
			conf.DB,
		), nil
	case DriverPostgres:
		if conf.Port == 0 {
			conf.Port = 9920
		}
		return fmt.Sprintf(
			"host=%s user=%s password=%s dbname=%s port=%d",
			conf.Host, conf.User, conf.Password, conf.DB, conf.Port,
		), nil
	default:
		return "", errors.Errorf("unsupported driver '%s'", driver)
	}
}

// DSNConf provides configuration options for database connection strings.
// It contains common connection parameters used across different database drivers
// including MySQL and PostgreSQL. When used with the DSN function, this struct
// helps generate proper connection strings based on the selected driver type.
//
// Environment variables (with prefix LH_STORAGE_):
//   - LH_STORAGE_USER: Database username
//   - LH_STORAGE_PASSWORD: Database password
//   - LH_STORAGE_HOST: Database host
//   - LH_STORAGE_PORT: Database port
//   - LH_STORAGE_DB: Database name
type DSNConf struct {
	// User is the database username.
	// Env: LH_STORAGE_USER
	User string `yaml:"user" envconfig:"USER"`
	// Password is the database password.
	// Env: LH_STORAGE_PASSWORD
	Password string `yaml:"password" envconfig:"PASSWORD"`
	// Host is the database host.
	// Env: LH_STORAGE_HOST
	Host string `yaml:"host" envconfig:"HOST"`
	// Port is the database port.
	// Env: LH_STORAGE_PORT
	Port int `yaml:"port" envconfig:"PORT"`
	// DB is the database name.
	// Env: LH_STORAGE_DB
	DB string `yaml:"db" envconfig:"DB"`
}

// Config represents the database configuration
type Config struct {
	// Driver is the database driver type
	Driver DriverType `yaml:"driver"`
	// DSN is the data source name (connection string)
	// For SQLite, this is the database file path
	// For MySQL, this is the connection string: user:pass@tcp(127.0.0.1:3306)/dbname?charset=utf8mb4&parseTime=True&loc=Local
	// For PostgreSQL, this is the connection string: host=localhost user=gorm password=gorm dbname=gorm port=9920 sslmode=disable TimeZone=Asia/Shanghai
	DSN string `yaml:"dsn"`
	// DataDir is the directory where database files are stored (for SQLite)
	DataDir string `yaml:"data_dir"`
	// Debug enables debug logging
	Debug bool `yaml:"debug"`
	// UsersHash defines parameters for hashing admin user passwords
	UsersHash Argon2idParams
	// JTIStorageType controls the storage type for JTI storage
	JTIStorageType JTIStorageType
}

// Argon2idParams configures Argon2id hashing parameters.
//
// Environment variables (with prefix LH_API_ADMIN_PASSWORD_HASHING_):
//   - LH_API_ADMIN_PASSWORD_HASHING_TIME: Argon2id time parameter
//   - LH_API_ADMIN_PASSWORD_HASHING_MEMORY_KIB: Argon2id memory in KiB
//   - LH_API_ADMIN_PASSWORD_HASHING_PARALLELISM: Argon2id parallelism
//   - LH_API_ADMIN_PASSWORD_HASHING_KEY_LEN: Argon2id key length
//   - LH_API_ADMIN_PASSWORD_HASHING_SALT_LEN: Argon2id salt length
type Argon2idParams struct {
	// Time is the Argon2id time parameter.
	// Env: LH_API_ADMIN_PASSWORD_HASHING_TIME
	Time uint32 `envconfig:"TIME"`
	// MemoryKiB is the Argon2id memory in KiB.
	// Env: LH_API_ADMIN_PASSWORD_HASHING_MEMORY_KIB
	MemoryKiB uint32 `envconfig:"MEMORY_KIB"`
	// Parallelism is the Argon2id parallelism.
	// Env: LH_API_ADMIN_PASSWORD_HASHING_PARALLELISM
	Parallelism uint8 `envconfig:"PARALLELISM"`
	// KeyLen is the Argon2id key length.
	// Env: LH_API_ADMIN_PASSWORD_HASHING_KEY_LEN
	KeyLen uint32 `envconfig:"KEY_LEN"`
	// SaltLen is the Argon2id salt length.
	// Env: LH_API_ADMIN_PASSWORD_HASHING_SALT_LEN
	SaltLen uint32 `envconfig:"SALT_LEN"`
}

// Connect establishes a connection to the database based on the configuration
func Connect(cfg Config) (*gorm.DB, error) {
	var dialector gorm.Dialector

	switch cfg.Driver {
	case DriverSQLite:
		// If DSN is not provided, use the default database file in DataDir
		dsn := cfg.DSN
		if dsn == "" {
			dsn = filepath.Join(cfg.DataDir, "lighthouse.db")
		}
		// Enable foreign key enforcement (PRAGMA foreign_keys = ON) on every
		// connection in the pool via the DSN. This is required for ON DELETE
		// CASCADE and other FK constraint behavior to work on SQLite.
		dsn = withSQLiteForeignKeyPragma(dsn)
		dialector = sqlite.Open(dsn)
	case DriverMySQL:
		dialector = mysql.Open(cfg.DSN)
	case DriverPostgres:
		dialector = postgres.Open(cfg.DSN)
	default:
		return nil, fmt.Errorf("unsupported database driver: %s", cfg.Driver)
	}

	logMode := logger.Silent
	if cfg.Debug {
		logMode = logger.Info
	}

	return gorm.Open(
		dialector, &gorm.Config{
			Logger:                 logger.Default.LogMode(logMode),
			SkipDefaultTransaction: true,
		},
	)
}

// withSQLiteForeignKeyPragma appends _foreign_keys=on to the SQLite DSN so
// that foreign key enforcement (including ON DELETE CASCADE) is active on
// every connection in the pool. Existing query parameters are preserved.
func withSQLiteForeignKeyPragma(dsn string) string {
	const param = "_foreign_keys=on"
	if strings.Contains(dsn, "_foreign_keys=") {
		return dsn
	}
	if strings.Contains(dsn, "?") {
		return dsn + "&" + param
	}
	return dsn + "?" + param
}

// LoadStorageBackends initializes a warehouse and returns grouped backends.
func LoadStorageBackends(cfg Config) (model.Backends, error) {
	warehouse, err := NewStorage(cfg)
	if err != nil {
		return model.Backends{}, err
	}
	return warehouse.Backends(cfg.JTIStorageType)
}

// Backends returns all storage backends with transaction support.
func (s *Storage) Backends(jtiType JTIStorageType) (model.Backends, error) {
	return s.backendsWithDB(s.db, true, jtiType)
}

// backendsWithDB creates Backends using the provided gorm.DB.
// If withTransaction is true, the Transaction field is populated to enable
// wrapping multiple operations in a single database transaction.
func (s *Storage) backendsWithDB(db *gorm.DB, withTransaction bool, jtiType JTIStorageType) (model.Backends, error) {
	jti, err := NewJTIStorage(jtiType, db)
	if err != nil {
		return model.Backends{}, err
	}
	backends := model.Backends{
		DB:                  db,
		Subordinates:        &SubordinateStorage{db: db},
		SubordinateEvents:   NewSubordinateEventsStorage(db),
		AuditLog:            NewAuditLogStorage(db),
		TrustMarks:          &TrustMarkedEntitiesStorage{db: db},
		TrustMarkSpecs:      &TrustMarkSpecStorage{db: db},
		TrustMarkInstances:  NewIssuedTrustMarkInstanceStorage(db),
		AuthorityHints:      &AuthorityHintsStorage{db: db},
		TrustMarkTypes:      &TrustMarkTypesStorage{db: db},
		TrustMarkOwners:     &TrustMarkOwnersStorage{db: db},
		TrustMarkIssuers:    &TrustMarkIssuersStorage{db: db},
		AdditionalClaims:    &AdditionalClaimsStorage{db: db},
		PublishedTrustMarks: &PublishedTrustMarksStorage{db: db},
		TrustAnchors:        NewTrustAnchorStorage(db),
		FederationEndpoints: NewFederationEndpointStorage(db),
		KV:                  &KeyValueStorage{db: db},
		Users: &UsersStorage{
			db:     db,
			params: s.userParams,
		},
		Tokens: &TokenStorage{db: db},
		PKStorages: func(typeID string) public.PublicKeyStorage {
			return NewDBPublicKeyStorage(db, typeID)
		},
		Stats: NewStatsStorage(db),
		JTI:   jti,
	}

	if withTransaction {
		backends.Transaction = func(fn model.TransactionFunc) error {
			return s.db.Transaction(
				func(tx *gorm.DB) error {
					// Create backends that operate within the transaction
					// withTransaction=false to prevent nested transactions
					txBackends, _ := s.backendsWithDB(tx, false, jtiType)
					return fn(&txBackends)
				},
			)
		}
	}

	return backends, nil
}
