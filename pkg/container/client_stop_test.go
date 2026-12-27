package container

import (
	"encoding/json"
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

	t.Run("retries transient inspect error during stop wait", func(t *testing.T) {
		container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
		cid := container.ContainerInfo().ID
		var inspectCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/kill"):
				w.WriteHeader(http.StatusNoContent)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json"):
				switch inspectCalls.Add(1) {
				case 1:
					http.Error(w, "transient daemon error", http.StatusInternalServerError)
				case 2:
					writeContainerInspect(t, w, WithContainerState(dockerContainer.State{Running: false}), cid)
				default:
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
		require.NoError(t, client.StopContainer(container, 1200*time.Millisecond))
		require.GreaterOrEqual(t, inspectCalls.Load(), int32(3))
	})

	t.Run("retries transient inspect error during removal wait", func(t *testing.T) {
		container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
		cid := container.ContainerInfo().ID
		var inspectCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/kill"):
				w.WriteHeader(http.StatusNoContent)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json"):
				switch inspectCalls.Add(1) {
				case 1:
					writeContainerInspect(t, w, WithContainerState(dockerContainer.State{Running: false}), cid)
				case 2:
					http.Error(w, "transient daemon error", http.StatusInternalServerError)
				default:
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
		require.NoError(t, client.StopContainer(container, 1200*time.Millisecond))
		require.GreaterOrEqual(t, inspectCalls.Load(), int32(3))
	})

	t.Run("auto-remove container that ignores stop signal is force killed", func(t *testing.T) {
		container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
		container.containerInfo.HostConfig.AutoRemove = true
		cid := container.ContainerInfo().ID
		var killed atomic.Bool
		var killSignals []string
		var removeCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/kill"):
				signal := r.URL.Query().Get("signal")
				killSignals = append(killSignals, signal)
				if signal == "SIGKILL" {
					killed.Store(true)
				}
				w.WriteHeader(http.StatusNoContent)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json"):
				if killed.Load() {
					writeContainerNotFound(w)
				} else {
					writeContainerInspect(t, w, WithContainerState(dockerContainer.State{Running: true}), cid)
				}
			case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/containers/"+cid):
				removeCalls.Add(1)
				w.WriteHeader(http.StatusNoContent)
			default:
				http.Error(w, "unexpected request", http.StatusNotFound)
			}
		}))
		defer server.Close()
		client := newStopDockerClient(t, server)
		require.NoError(t, client.StopContainer(container, 20*time.Millisecond))
		require.Equal(t, []string{"SIGTERM", "SIGKILL"}, killSignals)
		require.Zero(t, removeCalls.Load())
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
		require.ErrorIs(t, err, errStopTimeout)
		require.Contains(t, err.Error(), "could not be removed")
		require.Contains(t, err.Error(), "daemon error")
	})
}

func TestWaitForContainerStoppedReturnsNonRetryableInspectErrorImmediately(t *testing.T) {
	container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
	cid := container.ContainerInfo().ID
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "unauthorized"})
			return
		}
		http.Error(w, "unexpected request", http.StatusNotFound)
	}))
	defer server.Close()

	client := newStopDockerClient(t, server)
	start := time.Now()
	err := client.waitForContainerStopped(container, 2*time.Second)
	elapsed := time.Since(start)
	require.Error(t, err)
	require.NotErrorIs(t, err, errStopTimeout)
	require.Less(t, elapsed, 500*time.Millisecond)
}

func TestWaitForContainerStoppedBoundsInspectCallsByTimeout(t *testing.T) {
	container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
	cid := container.ContainerInfo().ID
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+cid+"/json") {
			<-r.Context().Done()
			return
		}
		http.Error(w, "unexpected request", http.StatusNotFound)
	}))
	defer server.Close()

	client := newStopDockerClient(t, server)
	start := time.Now()
	err := client.waitForContainerStopped(container, 50*time.Millisecond)
	elapsed := time.Since(start)
	require.ErrorIs(t, err, errStopTimeout)
	require.Less(t, elapsed, 500*time.Millisecond)
}
