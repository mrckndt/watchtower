package container

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cli "github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
)

func newPullTestServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/v1.57/images/create") {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func newPullDockerClient(t *testing.T, server *httptest.Server) (dockerClient, *deadlineTransport) {
	t.Helper()
	httpClient, deadlines := httpClientWithDeadlineRecording(server)
	docker, err := cli.New(
		cli.WithHost(server.URL),
		cli.WithHTTPClient(httpClient),
		cli.WithAPIVersion("1.57"))
	require.NoError(t, err)
	return dockerClient{
		api:              docker,
		WarnOnHeadFailed: WarnNever,
	}, deadlines
}

func TestPullImageWaitReportsStreamErrors(t *testing.T) {
	server := newPullTestServer(t, "{\"errorDetail\":{\"message\":\"pull failed\"}}\n")
	client, deadlines := newPullDockerClient(t, server)
	container := MockContainer(WithImageName("127.0.0.1:1/repo:latest"))

	err := client.PullImage(context.Background(), container)
	require.Error(t, err)
	require.Contains(t, err.Error(), "pull failed")
	deadline := deadlines.deadlineFor("/v1.57/images/create")
	require.False(t, deadline.IsZero())
	remaining := time.Until(deadline)
	require.Greater(t, remaining, 0*time.Second)
	require.LessOrEqual(t, remaining, 15*time.Minute)
}

func TestPullImageWaitConsumesSuccessfulStream(t *testing.T) {
	server := newPullTestServer(t, "{\"status\":\"Pulling\"}\n{\"status\":\"Done\"}\n")
	client, _ := newPullDockerClient(t, server)
	container := MockContainer(WithImageName("127.0.0.1:1/repo:latest"))
	require.NoError(t, client.PullImage(context.Background(), container))
}
