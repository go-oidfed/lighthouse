package storage

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-oidfed/lib/cache"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJTICacheStorage_StoreIfAbsentIsAtomic(t *testing.T) {
	s := NewJTICacheStorage()
	jti := "jti-cache-store-if-absent-" + time.Now().String()
	var stored atomic.Int64
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			ok, err := s.StoreIfAbsent(jti, time.Now().Add(time.Minute))
			assert.NoError(t, err)
			if ok {
				stored.Add(1)
			}
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, stored.Load())
}

func TestJTIMemoryCacheStorage_IsIsolatedFromSharedCache(t *testing.T) {
	cache.SetMaxLifetime(time.Millisecond)
	t.Cleanup(func() { cache.SetMaxLifetime(0) })

	s := NewJTIMemoryCacheStorage(DefaultJTIMemoryCacheLifetime)
	ok, err := s.StoreIfAbsent("jti-memory-isolated", time.Now().Add(time.Minute))
	require.NoError(t, err)
	assert.True(t, ok)
	time.Sleep(20 * time.Millisecond)
	found, err := s.Exists("jti-memory-isolated")
	require.NoError(t, err)
	assert.True(t, found, "shared cache max_lifetime must not expire the dedicated JTI cache")
}

func TestJTIMemoryCacheStorage_StoreIfAbsentIsAtomic(t *testing.T) {
	s := NewJTIMemoryCacheStorage(DefaultJTIMemoryCacheLifetime)
	var stored atomic.Int64
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			ok, err := s.StoreIfAbsent("jti-memory-atomic", time.Now().Add(time.Minute))
			assert.NoError(t, err)
			if ok {
				stored.Add(1)
			}
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, stored.Load())
}

func TestJTIMemoryCacheStorage_EnforcesMaxLifetime(t *testing.T) {
	s := NewJTIMemoryCacheStorage(30 * time.Millisecond)
	ok, err := s.StoreIfAbsent("jti-memory-expiring", time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.True(t, ok)
	time.Sleep(60 * time.Millisecond)
	ok, err = s.StoreIfAbsent("jti-memory-expiring", time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.True(t, ok, "entry must expire at the configured lifetime")
}

func TestJTIDBStorage_StoreIfAbsent(t *testing.T) {
	st, err := NewStorage(Config{Driver: DriverSQLite, DataDir: t.TempDir()})
	require.NoError(t, err)
	s := NewJTIDBStorage(st.db)

	ok, err := s.StoreIfAbsent("jti-db", time.Now().Add(time.Minute))
	require.NoError(t, err)
	assert.True(t, ok, "first use")

	ok, err = s.StoreIfAbsent("jti-db", time.Now().Add(time.Minute))
	require.NoError(t, err)
	assert.False(t, ok, "second use")

	// Store keeps ignoring a JTI that is already stored.
	require.NoError(t, s.Store("jti-db", time.Now().Add(time.Minute)))
}
