package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

const (
	tokenMissingMsg = "api token is empty or has not been set. exiting"

	listenAddress     = ":8080"
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	idleTimeout       = 60 * time.Second
)

// API is the http server responsible for serving the HTTP API endpoints
type API struct {
	Token string

	mu          sync.Mutex
	hasHandlers bool
	mux         *http.ServeMux
	listenAddr  string
	listener    net.Listener
	server      *http.Server
	done        chan struct{}
	serveErr    error
	baseCancel  context.CancelFunc
	started     bool
}

// New is a factory function creating a new API instance
func New(token string) *API {
	return &API{
		Token:      token,
		mux:        http.NewServeMux(),
		listenAddr: listenAddress,
	}
}

// RequireToken is wrapper around http.HandleFunc that checks token validity
func (api *API) RequireToken(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		want := fmt.Sprintf("Bearer %s", api.Token)
		if subtle.ConstantTimeCompare([]byte(auth), []byte(want)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		log.Debug("Valid token found.")
		fn(w, r)
	}
}

// RegisterFunc is a wrapper around http.HandleFunc that also sets the flag used to determine whether to launch the API
func (api *API) RegisterFunc(path string, fn http.HandlerFunc) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.hasHandlers = true
	api.ensureMuxLocked().HandleFunc(path, api.RequireToken(fn))
}

// RegisterHandler is a wrapper around http.Handler that also sets the flag used to determine whether to launch the API
func (api *API) RegisterHandler(path string, handler http.Handler) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.hasHandlers = true
	api.ensureMuxLocked().Handle(path, api.RequireToken(handler.ServeHTTP))
}

func (api *API) ensureMuxLocked() *http.ServeMux {
	if api.mux == nil {
		api.mux = http.NewServeMux()
	}
	return api.mux
}

// Start the API and serve over HTTP. Requires an API Token to be set.
func (api *API) Start(block bool) error {
	api.mu.Lock()
	if !api.hasHandlers {
		api.mu.Unlock()
		log.Debug("Watchtower HTTP API skipped.")
		return nil
	}
	if api.Token == "" {
		api.mu.Unlock()
		return errors.New(tokenMissingMsg)
	}
	if api.started {
		api.mu.Unlock()
		return errors.New("API server already started")
	}
	addr := api.listenAddr
	if addr == "" {
		addr = listenAddress
	}
	listener := api.listener
	if listener == nil {
		var err error
		listener, err = net.Listen("tcp", addr)
		if err != nil {
			api.mu.Unlock()
			return fmt.Errorf("listen on %s: %w", addr, err)
		}
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	server := &http.Server{
		Addr:              addr,
		Handler:           api.ensureMuxLocked(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
		BaseContext: func(net.Listener) context.Context {
			return baseCtx
		},
	}
	done := make(chan struct{})
	api.listener = listener
	api.server = server
	api.done = done
	api.serveErr = nil
	api.baseCancel = baseCancel
	api.started = true
	api.mu.Unlock()

	go func() {
		defer baseCancel()
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		api.mu.Lock()
		api.serveErr = err
		api.mu.Unlock()
		close(done)
	}()

	if block {
		<-done
		api.mu.Lock()
		err := api.serveErr
		api.mu.Unlock()
		return err
	}
	return nil
}

// Done returns a channel closed when the server has stopped.
func (api *API) Done() <-chan struct{} {
	api.mu.Lock()
	defer api.mu.Unlock()
	if !api.started {
		return nil
	}
	return api.done
}

// Err returns the server's asynchronous serving error, if any.
func (api *API) Err() error {
	api.mu.Lock()
	defer api.mu.Unlock()
	return api.serveErr
}

// Shutdown gracefully stops the HTTP server and waits for its goroutine.
func (api *API) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	api.mu.Lock()
	server := api.server
	done := api.done
	baseCancel := api.baseCancel
	api.mu.Unlock()
	if server == nil {
		return nil
	}
	if baseCancel != nil {
		baseCancel()
	}
	shutdownErr := server.Shutdown(ctx)
	if shutdownErr != nil {
		if closeErr := server.Close(); closeErr != nil {
			shutdownErr = errors.Join(shutdownErr, closeErr)
		}
	}
	if done != nil {
		<-done
	}
	api.mu.Lock()
	serveErr := api.serveErr
	api.mu.Unlock()
	if shutdownErr != nil {
		return shutdownErr
	}
	return serveErr
}
