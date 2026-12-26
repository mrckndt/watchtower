package metrics

import (
	"errors"
	"sync"

	"github.com/mrckndt/watchtower/pkg/types"
	"github.com/prometheus/client_golang/prometheus"
)

var (
	defaultMetricsOnce sync.Once
	defaultMetricsMu   sync.Mutex
	defaultMetrics     *Metrics
	defaultMetricsErr  error
)

// Metric is the data points of a single scan
type Metric struct {
	Scanned int
	Updated int
	Failed  int
}

// Metrics is the handler processing all individual scan metrics
type Metrics struct {
	mu        sync.RWMutex
	closeOnce sync.Once
	wg        sync.WaitGroup
	closed    bool
	channel   chan *Metric
	done      chan struct{}
	scanned   prometheus.Gauge
	updated   prometheus.Gauge
	failed    prometheus.Gauge
	total     prometheus.Counter
	skipped   prometheus.Counter
}

// NewMetric returns a Metric with the counts taken from the appropriate types.Report fields
func NewMetric(report types.Report) *Metric {
	if report == nil {
		return &Metric{}
	}

	return &Metric{
		Scanned: len(report.Scanned()),
		// Note: This is for backwards compatibility. ideally, stale containers should be counted separately
		Updated: len(report.Updated()) + len(report.Stale()),
		Failed:  len(report.Failed()),
	}
}

// QueueIsEmpty checks whether any messages are enqueued in the channel
func (metrics *Metrics) QueueIsEmpty() bool {
	return len(metrics.channel) == 0
}

// Register registers metrics for an executed scan
func (metrics *Metrics) Register(metric *Metric) error {
	metrics.mu.RLock()
	defer metrics.mu.RUnlock()
	if metrics.closed {
		return errors.New("metrics handler is closed")
	}
	metrics.channel <- metric
	return nil
}

// Default creates a new metrics handler if none exists, otherwise returns the existing one
func Default() (*Metrics, error) {
	defaultMetricsOnce.Do(func() {
		metrics, err := newMetrics(prometheus.DefaultRegisterer)
		defaultMetricsMu.Lock()
		defaultMetrics = metrics
		defaultMetricsErr = err
		defaultMetricsMu.Unlock()
	})
	defaultMetricsMu.Lock()
	defer defaultMetricsMu.Unlock()
	return defaultMetrics, defaultMetricsErr
}

// CloseDefault stops the default metrics worker if it has been initialized.
func CloseDefault() {
	defaultMetricsMu.Lock()
	metrics := defaultMetrics
	defaultMetricsMu.Unlock()
	if metrics != nil {
		metrics.Close()
	}
}

func newMetrics(registerer prometheus.Registerer) (*Metrics, error) {
	scanned := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "watchtower_containers_scanned",
		Help: "Number of containers scanned for changes by watchtower during the last scan",
	})
	updated := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "watchtower_containers_updated",
		Help: "Number of containers updated by watchtower during the last scan",
	})
	failed := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "watchtower_containers_failed",
		Help: "Number of containers where update failed during the last scan",
	})
	total := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "watchtower_scans_total",
		Help: "Number of scans since the watchtower started",
	})
	skipped := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "watchtower_scans_skipped",
		Help: "Number of skipped scans since watchtower started",
	})

	collectors := []prometheus.Collector{scanned, updated, failed, total, skipped}
	registered := make([]prometheus.Collector, 0, len(collectors))
	for _, collector := range collectors {
		if err := registerer.Register(collector); err != nil {
			for _, previous := range registered {
				registerer.Unregister(previous)
			}
			return nil, err
		}
		registered = append(registered, collector)
	}

	metrics := &Metrics{
		channel: make(chan *Metric, 10),
		done:    make(chan struct{}),
		scanned: scanned,
		updated: updated,
		failed:  failed,
		total:   total,
		skipped: skipped,
	}
	metrics.wg.Go(func() {
		defer close(metrics.done)
		metrics.HandleUpdate(metrics.channel)
	})
	return metrics, nil
}

// RegisterScan fetches a metric handler and enqueues a metric
func RegisterScan(metric *Metric) error {
	metrics, err := Default()
	if err != nil {
		return err
	}
	return metrics.Register(metric)
}

// Close prevents further metric registration and waits for the handler goroutine to stop.
func (metrics *Metrics) Close() {
	if metrics == nil {
		return
	}
	metrics.closeOnce.Do(func() {
		metrics.mu.Lock()
		metrics.closed = true
		close(metrics.channel)
		metrics.mu.Unlock()
		metrics.wg.Wait()
	})
}

// HandleUpdate dequeues the metric channel and processes it
func (metrics *Metrics) HandleUpdate(channel <-chan *Metric) {
	for change := range channel {
		if change == nil {
			// Update was skipped and rescheduled
			metrics.total.Inc()
			metrics.skipped.Inc()
			metrics.scanned.Set(0)
			metrics.updated.Set(0)
			metrics.failed.Set(0)
			continue
		}
		// Update metrics with the new values
		metrics.total.Inc()
		metrics.scanned.Set(float64(change.Scanned))
		metrics.updated.Set(float64(change.Updated))
		metrics.failed.Set(float64(change.Failed))
	}
}
