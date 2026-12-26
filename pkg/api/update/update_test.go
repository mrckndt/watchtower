package update

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHandlerSingleRun(t *testing.T) {
	lock := make(chan bool, 1)
	lock <- true
	var got [][]string
	handler := New(func(images []string) {
		got = append(got, images)
	}, lock)

	req := httptest.NewRequest(http.MethodPost, "/v1/update?image=foo/bar,foo/baz", nil)
	rec := httptest.NewRecorder()
	handler.Handle(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, [][]string{{"foo/bar", "foo/baz"}}, got)
	require.Len(t, lock, 1)
}

func TestHandlerBlockingWithImages(t *testing.T) {
	lock := make(chan bool, 1)
	called := make(chan []string, 1)
	handler := New(func(images []string) {
		called <- images
	}, lock)

	done := make(chan struct{})
	go func() {
		defer close(done)
		req := httptest.NewRequest(http.MethodPost, "/v1/update?image=foo/bar", nil)
		handler.Handle(httptest.NewRecorder(), req)
	}()

	select {
	case images := <-called:
		t.Fatalf("handler ran while lock was held: %v", images)
	case <-time.After(50 * time.Millisecond):
	}

	lock <- true
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not finish after lock was released")
	}
	require.Equal(t, []string{"foo/bar"}, <-called)
	require.Len(t, lock, 1)
}

func TestHandlerNonBlockingWithoutImages(t *testing.T) {
	lock := make(chan bool, 1)
	called := false
	handler := New(func([]string) {
		called = true
	}, lock)

	req := httptest.NewRequest(http.MethodPost, "/v1/update", nil)
	rec := httptest.NewRecorder()
	handler.Handle(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.False(t, called)
}
