package container

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestImageNameDefaultTag(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "untagged", input: "image-name", expected: "image-name:latest"},
		{name: "tagged", input: "image-name:3", expected: "image-name:3"},
		{name: "registry port without tag", input: "localhost:5000/team/app", expected: "localhost:5000/team/app:latest"},
		{name: "registry port with tag", input: "localhost:5000/team/app:1.2", expected: "localhost:5000/team/app:1.2"},
		{name: "ipv6 registry without tag", input: "[::1]:5000/team/app", expected: "[::1]:5000/team/app:latest"},
		{name: "ipv6 registry with tag", input: "[::1]:5000/team/app:1.2", expected: "[::1]:5000/team/app:1.2"},
		{name: "digest only", input: "repo@sha256:abc", expected: "repo@sha256:abc"},
		{name: "tag and digest", input: "repo:tag@sha256:abc", expected: "repo:tag@sha256:abc"},
		{name: "bare digest", input: "sha256:fa5269854a5e615e51a72b17ad3fd1e01268f278a6684c8ed3c5f0cdce3f230b", expected: "sha256:fa5269854a5e615e51a72b17ad3fd1e01268f278a6684c8ed3c5f0cdce3f230b"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := MockContainer(WithImageName(tc.input))
			require.Equal(t, tc.expected, c.ImageName())
		})
	}
}

func TestGetCreateConfigGuardsNilImageConfig(t *testing.T) {
	c := MockContainer(WithImageName("image"))
	c.imageInfo = nil
	require.NotPanics(t, func() {
		config := c.GetCreateConfig()
		require.NotNil(t, config)
		require.Equal(t, "image:latest", config.Image)
	})

	c = MockContainer()
	c.imageInfo.Config = nil
	require.NotPanics(t, func() {
		config := c.GetCreateConfig()
		require.NotNil(t, config)
	})

	c = MockContainer()
	c.containerInfo.Config = nil
	require.NotPanics(t, func() {
		require.Nil(t, c.GetCreateConfig())
	})
}

func TestGetCreateHostConfigSkipsMalformedLinks(t *testing.T) {
	c := MockContainer(WithLinks([]string{
		"/db:/web/db",
		"slashless",
		"redis:alias",
		"/bad:/",
		"/ok:/a/b",
	}))
	hostConfig := c.GetCreateHostConfig()
	require.NotNil(t, hostConfig)
	require.Equal(t, []string{"/db:/db", "/ok:/b"}, hostConfig.Links)
}

func TestGetCreateHostConfigGuardsNilConfig(t *testing.T) {
	c := MockContainer()
	c.containerInfo.HostConfig = nil
	require.NotPanics(t, func() {
		require.Nil(t, c.GetCreateHostConfig())
	})
}

func TestImageIDGuardsNilImageInfo(t *testing.T) {
	c := MockContainer()
	c.imageInfo = nil
	require.NotPanics(t, func() {
		require.Empty(t, c.ImageID())
		require.Empty(t, c.SafeImageID())
	})
}

func TestStopSignalFallback(t *testing.T) {
	t.Run("label takes precedence", func(t *testing.T) {
		c := MockContainer(WithLabels(map[string]string{
			"com.centurylinklabs.watchtower.stop-signal": "SIGUSR1",
		}))
		c.containerInfo.Config.StopSignal = "SIGINT"
		c.imageInfo.Config.StopSignal = "SIGKILL"
		require.Equal(t, "SIGUSR1", c.StopSignal())
	})

	t.Run("falls back to container config", func(t *testing.T) {
		c := MockContainer()
		c.containerInfo.Config.StopSignal = "SIGINT"
		c.imageInfo.Config.StopSignal = "SIGKILL"
		require.Equal(t, "SIGINT", c.StopSignal())
	})

	t.Run("falls back to image config", func(t *testing.T) {
		c := MockContainer()
		c.imageInfo.Config.StopSignal = "SIGKILL"
		require.Equal(t, "SIGKILL", c.StopSignal())
	})

	t.Run("returns empty when unset", func(t *testing.T) {
		require.Empty(t, MockContainer().StopSignal())
	})
}
