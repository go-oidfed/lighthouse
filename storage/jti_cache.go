package storage

import (
	"sync"
	"time"

	"github.com/TwiN/gocache/v2"
	"github.com/go-oidfed/lib/cache"
	"github.com/pkg/errors"
	"github.com/rs/zerolog/log"

	"github.com/go-oidfed/lighthouse/storage/model"
)

const (
	jtiExpiryBuffer = time.Minute

	// DefaultJTIMemoryCacheLifetime is the retention required for a used JTI:
	// the maximum client assertion lifetime plus the expiry buffer that
	// covers clock skew around the assertion's expiration.
	DefaultJTIMemoryCacheLifetime = model.MaxClientAssertionLifetime + jtiExpiryBuffer
)

// JTICacheStorage implements model.JTIStorageBackend using the cache package
type JTICacheStorage struct {
	memory *jtiMemoryCache
}

// NewJTICacheStorage creates a new cache-based JTI storage
func NewJTICacheStorage() *JTICacheStorage {
	return &JTICacheStorage{}
}

// NewJTIMemoryCacheStorage creates a cache-based JTI storage backed by its own
// in-memory cache instead of the process-wide cache. Entries are capped at
// maxLifetime; zero uses DefaultJTIMemoryCacheLifetime.
func NewJTIMemoryCacheStorage(maxLifetime time.Duration) *JTICacheStorage {
	if maxLifetime <= 0 {
		maxLifetime = DefaultJTIMemoryCacheLifetime
	}
	return &JTICacheStorage{
		memory: newJTIMemoryCache(maxLifetime),
	}
}

// jtiCacheKey generates a cache key for a JTI
func jtiCacheKey(jti string) string {
	return cache.Key("lh", "jti", jti)
}

// Exists checks if a JTI has been used
func (s *JTICacheStorage) Exists(jti string) (bool, error) {
	key := jtiCacheKey(jti)
	if s.memory != nil {
		return s.memory.exists(key), nil
	}
	var dummy bool
	found, err := cache.Get(key, &dummy)
	if err != nil {
		return false, errors.Wrap(err, "failed to check JTI in cache")
	}
	return found, nil
}

// Store marks a JTI as used with expiration
func (s *JTICacheStorage) Store(jti string, expiresAt time.Time) error {
	ttl := time.Until(expiresAt)

	// If TTL is already expired or very short, don't store
	if ttl <= 0 {
		return nil
	}

	// Add a small buffer to ensure the JTI is stored slightly longer than the assertion validity
	// This prevents race conditions where the assertion expires but JTI is cleaned up first
	ttl += jtiExpiryBuffer

	key := jtiCacheKey(jti)
	if s.memory != nil {
		s.memory.set(key, ttl)
		return nil
	}
	if err := cache.Set(key, true, ttl); err != nil {
		return errors.Wrap(err, "failed to store JTI in cache")
	}
	return nil
}

// jtiStoreMu makes StoreIfAbsent's check and store atomic. The cache
// interface has no store-if-absent operation, so this only serializes
// requests within one process: several instances sharing one Redis cache are
// not serialized against each other (use the database JTI backend for that).
var jtiStoreMu sync.Mutex

// StoreIfAbsent marks a JTI as used with expiration if it is not marked yet
// and reports whether it did. It is atomic within this process.
func (s *JTICacheStorage) StoreIfAbsent(jti string, expiresAt time.Time) (bool, error) {
	key := jtiCacheKey(jti)
	// Keep the JTI a minute longer than the assertion is valid, and that
	// minute also for one that is within the clock skew of its expiration.
	ttl := max(time.Until(expiresAt), 0) + jtiExpiryBuffer
	if s.memory != nil {
		return s.memory.storeIfAbsent(key, ttl), nil
	}

	jtiStoreMu.Lock()
	defer jtiStoreMu.Unlock()
	var dummy bool
	found, err := cache.Get(key, &dummy)
	if err != nil {
		return false, errors.Wrap(err, "failed to check JTI in cache")
	}
	if found {
		return false, nil
	}
	if err = cache.Set(key, true, ttl); err != nil {
		return false, errors.Wrap(err, "failed to store JTI in cache")
	}
	return true, nil
}

// jtiMemoryCache is an in-memory JTI store that is not subject to the
// process-wide cache's max_lifetime or disabled mode.
type jtiMemoryCache struct {
	mu          sync.Mutex
	c           *gocache.Cache
	maxLifetime time.Duration
}

func newJTIMemoryCache(maxLifetime time.Duration) *jtiMemoryCache {
	c := gocache.NewCache().WithMaxSize(gocache.NoMaxSize).WithDefaultTTL(maxLifetime)
	if err := c.StartJanitor(); err != nil {
		log.Warn().Err(err).Msg("failed to start JTI memory cache janitor")
	}
	return &jtiMemoryCache{c: c, maxLifetime: maxLifetime}
}

func (m *jtiMemoryCache) exists(key string) bool {
	_, found := m.c.Get(key)
	return found
}

func (m *jtiMemoryCache) set(key string, ttl time.Duration) {
	m.c.SetWithTTL(key, true, m.clamp(ttl))
}

func (m *jtiMemoryCache) storeIfAbsent(key string, ttl time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, found := m.c.Get(key); found {
		return false
	}
	m.c.SetWithTTL(key, true, m.clamp(ttl))
	return true
}

func (m *jtiMemoryCache) clamp(ttl time.Duration) time.Duration {
	if m.maxLifetime > 0 && ttl > m.maxLifetime {
		return m.maxLifetime
	}
	return ttl
}

// Cleanup is a no-op for cache backend since expiration is automatic
func (*JTICacheStorage) Cleanup() error {
	return nil
}

// Ensure JTICacheStorage implements model.JTIStorageBackend
var _ model.JTIStorageBackend = (*JTICacheStorage)(nil)
