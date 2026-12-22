package metrics

import (
	"testing"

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
