package cmd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCronScheduleCompatibility(t *testing.T) {
	t.Run("accepts six-field schedules", func(t *testing.T) {
		scheduler := newCronScheduler()
		_, err := scheduler.AddFunc("0 0 4 * * *", func() {})
		require.NoError(t, err)

		entries := scheduler.Entries()
		require.Len(t, entries, 1)
		now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
		next := entries[0].Schedule.Next(now)
		require.Equal(t, time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC), next)
	})

	t.Run("accepts interval expressions", func(t *testing.T) {
		scheduler := newCronScheduler()
		_, err := scheduler.AddFunc("@every 10s", func() {})
		require.NoError(t, err)

		entries := scheduler.Entries()
		require.Len(t, entries, 1)
		now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
		next := entries[0].Schedule.Next(now)
		require.Equal(t, now.Add(10*time.Second), next)
	})

	t.Run("rejects invalid schedules", func(t *testing.T) {
		scheduler := newCronScheduler()
		_, err := scheduler.AddFunc("not a schedule", func() {})
		require.Error(t, err)
	})
}
