package container

import (
	"bytes"
	"context"
	"strings"
	"testing"

	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestPullImageRejectsDigestPinnedReferencesWithoutHeadWarning(t *testing.T) {
	references := []string{
		"127.0.0.1:1/repo@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"127.0.0.1:1/repo:latest@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"sha512:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}

	for _, reference := range references {
		t.Run(reference, func(t *testing.T) {
			client := dockerClient{}
			container := MockContainer(WithImageName(reference))

			origOut := log.StandardLogger().Out
			origLevel := log.StandardLogger().Level
			var buf bytes.Buffer
			log.SetOutput(&buf)
			log.SetLevel(log.DebugLevel)
			defer func() {
				log.SetOutput(origOut)
				log.SetLevel(origLevel)
			}()

			err := client.PullImage(context.Background(), container)
			require.Error(t, err)
			require.Contains(t, err.Error(), "pinned image")
			require.False(t, strings.Contains(buf.String(), "Could not do a head request"),
				"pinned images must not produce HEAD failure warnings: %s", buf.String())
		})
	}
}
