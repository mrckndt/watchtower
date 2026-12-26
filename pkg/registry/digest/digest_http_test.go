package digest_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mrckndt/watchtower/internal/actions/mocks"
	"github.com/mrckndt/watchtower/pkg/registry/digest"
	"github.com/stretchr/testify/require"
)

func TestTransformAuth(t *testing.T) {
	t.Run("decodes URL-safe auth config", func(t *testing.T) {
		encoded := "eyJ1c2VybmFtZSI6ImFkbWluIiwicGFzc3dvcmQiOiJaZ1Y_M3d-eHE1J0cifQ=="
		got, err := digest.TransformAuth(encoded)
		require.NoError(t, err)
		require.Equal(t,
			base64.StdEncoding.EncodeToString([]byte("admin:ZgV?3w~xq5'G")),
			got)
	})

	t.Run("returns empty for empty auth", func(t *testing.T) {
		got, err := digest.TransformAuth("")
		require.NoError(t, err)
		require.Empty(t, got)
	})

	t.Run("returns empty for config without basic credentials", func(t *testing.T) {
		encoded := base64.URLEncoding.EncodeToString([]byte(`{"identitytoken":"token"}`))
		got, err := digest.TransformAuth(encoded)
		require.NoError(t, err)
		require.Empty(t, got)
	})

	t.Run("rejects malformed base64", func(t *testing.T) {
		got, err := digest.TransformAuth("not-base64!")
		require.Error(t, err)
		require.Empty(t, got)
	})

	t.Run("rejects malformed JSON", func(t *testing.T) {
		encoded := base64.URLEncoding.EncodeToString([]byte("not json"))
		got, err := digest.TransformAuth(encoded)
		require.Error(t, err)
		require.Empty(t, got)
	})

	t.Run("rejects incomplete basic credentials", func(t *testing.T) {
		encoded := base64.URLEncoding.EncodeToString([]byte(`{"username":"admin"}`))
		got, err := digest.TransformAuth(encoded)
		require.Error(t, err)
		require.Empty(t, got)
	})
}

func TestCompareDigestPropagatesAuthErrors(t *testing.T) {
	container := mocks.CreateMockContainer("id", "name", "registry.example/repo:latest", time.Now())
	matches, err := digest.CompareDigest(context.Background(), container, "not-base64!")
	require.Error(t, err)
	require.False(t, matches)
}

func TestGetDigestHonorsContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	got, err := digest.GetDigest(ctx, server.URL, "token")
	require.Error(t, err)
	require.True(t, errors.Is(err, context.DeadlineExceeded), "expected deadline exceeded, got %v", err)
	require.Empty(t, got)
	require.Less(t, time.Since(start), 2*time.Second)
}
