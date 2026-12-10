package lighthouse

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lighthouse/storage/model"
)

func TestNewPeriodicEntityCollector(t *testing.T) {
	cfg := model.CollectionDBConfigJSON{
		AllowedTrustAnchors: []string{"https://ta.example"},
		IntervalSeconds:     60,
		ConcurrencyLimit:    4,
		PaginationLimit:     100,
	}
	stub := &oidfed.ProactiveResolver{}
	pec := newPeriodicEntityCollector(cfg, stub)

	require.Same(t, stub, pec.Handler)
	require.Equal(t, []string{"https://ta.example"}, pec.TrustAnchors)
	require.Equal(t, 60*time.Second, pec.Interval)
	require.Equal(t, 4, pec.Concurrency)
	require.Equal(t, 100, pec.PagingLimit)
	require.NotNil(t, pec.SortEntitiesComparisonFunc)
	require.Equal(t, -1, pec.SortEntitiesComparisonFunc(
		&oidfed.CollectedEntity{EntityID: "https://a.example"},
		&oidfed.CollectedEntity{EntityID: "https://b.example"},
	))
	sec, ok := pec.Collector.(*oidfed.SimpleEntityCollector)
	require.True(t, ok)
	require.False(t, sec.DisableSubordinateCollectionEndpoints)

	t.Run("DelegatedCollectionDisabled", func(t *testing.T) {
		cfg := cfg
		cfg.DisableDelegatedCollection = true
		pec := newPeriodicEntityCollector(cfg, nil)
		require.Nil(t, pec.Handler)
		sec, ok := pec.Collector.(*oidfed.SimpleEntityCollector)
		require.True(t, ok)
		require.True(t, sec.DisableSubordinateCollectionEndpoints)
	})

	t.Run("NoPaging", func(t *testing.T) {
		cfg := cfg
		cfg.PaginationLimit = 0
		pec := newPeriodicEntityCollector(cfg, nil)
		require.Nil(t, pec.SortEntitiesComparisonFunc)
		require.Zero(t, pec.PagingLimit)
	})

	t.Run("DisabledResolverKeepsHandlerNil", func(t *testing.T) {
		// Production shape: fed.proactiveResolver is a nil *ProactiveResolver
		// when proactive resolution is disabled. Such a typed nil must not
		// leak into the EntityObserver interface (it would pass the lib's
		// `Handler != nil` guard and panic in OnDiscoveredEntities).
		var disabled *oidfed.ProactiveResolver
		pec := newPeriodicEntityCollector(cfg, disabled)
		require.Nil(t, pec.Handler)
	})
}
