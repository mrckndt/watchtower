package container

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/mrckndt/watchtower/pkg/types"
)

var (
	dockerContainerPattern    *regexp.Regexp
	dockerContainerPatternErr error
)

func init() {
	dockerContainerPattern, dockerContainerPatternErr = regexp.Compile(`^[0-9]+:[^:]*:.*(?:/docker/|/docker-)([0-9a-fA-F]{64})(?:\.scope)?$`)
}

// GetRunningContainerID tries to resolve the current container ID from the current process cgroup information
func GetRunningContainerID() (cid types.ContainerID, err error) {
	file, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", os.Getpid()))
	if err != nil {
		return
	}

	return getRunningContainerIDFromString(string(file)), nil
}

func getRunningContainerIDFromString(s string) types.ContainerID {
	if dockerContainerPatternErr != nil {
		return ""
	}
	for line := range strings.SplitSeq(s, "\n") {
		matches := dockerContainerPattern.FindStringSubmatch(strings.TrimSpace(line))
		if len(matches) >= 2 {
			return types.ContainerID(matches[1])
		}
	}
	return ""
}
