package metrics

import (
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewMetricNilReport(t *testing.T) {
	metric := NewMetric(nil)
	require.NotNil(t, metric)
	assert.Zero(t, metric.Scanned)
	assert.Zero(t, metric.Updated)
	assert.Zero(t, metric.Failed)
}

func TestMetricsCloseStopsAndWaitsForWorker(t *testing.T) {
	m, err := newMetrics(prometheus.NewRegistry())
	require.NoError(t, err)
	require.NoError(t, m.Register(&Metric{Scanned: 1}))

	m.Close()
	select {
	case <-m.done:
	case <-time.After(time.Second):
		t.Fatal("metrics worker did not stop on Close")
	}
	require.Error(t, m.Register(&Metric{}))
	m.Close()
}

func TestMetricsDuplicateRegistrationReturnsError(t *testing.T) {
	registry := prometheus.NewRegistry()
	first, err := newMetrics(registry)
	require.NoError(t, err)
	defer first.Close()

	second, err := newMetrics(registry)
	require.Error(t, err)
	require.Nil(t, second)
}

func TestDefaultIsRaceFree(t *testing.T) {
	const workers = 16
	results := make([]*Metrics, workers)
	errs := make([]error, workers)

	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			results[index], errs[index] = Default()
		}(i)
	}
	wg.Wait()

	for i := range workers {
		require.NoError(t, errs[i])
		require.NotNil(t, results[i])
		require.Same(t, results[0], results[i])
	}

	// Closing the default handler is safe and idempotent.
	CloseDefault()
	CloseDefault()
}

func TestMetricsConcurrentRegisterAndClose(t *testing.T) {
	m, err := newMetrics(prometheus.NewRegistry())
	require.NoError(t, err)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_ = m.Register(&Metric{Scanned: 1})
		})
	}
	wg.Go(func() {
		m.Close()
	})
	wg.Wait()
	m.Close()
}
