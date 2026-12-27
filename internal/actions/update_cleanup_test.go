package actions_test

import (
	"errors"
	"testing"
	"time"

	dockerContainer "github.com/moby/moby/api/types/container"
	"github.com/mrckndt/watchtower/internal/actions"
	"github.com/mrckndt/watchtower/internal/actions/mocks"
	"github.com/mrckndt/watchtower/pkg/container"
	tp "github.com/mrckndt/watchtower/pkg/types"
	"github.com/stretchr/testify/require"
)

type recordingClient struct {
	mocks.MockClient
	actions        []string
	stopFailures   map[string]error
	renameFailures map[string]error
}

func newRecordingClient(containers []tp.Container, staleness map[string]bool) *recordingClient {
	return &recordingClient{
		MockClient: mocks.CreateMockClient(&mocks.TestData{
			Containers: containers,
			Staleness:  staleness,
		}, false, false),
		stopFailures:   map[string]error{},
		renameFailures: map[string]error{},
	}
}

func (c *recordingClient) IsContainerStale(cont tp.Container, _ tp.UpdateParams) (bool, tp.ImageID, error) {
	stale, found := c.TestData.Staleness[cont.Name()]
	if !found {
		stale = true
	}
	if !stale {
		return false, cont.SafeImageID(), nil
	}
	return true, tp.ImageID("new-" + string(cont.ID())), nil
}

func (c *recordingClient) StopContainer(cont tp.Container, _ time.Duration) error {
	c.actions = append(c.actions, "stop:"+cont.Name())
	if err := c.stopFailures[cont.Name()]; err != nil {
		return err
	}
	return nil
}

func (c *recordingClient) StartContainer(cont tp.Container) (tp.ContainerID, error) {
	c.actions = append(c.actions, "start:"+cont.Name())
	return tp.ContainerID("new-" + string(cont.ID())), nil
}

func (c *recordingClient) RenameContainer(cont tp.Container, newName string) error {
	c.actions = append(c.actions, "rename:"+cont.Name()+":"+newName)
	return c.renameFailures[cont.Name()]
}

func (c *recordingClient) RemoveImageByID(id tp.ImageID) error {
	c.actions = append(c.actions, "remove:"+string(id))
	return nil
}

func TestUpdatePreservesCleanupOrdering(t *testing.T) {
	newContainers := func() []tp.Container {
		return []tp.Container{
			mocks.CreateMockContainer("a-id", "a", "shared:latest", time.Now()),
			mocks.CreateMockContainer("b-id", "b", "shared:latest", time.Now()),
		}
	}

	t.Run("rolling restart stops and restarts in reverse order", func(t *testing.T) {
		client := newRecordingClient(newContainers(), nil)
		report, err := actions.Update(client, tp.UpdateParams{RollingRestart: true, Cleanup: true})
		require.NoError(t, err)
		require.Empty(t, report.Failed())
		require.Equal(t, []string{
			"stop:b", "start:b",
			"stop:a", "start:a",
			"remove:shared:latest",
		}, client.actions)
	})

	t.Run("non-rolling update stops in reverse and starts in sorted order", func(t *testing.T) {
		client := newRecordingClient(newContainers(), nil)
		report, err := actions.Update(client, tp.UpdateParams{Cleanup: true})
		require.NoError(t, err)
		require.Empty(t, report.Failed())
		require.Equal(t, []string{
			"stop:b", "stop:a",
			"start:a", "start:b",
			"remove:shared:latest",
		}, client.actions)
	})

	t.Run("cleanup is gated by the cleanup option", func(t *testing.T) {
		client := newRecordingClient(newContainers(), nil)
		report, err := actions.Update(client, tp.UpdateParams{})
		require.NoError(t, err)
		require.Empty(t, report.Failed())
		require.Equal(t, []string{
			"stop:b", "stop:a",
			"start:a", "start:b",
		}, client.actions)
	})

	t.Run("containers whose stop failed are not restarted or cleaned up", func(t *testing.T) {
		containers := []tp.Container{
			mocks.CreateMockContainer("a-id", "a", "image-a:latest", time.Now()),
			mocks.CreateMockContainer("b-id", "b", "image-b:latest", time.Now()),
		}
		client := newRecordingClient(containers, nil)
		client.stopFailures["b"] = errors.New("stop failed")

		report, err := actions.Update(client, tp.UpdateParams{Cleanup: true})
		require.NoError(t, err)
		require.Len(t, report.Failed(), 1)
		require.Equal(t, []string{
			"stop:b", "stop:a",
			"start:a",
			"remove:image-a:latest",
		}, client.actions)
	})
}

func TestUpdateNoRestartDoesNotModifyContainers(t *testing.T) {
	containers := []tp.Container{
		mocks.CreateMockContainer("a-id", "a", "image-a:latest", time.Now()),
	}
	client := newRecordingClient(containers, nil)

	report, err := actions.Update(client, tp.UpdateParams{NoRestart: true, Cleanup: true})
	require.NoError(t, err)
	require.Empty(t, client.actions)
	require.Empty(t, report.Updated())
	require.Empty(t, report.Failed())
	require.Empty(t, report.Skipped())
	require.Len(t, report.Stale(), 1)
}

func TestCleanupExcessWatchtowersHandlesMissingImageInfo(t *testing.T) {
	oldWatchtower := mocks.CreateMockContainerWithConfig(
		"wt-old",
		"/wt-old",
		"watchtower:latest",
		true,
		false,
		time.Now().Add(-time.Minute),
		&dockerContainer.Config{
			Image:  "watchtower:latest",
			Labels: map[string]string{"com.centurylinklabs.watchtower": "true"},
		},
	)
	newWatchtower := mocks.CreateMockContainerWithConfig(
		"wt-new",
		"/wt-new",
		"watchtower:latest",
		true,
		false,
		time.Now(),
		&dockerContainer.Config{
			Image:  "watchtower:latest",
			Labels: map[string]string{"com.centurylinklabs.watchtower": "true"},
		},
	)
	oldWithoutImage := container.NewContainer(oldWatchtower.ContainerInfo(), nil)
	client := newRecordingClient([]tp.Container{oldWithoutImage, newWatchtower}, nil)

	require.NotPanics(t, func() {
		require.NoError(t, actions.CheckForMultipleWatchtowerInstances(client, true, ""))
	})
	require.Equal(t, []string{"stop:/wt-old"}, client.actions)
}

func TestRenameFailureMarksWatchtowerFailed(t *testing.T) {
	watchtower := mocks.CreateMockContainerWithConfig(
		"wt-id",
		"watchtower",
		"watchtower:latest",
		true,
		false,
		time.Now(),
		&dockerContainer.Config{
			Image:  "watchtower:latest",
			Labels: map[string]string{"com.centurylinklabs.watchtower": "true"},
		},
	)
	client := newRecordingClient([]tp.Container{watchtower}, nil)
	client.renameFailures["watchtower"] = errors.New("rename failed")

	report, err := actions.Update(client, tp.UpdateParams{})
	require.NoError(t, err)
	require.Len(t, report.Failed(), 1)
	require.Equal(t, "Failed", report.Failed()[0].State())
	require.Contains(t, report.Failed()[0].Error(), "rename failed")
	require.Equal(t, 1, len(client.actions))
	require.Contains(t, client.actions[0], "rename:watchtower:")
}
