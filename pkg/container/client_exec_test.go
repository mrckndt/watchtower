package container

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	dockerContainer "github.com/moby/moby/api/types/container"
	cli "github.com/moby/moby/client"
	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

type execTestResponse struct {
	exitCode int
	output   string
	hang     bool
	running  bool
}

type execTestServer struct {
	*httptest.Server
	startCount atomic.Int32
	connClosed chan struct{}
}

func newExecTestServer(t *testing.T, response execTestResponse) *execTestServer {
	t.Helper()
	testServer := &execTestServer{
		connClosed: make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1.57/containers/ctr/exec", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, json.NewEncoder(w).Encode(dockerContainer.ExecCreateResponse{ID: "exec-id"}))
	})
	mux.HandleFunc("/v1.57/exec/exec-id/start", func(w http.ResponseWriter, r *http.Request) {
		testServer.startCount.Add(1)
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Errorf("read request body: %v", err)
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Error("response writer does not support hijacking")
			return
		}
		conn, rw, err := hijacker.Hijack()
		if err != nil {
			t.Errorf("hijack failed: %v", err)
			return
		}
		defer func() {
			if err := conn.Close(); err != nil {
				t.Errorf("close hijacked connection: %v", err)
			}
		}()
		if _, err := rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Type: application/vnd.docker.raw-stream\r\n\r\n"); err != nil {
			t.Errorf("write upgrade response: %v", err)
			return
		}
		if err := rw.Flush(); err != nil {
			t.Errorf("flush upgrade response: %v", err)
			return
		}
		if response.output != "" {
			if _, err := conn.Write([]byte(response.output)); err != nil {
				t.Errorf("write output: %v", err)
				return
			}
		}
		if response.hang {
			if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Errorf("set read deadline: %v", err)
				return
			}
			if _, err := conn.Read(make([]byte, 1)); err == nil {
				t.Error("expected client to close hijacked connection")
			}
			close(testServer.connClosed)
		}
	})
	mux.HandleFunc("/v1.57/exec/exec-id/json", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		exitCode := response.exitCode
		require.NoError(t, json.NewEncoder(w).Encode(dockerContainer.ExecInspectResponse{
			ID:          "exec-id",
			ContainerID: "ctr",
			Running:     response.running,
			ExitCode:    &exitCode,
		}))
	})
	testServer.Server = httptest.NewServer(mux)
	t.Cleanup(testServer.Close)
	return testServer
}

func newExecDockerClient(t *testing.T, server *execTestServer) dockerClient {
	t.Helper()
	docker, err := cli.New(
		cli.WithHost(strings.Replace(server.URL, "http://", "tcp://", 1)),
		cli.WithHTTPClient(server.Client()),
		cli.WithAPIVersion("1.57"))
	require.NoError(t, err)
	return dockerClient{api: docker}
}

func TestExecuteCommandStartsOnceAndMapsExitCodes(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		server := newExecTestServer(t, execTestResponse{exitCode: 0, output: "ok\n"})
		client := newExecDockerClient(t, server)
		skip, err := client.ExecuteCommand("ctr", "echo ok", 1)
		require.NoError(t, err)
		require.False(t, skip)
		require.Equal(t, int32(1), server.startCount.Load())
	})

	t.Run("exit 75 skips update", func(t *testing.T) {
		server := newExecTestServer(t, execTestResponse{exitCode: 75})
		client := newExecDockerClient(t, server)
		skip, err := client.ExecuteCommand("ctr", "exit 75", 1)
		require.NoError(t, err)
		require.True(t, skip)
		require.Equal(t, int32(1), server.startCount.Load())
	})

	t.Run("other nonzero exit fails", func(t *testing.T) {
		server := newExecTestServer(t, execTestResponse{exitCode: 1, output: "failed\n"})
		client := newExecDockerClient(t, server)
		skip, err := client.ExecuteCommand("ctr", "exit 1", 1)
		require.Error(t, err)
		require.False(t, skip)
		require.Contains(t, err.Error(), "command exited with code 1")
		require.Contains(t, err.Error(), "failed")
		require.Equal(t, int32(1), server.startCount.Load())
	})
}

func TestExecuteCommandLogsContainerID(t *testing.T) {
	server := newExecTestServer(t, execTestResponse{exitCode: 0})
	client := newExecDockerClient(t, server)

	origOut := log.StandardLogger().Out
	origLevel := log.StandardLogger().Level
	var buf bytes.Buffer
	log.SetOutput(&buf)
	log.SetLevel(log.DebugLevel)
	defer func() {
		log.SetOutput(origOut)
		log.SetLevel(origLevel)
	}()

	_, err := client.ExecuteCommand("ctr", "exec-cmd", 1)
	require.NoError(t, err)
	require.True(t, strings.Contains(buf.String(), "containerID=ctr"), "log output: %s", buf.String())
}

func TestExecuteCommandTimeoutClosesHijackedResponse(t *testing.T) {
	server := newExecTestServer(t, execTestResponse{hang: true})
	client := newExecDockerClient(t, server)

	start := time.Now()
	skip, err := client.executeCommand("ctr", "sleep 10", 100*time.Millisecond)
	require.Error(t, err)
	require.Contains(t, err.Error(), "timed out")
	require.False(t, skip)
	require.Equal(t, int32(1), server.startCount.Load())
	require.Less(t, time.Since(start), 2*time.Second)

	select {
	case <-server.connClosed:
	case <-time.After(2 * time.Second):
		t.Fatal("hijacked connection was not closed after timeout")
	}
}

func TestExecuteCommandTimeoutWhileInspectReportsRunning(t *testing.T) {
	server := newExecTestServer(t, execTestResponse{running: true})
	client := newExecDockerClient(t, server)

	start := time.Now()
	skip, err := client.executeCommand("ctr", "sleep 10", 100*time.Millisecond)
	require.Error(t, err)
	require.Contains(t, err.Error(), "timed out")
	require.False(t, skip)
	require.Equal(t, int32(1), server.startCount.Load())
	require.Less(t, time.Since(start), 2*time.Second)
	require.NotContains(t, fmt.Sprint(err), "nil")
}
