package lifecycle

import (
	"errors"
	"testing"

	"github.com/mrckndt/watchtower/pkg/container"
	types "github.com/mrckndt/watchtower/pkg/types"
	"github.com/stretchr/testify/require"
)

type failingInspectClient struct {
	container.Client
}

func (failingInspectClient) GetContainer(types.ContainerID) (types.Container, error) {
	return container.NewContainer(nil, nil), errors.New("inspect failed")
}

type failingListClient struct {
	container.Client
}

func (failingListClient) ListContainers(types.Filter) ([]types.Container, error) {
	return nil, errors.New("list failed")
}

func TestExecutePostUpdateCommandHandlesInspectError(t *testing.T) {
	ExecutePostUpdateCommand(failingInspectClient{}, "mock-container-id")
}

func TestChecksReturnListContainerErrors(t *testing.T) {
	params := types.UpdateParams{}
	require.EqualError(t, ExecutePreChecks(failingListClient{}, params), "list failed")
	require.EqualError(t, ExecutePostChecks(failingListClient{}, params), "list failed")
}
