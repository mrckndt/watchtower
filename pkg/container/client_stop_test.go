package container

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	dockerContainer "github.com/moby/moby/api/types/container"
	cli "github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
)

func newStopDockerClient(t *testing.T, server *httptest.Server) dockerClient {
	t.Helper()
	docker, err := cli.New(
		cli.WithHost(server.URL),
		cli.WithHTTPClient(server.Client()),
		cli.WithAPIVersion("1.57"))
	require.NoError(t, err)
	return dockerClient{api: docker}
}

func writeContainerInspect(t *testing.T, w http.ResponseWriter, container MockContainerUpdate, containerID string) {
	t.Helper()
	c := MockContainer(container)
	c.containerInfo.ID = containerID
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(c.containerInfo)
}

func writeContainerNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": "No such container"})
}

func TestWaitForContainerStoppedDistinguishesTimeout(t *testing.T) {
	container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
	cid := container.ContainerInfo().ID
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json") {
			writeContainerInspect(t, w, WithContainerState(dockerContainer.State{Running: true}), cid)
			return
		}
		http.Error(w, "unexpected request", http.StatusNotFound)
	}))
	defer server.Close()

	client := newStopDockerClient(t, server)
	err := client.waitForContainerStopped(container, 10*time.Millisecond)
	require.ErrorIs(t, err, errStopTimeout)
}

func TestWaitForContainerRemovalDistinguishesTimeoutAndNotFound(t *testing.T) {
	container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
	cid := container.ContainerInfo().ID

	t.Run("still exists", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json") {
				writeContainerInspect(t, w, WithContainerState(dockerContainer.State{Running: true}), cid)
				return
			}
			http.Error(w, "unexpected request", http.StatusNotFound)
		}))
		defer server.Close()
		client := newStopDockerClient(t, server)
		err := client.waitForContainerRemoval(container, 10*time.Millisecond)
		require.ErrorIs(t, err, errStopTimeout)
	})

	t.Run("not found", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json") {
				writeContainerNotFound(w)
				return
			}
			http.Error(w, "unexpected request", http.StatusNotFound)
		}))
		defer server.Close()
		client := newStopDockerClient(t, server)
		err := client.waitForContainerRemoval(container, 10*time.Millisecond)
		require.NoError(t, err)
	})
}

func TestStopContainerHandlesZeroTimeoutAndRemovalErrors(t *testing.T) {
	t.Run("zero timeout still removes and succeeds", func(t *testing.T) {
		container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
		cid := container.ContainerInfo().ID
		var inspectCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/kill"):
				w.WriteHeader(http.StatusNoContent)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json"):
				if inspectCalls.Add(1) == 1 {
					writeContainerInspect(t, w, WithContainerState(dockerContainer.State{Running: true}), cid)
				} else {
					writeContainerNotFound(w)
				}
			case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/containers/"+cid):
				w.WriteHeader(http.StatusNoContent)
			default:
				http.Error(w, "unexpected request", http.StatusNotFound)
			}
		}))
		defer server.Close()
		client := newStopDockerClient(t, server)
		require.NoError(t, client.StopContainer(container, 0))
	})

	t.Run("unexpected inspect error during removal wait is returned", func(t *testing.T) {
		container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
		cid := container.ContainerInfo().ID
		var inspectCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/kill"):
				w.WriteHeader(http.StatusNoContent)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json"):
				if inspectCalls.Add(1) == 1 {
					writeContainerInspect(t, w, WithContainerState(dockerContainer.State{Running: false}), cid)
				} else {
					http.Error(w, "daemon error", http.StatusInternalServerError)
				}
			case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/containers/"+cid):
				w.WriteHeader(http.StatusNoContent)
			default:
				http.Error(w, "unexpected request", http.StatusNotFound)
			}
		}))
		defer server.Close()
		client := newStopDockerClient(t, server)
		err := client.StopContainer(container, 10*time.Millisecond)
		require.Error(t, err)
		require.False(t, errors.Is(err, errStopTimeout))
	})
}
