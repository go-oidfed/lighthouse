package storage

import (
	"sync"
	"time"

	"github.com/go-oidfed/lib/cache"
	"github.com/pkg/errors"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// JTICacheStorage implements model.JTIStorageBackend using the cache package
type JTICacheStorage struct{}

// NewJTICacheStorage creates a new cache-based JTI storage
func NewJTICacheStorage() *JTICacheStorage {
	return &JTICacheStorage{}
}

// jtiCacheKey generates a cache key for a JTI
func jtiCacheKey(jti string) string {
	return cache.Key("lh", "jti", jti)
}

// Exists checks if a JTI has been used
func (*JTICacheStorage) Exists(jti string) (bool, error) {
	key := jtiCacheKey(jti)
	var dummy bool
	found, err := cache.Get(key, &dummy)
	if err != nil {
		return false, errors.Wrap(err, "failed to check JTI in cache")
	}
	return found, nil
}

// Store marks a JTI as used with expiration
func (*JTICacheStorage) Store(jti string, expiresAt time.Time) error {
	key := jtiCacheKey(jti)
	ttl := time.Until(expiresAt)

	// If TTL is already expired or very short, don't store
	if ttl <= 0 {
		return nil
	}

	// Add a small buffer to ensure the JTI is stored slightly longer than the assertion validity
	// This prevents race conditions where the assertion expires but JTI is cleaned up first
	ttl = ttl + 1*time.Minute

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
func (*JTICacheStorage) StoreIfAbsent(jti string, expiresAt time.Time) (bool, error) {
	key := jtiCacheKey(jti)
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
	// Keep the JTI a minute longer than the assertion is valid, and that
	// minute also for one that is within the clock skew of its expiration.
	ttl := max(time.Until(expiresAt), 0) + time.Minute
	if err = cache.Set(key, true, ttl); err != nil {
		return false, errors.Wrap(err, "failed to store JTI in cache")
	}
	return true, nil
}

// Cleanup is a no-op for cache backend since expiration is automatic
func (*JTICacheStorage) Cleanup() error {
	return nil
}

// Ensure JTICacheStorage implements model.JTIStorageBackend
var _ model.JTIStorageBackend = (*JTICacheStorage)(nil)
