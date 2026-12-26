package container

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetRunningContainerIDMatching(t *testing.T) {
	id := "991b6b42691449d3ce90192ff9f006863dcdafc6195e227aeefa298235004377"
	nonHex := strings.Repeat("a", 63) + "|"

	tests := []struct {
		name     string
		cgroup   string
		expected string
	}{
		{
			name:     "cgroup v1 docker path",
			cgroup:   "12:pids:/docker/" + id + "\n",
			expected: id,
		},
		{
			name:     "systemd scope path",
			cgroup:   "0::/system.slice/docker-" + id + ".scope\n",
			expected: id,
		},
		{
			name:     "rejects non-hex characters",
			cgroup:   "0::/docker/" + nonHex + "\n",
			expected: "",
		},
		{
			name:     "rejects trailing characters",
			cgroup:   "0::/docker/" + id + "x\n",
			expected: "",
		},
		{
			name:     "rejects unrelated path",
			cgroup:   "0::/notdocker/" + id + "\n",
			expected: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := getRunningContainerIDFromString(tc.cgroup)
			require.Equal(t, tc.expected, string(got))
		})
	}
}
