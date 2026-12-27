package container

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	dockerContainer "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	cli "github.com/moby/moby/client"
	"github.com/mrckndt/watchtower/pkg/filters"
	"github.com/stretchr/testify/require"
)

type deadlineEntry struct {
	path     string
	deadline time.Time
}

type deadlineTransport struct {
	base    http.RoundTripper
	mu      sync.Mutex
	byPath  map[string]time.Time
	entries []deadlineEntry
}

func (t *deadlineTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	deadline, _ := req.Context().Deadline()
	t.mu.Lock()
	if t.byPath == nil {
		t.byPath = map[string]time.Time{}
	}
	t.byPath[req.URL.Path] = deadline
	t.entries = append(t.entries, deadlineEntry{path: req.URL.Path, deadline: deadline})
	t.mu.Unlock()
	return t.base.RoundTrip(req)
}

func (t *deadlineTransport) deadlineFor(path string) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.byPath[path]
}

func (t *deadlineTransport) entriesSnapshot() []deadlineEntry {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]deadlineEntry(nil), t.entries...)
}

func httpClientWithDeadlineRecording(server *httptest.Server) (*http.Client, *deadlineTransport) {
	client := server.Client()
	transport := &deadlineTransport{base: client.Transport}
	client.Transport = transport
	return client, transport
}

func TestListContainersUsesBoundedContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/v1.57/containers/json") {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]dockerContainer.Summary{})
	}))
	defer server.Close()

	httpClient, deadlines := httpClientWithDeadlineRecording(server)
	docker, err := cli.New(
		cli.WithHost(server.URL),
		cli.WithHTTPClient(httpClient),
		cli.WithAPIVersion("1.57"))
	require.NoError(t, err)

	client := dockerClient{api: docker}
	containers, err := client.ListContainers(filters.NoFilter)
	require.NoError(t, err)
	require.Empty(t, containers)
	deadline := deadlines.deadlineFor("/v1.57/containers/json")
	require.False(t, deadline.IsZero())
	remaining := time.Until(deadline)
	require.Greater(t, remaining, 0*time.Second)
	require.LessOrEqual(t, remaining, 30*time.Second)
}

func TestStartContainerNegotiatesAPIVersionBeforeBranching(t *testing.T) {
	var (
		mu             sync.Mutex
		createRequest  dockerContainer.CreateRequest
		disconnectHits int
		connectHits    int
		startHits      int
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/_ping":
			w.Header().Set("Api-Version", "1.43")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/v1.43/containers/create"):
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read create body: %v", err)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if err := json.Unmarshal(body, &createRequest); err != nil {
				t.Errorf("decode create body: %v", err)
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(dockerContainer.CreateResponse{ID: "created-id"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/disconnect"):
			disconnectHits++
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/connect"):
			connectHits++
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/v1.43/containers/created-id/start"):
			startHits++
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	}))
	defer server.Close()

	t.Setenv("DOCKER_HOST", server.URL)
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_API_VERSION", "")

	httpClient, deadlines := httpClientWithDeadlineRecording(server)
	oldClient, err := cli.New(cli.FromEnv, cli.WithHTTPClient(httpClient))
	require.NoError(t, err)

	container := MockContainer(WithImageName("docker.io/prefix/imagename:latest"))
	container.containerInfo.State = &dockerContainer.State{Running: true}
	container.containerInfo.NetworkSettings = &dockerContainer.NetworkSettings{
		Networks: map[string]*network.EndpointSettings{
			"net1": {},
			"net2": {},
		},
	}

	client := dockerClient{api: oldClient}
	id, err := client.StartContainer(container)
	require.NoError(t, err)
	require.Equal(t, "created-id", string(id))
	require.Equal(t, "1.43", client.api.ClientVersion())
	require.NotNil(t, createRequest.NetworkingConfig)
	require.Len(t, createRequest.NetworkingConfig.EndpointsConfig, 1)
	require.Equal(t, 1, disconnectHits)
	require.Equal(t, 2, connectHits)
	require.Equal(t, 1, startHits)
	pingDeadline := deadlines.deadlineFor("/_ping")
	require.False(t, pingDeadline.IsZero())
	remaining := time.Until(pingDeadline)
	require.Greater(t, remaining, 0*time.Second)
	require.LessOrEqual(t, remaining, 30*time.Second)

	entries := deadlines.entriesSnapshot()
	require.Len(t, entries, 6)
	for _, entry := range entries {
		if entry.path == "/_ping" {
			continue
		}
		require.True(t, entry.deadline.After(pingDeadline),
			"request %s reused the ping context deadline", entry.path)
		requestRemaining := time.Until(entry.deadline)
		require.Greater(t, requestRemaining, 0*time.Second)
		require.LessOrEqual(t, requestRemaining, 30*time.Second)
	}
}
