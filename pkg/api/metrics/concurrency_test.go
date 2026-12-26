package metrics_test

import (
	"errors"
	"sync"
	"testing"

	metricsAPI "github.com/mrckndt/watchtower/pkg/api/metrics"
	"github.com/mrckndt/watchtower/pkg/metrics"
	"github.com/stretchr/testify/require"
)

func TestConcurrentMetricsInitializationAndRegistration(t *testing.T) {
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers*3)

	for range workers {
		wg.Add(3)
		go func() {
			defer wg.Done()
			_, err := metrics.Default()
			errs <- err
		}()
		go func() {
			defer wg.Done()
			errs <- metrics.RegisterScan(&metrics.Metric{Scanned: 1})
		}()
		go func() {
			defer wg.Done()
			handler, err := metricsAPI.New()
			if err == nil && handler == nil {
				err = errors.New("metrics API returned nil handler")
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}
