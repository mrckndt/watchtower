package update

import (
	"io"
	"net/http"
	"strings"

	log "github.com/sirupsen/logrus"
)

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

	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		log.Error(err)
		return
	}

	var images []string
	for _, image := range r.URL.Query()["image"] {
		images = append(images, strings.Split(image, ",")...)
	}

	chanValue, acquired := handle.acquireLock(len(images) > 0)
	if !acquired {
		log.Debug("Skipped. Another update already running.")
		return
	}
	defer func() { handle.lock <- chanValue }()
	handle.fn(images)
}

func (handle *Handler) acquireLock(blocking bool) (bool, bool) {
	if blocking {
		value := <-handle.lock
		return value, true
	}
	select {
	case value := <-handle.lock:
		return value, true
	default:
		return false, false
	}
}
