package storage

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
