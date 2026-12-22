package lifecycle

import (
	"errors"
	"testing"

	"github.com/mrckndt/watchtower/pkg/container"
	t "github.com/mrckndt/watchtower/pkg/types"
)

type failingInspectClient struct {
	container.Client
}

func (failingInspectClient) GetContainer(t.ContainerID) (t.Container, error) {
	return container.NewContainer(nil, nil), errors.New("inspect failed")
}

func TestExecutePostUpdateCommandHandlesInspectError(t *testing.T) {
	ExecutePostUpdateCommand(failingInspectClient{}, "mock-container-id")
}
