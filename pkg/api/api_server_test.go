package api

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAPIStartRejectsMissingToken(t *testing.T) {
	api := New("")
	api.RegisterFunc("/test", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	err := api.Start(false)
	require.Error(t, err)
	require.Contains(t, err.Error(), "token")
}

func TestAPIStartReturnsListenErrors(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, occupied.Close())
	})

	api := New("token")
	api.listenAddr = occupied.Addr().String()
	api.RegisterFunc("/test", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	err = api.Start(false)
	require.Error(t, err)
}

func TestAPIServerHardeningAndGracefulShutdown(t *testing.T) {
	api := New("token")
	api.listenAddr = "127.0.0.1:0"
	api.RegisterFunc("/test", func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.WriteString(w, "ok"); err != nil {
			return
		}
	})

	require.NoError(t, api.Start(false))
	addr := api.listener.Addr().String()

	require.Equal(t, 10*time.Second, api.server.ReadHeaderTimeout)
	require.Equal(t, 30*time.Second, api.server.ReadTimeout)
	require.Equal(t, 60*time.Second, api.server.IdleTimeout)

	resp, err := http.Get("http://" + addr + "/test")
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/test", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer token")
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "ok", string(body))

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, api.Shutdown(ctx))
	require.NoError(t, api.Err())

	select {
	case <-api.Done():
	default:
		t.Fatal("server done channel was not closed by shutdown")
	}

	_, err = http.Get("http://" + addr + "/test")
	require.Error(t, err)
}

func TestAPIShutdownWaitsForActiveHandler(t *testing.T) {
	api := New("token")
	api.listenAddr = "127.0.0.1:0"
	started := make(chan struct{})
	release := make(chan struct{})
	api.RegisterFunc("/block", func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	})
	require.NoError(t, api.Start(false))

	url := "http://" + api.listener.Addr().String() + "/block"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer token")
	responseCh := make(chan *http.Response, 1)
	requestErrCh := make(chan error, 1)
	go func() {
		resp, doErr := http.DefaultClient.Do(req)
		if doErr != nil {
			requestErrCh <- doErr
			return
		}
		responseCh <- resp
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}

	shutdownDone := make(chan error, 1)
	go func() {
		shutdownDone <- api.Shutdown(context.Background())
	}()
	select {
	case err := <-shutdownDone:
		close(release)
		t.Fatalf("shutdown returned while handler was active: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-shutdownDone:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("shutdown did not finish after handler completed")
	}
	select {
	case resp := <-responseCh:
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	case err := <-requestErrCh:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("request did not complete")
	}
}

func TestAPIShutdownWithoutStartIsSafe(t *testing.T) {
	api := New("token")
	require.NoError(t, api.Shutdown(context.Background()))
}

func TestAPIRequiresOwnMux(t *testing.T) {
	api := New("token")
	api.RegisterFunc("/custom", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	require.NotNil(t, api.mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/custom", nil)
	req.Header.Set("Authorization", "Bearer token")
	api.mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
}
