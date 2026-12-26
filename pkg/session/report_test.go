package session_test

import (
	"errors"
	"testing"

	"github.com/mrckndt/watchtower/internal/actions/mocks"
	"github.com/mrckndt/watchtower/pkg/session"
	tp "github.com/mrckndt/watchtower/pkg/types"
	"github.com/stretchr/testify/require"
)

func TestReportPreservesFailedAndSkippedStates(t *testing.T) {
	t.Run("failed container with unchanged image stays failed", func(t *testing.T) {
		progress := session.Progress{}
		c, _ := mocks.CreateContainerForProgress(0, 11, "fail%d")
		progress.AddScanned(c, c.SafeImageID())
		progress.UpdateFailed(map[tp.ContainerID]error{c.ID(): errors.New("update failed")})

		report := progress.Report()
		require.Len(t, report.Failed(), 1)
		require.Empty(t, report.Fresh())
		require.Equal(t, "Failed", report.Failed()[0].State())
	})

	t.Run("skipped container marked for update stays skipped", func(t *testing.T) {
		progress := session.Progress{}
		c, _ := mocks.CreateContainerForProgress(0, 41, "skip%d")
		progress.AddSkipped(c, errors.New("skipped"))
		progress.MarkForUpdate(c.ID())

		report := progress.Report()
		require.Len(t, report.Skipped(), 1)
		require.Empty(t, report.Updated())
		require.Empty(t, report.Fresh())
		require.Equal(t, "Skipped", report.Skipped()[0].State())
	})

	t.Run("failed container marked for update stays failed", func(t *testing.T) {
		progress := session.Progress{}
		c, newImage := mocks.CreateContainerForProgress(0, 21, "fail%d")
		progress.AddScanned(c, newImage)
		progress.UpdateFailed(map[tp.ContainerID]error{c.ID(): errors.New("update failed")})
		progress.MarkForUpdate(c.ID())

		report := progress.Report()
		require.Len(t, report.Failed(), 1)
		require.Empty(t, report.Updated())
		require.Equal(t, "Failed", report.Failed()[0].State())
	})

	t.Run("unchanged successful scan is fresh", func(t *testing.T) {
		progress := session.Progress{}
		c, _ := mocks.CreateContainerForProgress(0, 31, "frsh%d")
		progress.AddScanned(c, c.SafeImageID())

		report := progress.Report()
		require.Len(t, report.Fresh(), 1)
		require.Empty(t, report.Updated())
		require.Empty(t, report.Failed())
		require.Equal(t, "Fresh", report.Fresh()[0].State())
	})
}

func TestProgressUnknownContainerIDsDoNotPanic(t *testing.T) {
	progress := session.Progress{}
	require.NotPanics(t, func() {
		progress.MarkForUpdate("missing")
		progress.UpdateFailed(map[tp.ContainerID]error{"missing": errors.New("failed")})
	})
	report := progress.Report()
	require.Empty(t, report.All())
}
