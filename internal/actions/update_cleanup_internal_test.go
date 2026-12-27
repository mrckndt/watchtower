package actions

import (
	"testing"
	"time"

	"github.com/mrckndt/watchtower/internal/actions/mocks"
	"github.com/mrckndt/watchtower/pkg/container"
	tp "github.com/mrckndt/watchtower/pkg/types"
	"github.com/stretchr/testify/require"
)

func TestCleanupTrackerRecordHandlesMissingImageInfo(t *testing.T) {
	base := mocks.CreateMockContainer("id", "name", "image:latest", time.Now())
	withMissingImageInfo := container.NewContainer(base.ContainerInfo(), nil)
	withMissingImageInfo.SetStale(true)
	tracker := &cleanupTracker{imageIDs: map[tp.ImageID]bool{}}

	require.NotPanics(t, func() {
		tracker.record(withMissingImageInfo)
	})
	require.True(t, tracker.imageIDs[""])
}
