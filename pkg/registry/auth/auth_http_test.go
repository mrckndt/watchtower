package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ref "github.com/distribution/reference"
	"github.com/mrckndt/watchtower/internal/actions/mocks"
	"github.com/mrckndt/watchtower/pkg/registry/auth"
	"github.com/stretchr/testify/require"
)

func TestGetBearerHeader(t *testing.T) {
	imageRef, err := ref.ParseNormalizedNamed("registry.example/repo:latest")
	require.NoError(t, err)

	t.Run("returns bearer token", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "/token", r.URL.Path)
			require.Equal(t, "registry.example", r.URL.Query().Get("service"))
			require.NoError(t, json.NewEncoder(w).Encode(map[string]string{"token": "abc"}))
		}))
		defer server.Close()

		token, err := auth.GetBearerHeader(context.Background(), challengeFor(server.URL), imageRef, "")
		require.NoError(t, err)
		require.Equal(t, "Bearer abc", token)
	})

	t.Run("rejects non-success responses", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "denied", http.StatusForbidden)
		}))
		defer server.Close()

		token, err := auth.GetBearerHeader(context.Background(), challengeFor(server.URL), imageRef, "")
		require.Error(t, err)
		require.Empty(t, token)
	})

	t.Run("rejects empty token", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.NoError(t, json.NewEncoder(w).Encode(map[string]string{"token": ""}))
		}))
		defer server.Close()

		token, err := auth.GetBearerHeader(context.Background(), challengeFor(server.URL), imageRef, "")
		require.Error(t, err)
		require.Empty(t, token)
	})

	t.Run("bounds token response body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, err := w.Write([]byte(strings.Repeat("a", (1<<20)+1)))
			require.NoError(t, err)
		}))
		defer server.Close()

		token, err := auth.GetBearerHeader(context.Background(), challengeFor(server.URL), imageRef, "")
		require.Error(t, err)
		require.Empty(t, token)
	})

	t.Run("honors context cancellation", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		token, err := auth.GetBearerHeader(ctx, challengeFor(server.URL), imageRef, "")
		require.Error(t, err)
		require.True(t, errors.Is(err, context.DeadlineExceeded), "expected deadline exceeded, got %v", err)
		require.Empty(t, token)
		require.Less(t, time.Since(start), 2*time.Second)
	})
}

func TestGetTokenHonorsContextCancellation(t *testing.T) {
	container := mocks.CreateMockContainer("id", "name", "registry.example/repo:latest", time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	token, err := auth.GetToken(ctx, container, "")
	require.Error(t, err)
	require.Empty(t, token)
}

func challengeFor(serverURL string) string {
	return fmt.Sprintf(`bearer realm="%s/token",service="registry.example"`, serverURL)
}
