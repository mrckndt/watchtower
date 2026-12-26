package sorter

import (
	"testing"
	"time"

	dockerContainer "github.com/moby/moby/api/types/container"
	"github.com/mrckndt/watchtower/internal/actions/mocks"
	"github.com/mrckndt/watchtower/pkg/container"
	"github.com/mrckndt/watchtower/pkg/types"
	"github.com/stretchr/testify/require"
)

func containerWithCreated(name, created string) types.Container {
	return container.NewContainer(&dockerContainer.InspectResponse{
		Name:    name,
		Created: created,
	}, nil)
}

func TestByCreatedParsesBothOperands(t *testing.T) {
	earlier := containerWithCreated("earlier", "2026-12-26T01:00:00Z")
	later := containerWithCreated("later", "2026-12-26T02:00:00Z")
	invalid := containerWithCreated("invalid", "not-a-time")

	require.True(t, ByCreated{earlier, later}.Less(0, 1))
	require.False(t, ByCreated{earlier, later}.Less(1, 0))
	require.True(t, ByCreated{invalid, later}.Less(0, 1))
	require.False(t, ByCreated{later, invalid}.Less(0, 1))
	require.False(t, ByCreated{invalid, invalid}.Less(0, 1))
}

func TestRemoveUnvisitedLookupMissLeavesListUnchanged(t *testing.T) {
	a := mocks.CreateMockContainer("a", "a", "image:latest", time.Now())
	b := mocks.CreateMockContainer("b", "b", "image:latest", time.Now())
	c := mocks.CreateMockContainer("c", "c", "image:latest", time.Now())

	sorter := dependencySorter{unvisited: []types.Container{a, b}}
	sorter.removeUnvisited(c)
	require.Equal(t, []types.Container{a, b}, sorter.unvisited)
}
