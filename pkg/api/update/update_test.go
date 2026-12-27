package update

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) {
	return 0, errors.New("read failed")
}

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

func TestHandlerIgnoresEmptyImageQueryValues(t *testing.T) {
	lock := make(chan bool, 1)
	lock <- true
	var got [][]string
	handler := New(func(images []string) {
		got = append(got, images)
	}, lock)

	req := httptest.NewRequest(http.MethodPost, "/v1/update?image=", nil)
	rec := httptest.NewRecorder()
	handler.Handle(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, got, 1)
	require.Empty(t, got[0])

	req = httptest.NewRequest(http.MethodPost, "/v1/update?image=foo/bar,,foo/baz,", nil)
	rec = httptest.NewRecorder()
	handler.Handle(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, got, 2)
	require.Equal(t, []string{"foo/bar", "foo/baz"}, got[1])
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

func TestHandlerHonorsRequestCancellationWhileWaitingForLock(t *testing.T) {
	lock := make(chan bool, 1)
	called := make(chan struct{}, 1)
	handler := New(func([]string) {
		called <- struct{}{}
	}, lock)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/v1/update?image=foo/bar", nil).WithContext(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.Handle(httptest.NewRecorder(), req)
	}()

	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		lock <- true
		<-done
		t.Fatal("handler did not stop waiting after request cancellation")
	}
	select {
	case <-called:
		t.Fatal("handler ran an update after the request was canceled")
	default:
	}
	require.Empty(t, lock)
}

func TestHandlerRejectsOversizedBody(t *testing.T) {
	lock := make(chan bool, 1)
	lock <- true
	called := false
	handler := New(func([]string) {
		called = true
	}, lock)

	body := strings.NewReader(strings.Repeat("a", (1<<20)+1))
	req := httptest.NewRequest(http.MethodPost, "/v1/update", body)
	rec := httptest.NewRecorder()
	handler.Handle(rec, req)

	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	require.False(t, called)
	require.Len(t, lock, 1)
}

func TestHandlerRejectsBodyReadErrors(t *testing.T) {
	lock := make(chan bool, 1)
	lock <- true
	called := false
	handler := New(func([]string) {
		called = true
	}, lock)

	req := httptest.NewRequest(http.MethodPost, "/v1/update", io.NopCloser(errorReader{}))
	rec := httptest.NewRecorder()
	handler.Handle(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.False(t, called)
	require.Len(t, lock, 1)
}

func TestHandlerAcceptsBodyAtLimit(t *testing.T) {
	lock := make(chan bool, 1)
	lock <- true
	calls := 0
	handler := New(func([]string) {
		calls++
	}, lock)

	body := strings.NewReader(strings.Repeat("a", 1<<20))
	req := httptest.NewRequest(http.MethodPost, "/v1/update", body)
	rec := httptest.NewRecorder()
	handler.Handle(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 1, calls)
	require.Len(t, lock, 1)
}
