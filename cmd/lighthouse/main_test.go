package main

import (
	"testing"
	"time"

	"github.com/go-oidfed/lib/cache"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zachmann/go-utils/duration"

	"github.com/go-oidfed/lighthouse/cmd/lighthouse/config"
	"github.com/go-oidfed/lighthouse/storage"
)

func TestDedicatedJTICacheRequired(t *testing.T) {
	tests := []struct {
		name    string
		backend storage.JTIStorageType
		caching *config.CachingConf
		want    bool
	}{
		{
			name:    "cache backend default",
			backend: storage.JTIStorageCache,
			caching: &config.CachingConf{},
			want:    false,
		},
		{
			name:    "cache backend disabled",
			backend: storage.JTIStorageCache,
			caching: &config.CachingConf{Disabled: true},
			want:    true,
		},
		{
			name:    "cache backend max lifetime below JTI retention",
			backend: storage.JTIStorageCache,
			caching: &config.CachingConf{MaxLifetime: duration.DurationOption(5 * time.Minute)},
			want:    true,
		},
		{
			name:    "cache backend max lifetime equal to JTI retention",
			backend: storage.JTIStorageCache,
			caching: &config.CachingConf{MaxLifetime: duration.DurationOption(storage.DefaultJTIMemoryCacheLifetime)},
			want:    false,
		},
		{
			name:    "cache backend max lifetime above JTI retention",
			backend: storage.JTIStorageCache,
			caching: &config.CachingConf{MaxLifetime: duration.DurationOption(time.Hour)},
			want:    false,
		},
		{
			name:    "db backend ignores cache configuration",
			backend: storage.JTIStorageDB,
			caching: &config.CachingConf{Disabled: true, MaxLifetime: duration.DurationOption(time.Second)},
			want:    false,
		},
		{
			name:    "nil cache config",
			backend: storage.JTIStorageCache,
			caching: nil,
			want:    false,
		},
	}
	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				assert.Equal(t, tt.want, dedicatedJTICacheRequired(tt.backend, tt.caching))
			},
		)
	}
}

func TestInitStorage_UsesDedicatedJTICacheWhenSharedCacheUnfit(t *testing.T) {
	cache.SetMaxLifetime(time.Millisecond)
	t.Cleanup(func() { cache.SetMaxLifetime(0) })

	tests := map[string]*config.CachingConf{
		"max lifetime below JTI retention": {MaxLifetime: duration.DurationOption(5 * time.Minute)},
		"cache disabled":                   {Disabled: true},
	}
	for name, caching := range tests {
		t.Run(
			name, func(t *testing.T) {
				backs, err := initStorage(
					&config.StorageConf{
						Driver:  storage.DriverSQLite,
						DataDir: t.TempDir(),
						EndpointAuth: config.EndpointAuthConf{
							JTIBackend: storage.JTIStorageCache,
						},
					},
					caching,
					storage.Argon2idParams{},
				)
				require.NoError(t, err)

				ok, err := backs.JTI.StoreIfAbsent("jti-init-storage", time.Now().Add(time.Minute))
				require.NoError(t, err)
				assert.True(t, ok)
				time.Sleep(20 * time.Millisecond)
				found, err := backs.JTI.Exists("jti-init-storage")
				require.NoError(t, err)
				assert.True(t, found, "initStorage must replace the shared-cache JTI backend")
			},
		)
	}
}
