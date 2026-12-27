package update

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	log "github.com/sirupsen/logrus"
)

const maxRequestBodyBytes int64 = 1 << 20

// New is a factory function creating a new Handler instance
func New(updateFn func(images []string), updateLock chan bool) *Handler {
	if updateLock == nil {
		updateLock = make(chan bool, 1)
		updateLock <- true
	}

	return &Handler{
		fn:   updateFn,
		lock: updateLock,
		Path: "/v1/update",
	}
}

// Handler is an API handler used for triggering container update scans
type Handler struct {
	fn   func(images []string)
	lock chan bool
	Path string
}

// Handle is the actual http.Handle function doing all the heavy lifting
func (handle *Handler) Handle(w http.ResponseWriter, r *http.Request) {
	log.Info("Updates triggered by HTTP API request.")

	body := http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if _, err := io.Copy(io.Discard, body); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		log.WithError(err).Error("Failed to read update request body")
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}

	var images []string
	for _, image := range r.URL.Query()["image"] {
		for candidate := range strings.SplitSeq(image, ",") {
			candidate = strings.TrimSpace(candidate)
			if candidate != "" {
				images = append(images, candidate)
			}
		}
	}

	chanValue, acquired := handle.acquireLock(r.Context(), len(images) > 0)
	if !acquired {
		if r.Context().Err() == nil {
			log.Debug("Skipped. Another update already running.")
		}
		return
	}
	defer func() { handle.lock <- chanValue }()
	handle.fn(images)
}

func (handle *Handler) acquireLock(ctx context.Context, blocking bool) (bool, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return false, false
	}
	if blocking {
		select {
		case <-ctx.Done():
			return false, false
		case value := <-handle.lock:
			if ctx.Err() != nil {
				handle.lock <- value
				return false, false
			}
			return value, true
		}
	}
	select {
	case <-ctx.Done():
		return false, false
	case value := <-handle.lock:
		if ctx.Err() != nil {
			handle.lock <- value
			return false, false
		}
		return value, true
	default:
		return false, false
	}
}
