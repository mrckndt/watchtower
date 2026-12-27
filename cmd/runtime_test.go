package cmd

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrckndt/watchtower/internal/actions/mocks"
	"github.com/mrckndt/watchtower/internal/flags"
	"github.com/mrckndt/watchtower/pkg/container"
	tp "github.com/mrckndt/watchtower/pkg/types"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

type eventRecorder struct {
	mu     sync.Mutex
	events []string
}

func (r *eventRecorder) add(event string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

func (r *eventRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

func indexOfEvent(events []string, wanted string) int {
	for i, event := range events {
		if event == wanted {
			return i
		}
	}
	return -1
}

type fakeClient struct {
	mocks.MockClient
	containers  []tp.Container
	listErr     error
	pingErr     error
	listGate    <-chan struct{}
	listGateAt  int32
	listStarted chan<- struct{}
	pingCalls   atomic.Int32
	listCalls   atomic.Int32
	closeCalls  atomic.Int32
}

func newFakeClient(containers []tp.Container, keepContainer string) *fakeClient {
	return &fakeClient{
		MockClient: mocks.CreateMockClient(&mocks.TestData{
			Containers:            containers,
			NameOfContainerToKeep: keepContainer,
		}, false, false),
		containers: containers,
	}
}

func (c *fakeClient) ListContainers(tp.Filter) ([]tp.Container, error) {
	calls := c.listCalls.Add(1)
	if c.listGate != nil && (c.listGateAt == 0 || calls >= c.listGateAt) {
		if c.listStarted != nil {
			select {
			case c.listStarted <- struct{}{}:
			default:
			}
		}
		<-c.listGate
	}
	if c.listErr != nil {
		return nil, c.listErr
	}
	return c.containers, nil
}

func (c *fakeClient) Ping(context.Context) error {
	c.pingCalls.Add(1)
	return c.pingErr
}

func (c *fakeClient) Close() error {
	c.closeCalls.Add(1)
	return nil
}

type fakeNotifier struct {
	recorder   *eventRecorder
	names      []string
	sendCalls  atomic.Int32
	startCalls atomic.Int32
	closeCalls atomic.Int32
	sendErr    error
}

func (n *fakeNotifier) StartNotification() {
	if n.startCalls.Add(1) == 1 {
		n.recorder.add("notifier-start")
	}
}

func (n *fakeNotifier) SendNotification(tp.Report) error {
	if n.sendCalls.Add(1) == 1 {
		n.recorder.add("notifier-send")
	}
	return n.sendErr
}

func (n *fakeNotifier) AddLogHook() {
	n.recorder.add("notifier-hook")
}

func (n *fakeNotifier) GetNames() []string {
	return n.names
}

func (n *fakeNotifier) Close() {
	if n.closeCalls.Add(1) == 1 {
		n.recorder.add("notifier-close")
	}
}

type fakeAPI struct {
	recorder              *eventRecorder
	startErr              error
	shutdownErr           error
	failShutdownOnTimeout bool
	done                  chan struct{}
	closeDoneOnce         sync.Once
	started               atomic.Bool
	registerFuncs         []string
	registerHandlers      []string
	shutdownErrSeen       error
	shutdownHadDeadline   atomic.Bool
	shutdownStarted       chan<- struct{}
	mu                    sync.Mutex
	funcHandlers          map[string]http.HandlerFunc
}

func newFakeAPI(recorder *eventRecorder) *fakeAPI {
	return &fakeAPI{
		recorder:     recorder,
		done:         make(chan struct{}),
		funcHandlers: map[string]http.HandlerFunc{},
	}
}

func (a *fakeAPI) RegisterFunc(path string, fn http.HandlerFunc) {
	a.mu.Lock()
	a.registerFuncs = append(a.registerFuncs, path)
	a.funcHandlers[path] = fn
	a.mu.Unlock()
}

func (a *fakeAPI) RegisterHandler(path string, _ http.Handler) {
	a.registerHandlers = append(a.registerHandlers, path)
}

func (a *fakeAPI) handlerFor(path string) http.HandlerFunc {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.funcHandlers[path]
}

func (a *fakeAPI) Start(bool) error {
	a.recorder.add("api-start")
	if a.startErr != nil {
		return a.startErr
	}
	a.started.Store(true)
	return nil
}

func (a *fakeAPI) Done() <-chan struct{} {
	if !a.started.Load() {
		return nil
	}
	return a.done
}

func (a *fakeAPI) Err() error {
	return nil
}

func (a *fakeAPI) Shutdown(ctx context.Context) error {
	a.recorder.add("api-shutdown")
	_, hasDeadline := ctx.Deadline()
	a.shutdownHadDeadline.Store(hasDeadline)
	if a.shutdownStarted != nil {
		select {
		case a.shutdownStarted <- struct{}{}:
		default:
		}
	}
	a.closeDoneOnce.Do(func() { close(a.done) })
	if a.failShutdownOnTimeout && hasDeadline {
		a.shutdownErrSeen = context.DeadlineExceeded
		return context.DeadlineExceeded
	}
	a.shutdownErrSeen = a.shutdownErr
	return a.shutdownErr
}

func newTestCommand(t *testing.T, deps commandDeps, args ...string) *cobra.Command {
	t.Helper()
	viper.Reset()
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_API_VERSION", "")
	t.Setenv("WATCHTOWER_NOTIFICATION_URL", "")
	t.Setenv("WATCHTOWER_HTTP_API_TOKEN", "")
	flags.SetDefaults()
	cmd := newRootCommand(deps)
	flags.RegisterDockerFlags(cmd)
	flags.RegisterSystemFlags(cmd)
	flags.RegisterNotificationFlags(cmd)
	cmd.SetArgs(args)
	return cmd
}

func testDeps(client *fakeClient, notifier *fakeNotifier, api *fakeAPI, probe func(context.Context, string) error) commandDeps {
	return commandDeps{
		newClient: func(container.ClientOptions) (container.Client, error) {
			return client, nil
		},
		newNotifier: func(*cobra.Command) (tp.Notifier, error) {
			return notifier, nil
		},
		newAPI: func(string) apiServer {
			return api
		},
		probeAPI: probe,
	}
}

func TestRunOnceCompletedReportExitsZero(t *testing.T) {
	recorder := &eventRecorder{}
	containers := []tp.Container{
		mocks.CreateMockContainer("fail-id", "fail", "image:latest", time.Now()),
	}
	client := newFakeClient(containers, "fail")
	notifier := &fakeNotifier{recorder: recorder}
	api := newFakeAPI(recorder)
	cmd := newTestCommand(t, testDeps(client, notifier, api, nil), "--run-once")

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.GreaterOrEqual(t, notifier.sendCalls.Load(), int32(2))
	require.GreaterOrEqual(t, notifier.closeCalls.Load(), int32(1))
	require.Equal(t, int32(1), client.closeCalls.Load())
	events := recorder.snapshot()
	require.NotEqual(t, -1, indexOfEvent(events, "notifier-close"))
}

func TestRunOnceHardErrorExitsNonzeroAndClosesResources(t *testing.T) {
	recorder := &eventRecorder{}
	client := newFakeClient(nil, "")
	client.listErr = errors.New("list failed")
	notifier := &fakeNotifier{recorder: recorder}
	api := newFakeAPI(recorder)
	cmd := newTestCommand(t, testDeps(client, notifier, api, nil), "--run-once")

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "list failed")
	require.GreaterOrEqual(t, notifier.closeCalls.Load(), int32(1))
	require.Equal(t, int32(1), client.closeCalls.Load())
}

func TestDaemonCleanShutdownClosesResources(t *testing.T) {
	recorder := &eventRecorder{}
	client := newFakeClient(nil, "")
	notifier := &fakeNotifier{recorder: recorder}
	api := newFakeAPI(recorder)
	cmd := newTestCommand(t, testDeps(client, notifier, api, nil), "--schedule", "@every 1h")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	goroutinesBefore := runtime.NumGoroutine()

	done := make(chan error, 1)
	var execWG sync.WaitGroup
	execWG.Go(func() {
		done <- cmd.ExecuteContext(ctx)
	})
	deadline := time.Now().Add(time.Second)
	for !api.started.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	require.True(t, api.started.Load(), "API did not start")
	cancel()

	var err error
	select {
	case err = <-done:
	case <-time.After(time.Second):
		t.Fatal("command did not stop after cancellation")
	}
	execWG.Wait()
	require.NoError(t, err)
	require.Equal(t, int32(1), client.closeCalls.Load())
	require.GreaterOrEqual(t, notifier.closeCalls.Load(), int32(1))
	events := recorder.snapshot()
	startup := indexOfEvent(events, "notifier-send")
	apiStart := indexOfEvent(events, "api-start")
	apiShutdown := indexOfEvent(events, "api-shutdown")
	notifierClose := indexOfEvent(events, "notifier-close")
	require.NotEqual(t, -1, startup)
	require.NotEqual(t, -1, apiStart)
	require.NotEqual(t, -1, apiShutdown)
	require.NotEqual(t, -1, notifierClose)
	require.Less(t, startup, apiStart)
	require.Less(t, apiShutdown, notifierClose)

	leakDeadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > goroutinesBefore && time.Now().Before(leakDeadline) {
		time.Sleep(10 * time.Millisecond)
	}
	require.LessOrEqual(t, runtime.NumGoroutine(), goroutinesBefore, "scheduler shutdown leaked goroutines")
}

func TestPeriodicAPIStartupMessagePrecedesAPIStart(t *testing.T) {
	recorder := &eventRecorder{}
	client := newFakeClient(nil, "")
	notifier := &fakeNotifier{recorder: recorder}
	api := newFakeAPI(recorder)
	cmd := newTestCommand(t, testDeps(client, notifier, api, nil),
		"--schedule", "@every 1h",
		"--http-api-update",
		"--http-api-token", "token",
		"--http-api-periodic-polls",
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(20*time.Millisecond, cancel)

	require.NoError(t, cmd.ExecuteContext(ctx))
	require.Equal(t, []string{"/v1/update"}, api.registerFuncs)
	events := recorder.snapshot()
	require.Less(t, indexOfEvent(events, "notifier-send"), indexOfEvent(events, "api-start"))
}

func TestHealthCheckDockerReadinessAndAPIProbe(t *testing.T) {
	t.Run("bounded docker failure", func(t *testing.T) {
		recorder := &eventRecorder{}
		client := newFakeClient(nil, "")
		client.pingErr = errors.New("docker unavailable")
		notifier := &fakeNotifier{recorder: recorder}
		api := newFakeAPI(recorder)
		cmd := newTestCommand(t, testDeps(client, notifier, api, nil), "--health-check")

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		start := time.Now()
		err := cmd.ExecuteContext(ctx)
		require.Error(t, err)
		require.Contains(t, err.Error(), "docker daemon not ready")
		require.Less(t, time.Since(start), time.Second)
		require.GreaterOrEqual(t, client.pingCalls.Load(), int32(1))
		require.Zero(t, notifier.sendCalls.Load())
		require.Equal(t, int32(1), client.closeCalls.Load())
	})

	t.Run("docker ready without API", func(t *testing.T) {
		recorder := &eventRecorder{}
		client := newFakeClient(nil, "")
		notifier := &fakeNotifier{recorder: recorder}
		api := newFakeAPI(recorder)
		cmd := newTestCommand(t, testDeps(client, notifier, api, nil), "--health-check")
		require.NoError(t, cmd.ExecuteContext(context.Background()))
		require.Zero(t, notifier.sendCalls.Load())
		require.False(t, api.started.Load())
	})

	t.Run("docker ready with update API probe", func(t *testing.T) {
		recorder := &eventRecorder{}
		client := newFakeClient(nil, "")
		notifier := &fakeNotifier{recorder: recorder}
		api := newFakeAPI(recorder)
		var probedURL string
		probe := func(_ context.Context, url string) error {
			probedURL = url
			return nil
		}
		cmd := newTestCommand(t, testDeps(client, notifier, api, probe),
			"--health-check",
			"--http-api-update",
			"--http-api-token", "token",
		)
		require.NoError(t, cmd.ExecuteContext(context.Background()))
		require.Equal(t, "http://127.0.0.1:8080/v1/update", probedURL)
	})

	t.Run("docker ready with metrics API probe error", func(t *testing.T) {
		recorder := &eventRecorder{}
		client := newFakeClient(nil, "")
		notifier := &fakeNotifier{recorder: recorder}
		api := newFakeAPI(recorder)
		probe := func(_ context.Context, url string) error {
			require.Equal(t, "http://127.0.0.1:8080/v1/metrics", url)
			return errors.New("api down")
		}
		cmd := newTestCommand(t, testDeps(client, notifier, api, probe),
			"--health-check",
			"--http-api-metrics",
			"--http-api-token", "token",
		)
		err := cmd.ExecuteContext(context.Background())
		require.Error(t, err)
		require.Contains(t, err.Error(), "api down")
	})

	t.Run("enabled API without token fails", func(t *testing.T) {
		recorder := &eventRecorder{}
		client := newFakeClient(nil, "")
		notifier := &fakeNotifier{recorder: recorder}
		api := newFakeAPI(recorder)
		cmd := newTestCommand(t, testDeps(client, notifier, api, nil),
			"--health-check",
			"--http-api-update",
		)
		err := cmd.ExecuteContext(context.Background())
		require.Error(t, err)
		require.Contains(t, err.Error(), "token")
	})
}

func TestAPIProbeHTTPHandler(t *testing.T) {
	t.Run("401 is ready", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer server.Close()
		require.NoError(t, probeHTTPAPI(context.Background(), server.URL))
	})

	t.Run("unexpected status fails", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()
		err := probeHTTPAPI(context.Background(), server.URL)
		require.Error(t, err)
		require.Contains(t, err.Error(), "status")
	})

	t.Run("honors context timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer server.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		start := time.Now()
		err := probeHTTPAPI(ctx, server.URL)
		require.Error(t, err)
		require.Less(t, time.Since(start), time.Second)
	})
}

func TestDaemonCleanShutdownWaitsForLongRunningUpdate(t *testing.T) {
	recorder := &eventRecorder{}
	client := newFakeClient(nil, "")
	gate := make(chan struct{})
	listStarted := make(chan struct{}, 1)
	client.listGate = gate
	client.listGateAt = 2
	client.listStarted = listStarted
	notifier := &fakeNotifier{recorder: recorder}
	api := newFakeAPI(recorder)
	api.failShutdownOnTimeout = true
	shutdownStarted := make(chan struct{}, 1)
	api.shutdownStarted = shutdownStarted
	cmd := newTestCommand(t, testDeps(client, notifier, api, nil),
		"--schedule", "@every 1h",
		"--http-api-update",
		"--http-api-token", "token",
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	var execWG sync.WaitGroup
	execWG.Go(func() {
		done <- cmd.ExecuteContext(ctx)
	})

	deadline := time.Now().Add(time.Second)
	for !api.started.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	require.True(t, api.started.Load(), "API did not start")
	handler := api.handlerFor("/v1/update")
	require.NotNil(t, handler)

	requestDone := make(chan struct{})
	var requestWG sync.WaitGroup
	requestWG.Go(func() {
		defer close(requestDone)
		req := httptest.NewRequest(http.MethodPost, "/v1/update", nil)
		handler(httptest.NewRecorder(), req)
	})
	select {
	case <-listStarted:
	case <-time.After(time.Second):
		close(gate)
		t.Fatal("update request did not start an update")
	}

	cancel()
	select {
	case <-shutdownStarted:
	case <-time.After(time.Second):
		close(gate)
		t.Fatal("API shutdown did not start")
	}
	hadDeadline := api.shutdownHadDeadline.Load()
	select {
	case err := <-done:
		close(gate)
		t.Fatalf("command returned before active update finished: %v", err)
	default:
	}

	close(gate)
	var err error
	select {
	case err = <-done:
	case <-time.After(time.Second):
		t.Fatal("command did not stop after active update finished")
	}
	execWG.Wait()
	<-requestDone
	requestWG.Wait()

	require.NoError(t, err)
	require.False(t, hadDeadline, "API shutdown must not apply a fixed timeout that aborts an active update")
	require.Equal(t, int32(1), client.closeCalls.Load())
	require.GreaterOrEqual(t, notifier.closeCalls.Load(), int32(1))
}

func TestSignalDuringDockerReadinessExitsCleanly(t *testing.T) {
	for _, args := range [][]string{{"--run-once"}, {"--health-check"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			recorder := &eventRecorder{}
			client := newFakeClient(nil, "")
			client.pingErr = errors.New("docker unavailable")
			notifier := &fakeNotifier{recorder: recorder}
			api := newFakeAPI(recorder)
			cmd := newTestCommand(t, testDeps(client, notifier, api, nil), args...)

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			require.NoError(t, cmd.ExecuteContext(ctx))
			require.GreaterOrEqual(t, client.pingCalls.Load(), int32(1))
			require.Equal(t, int32(1), client.closeCalls.Load())
			require.GreaterOrEqual(t, notifier.closeCalls.Load(), int32(1))
		})
	}
}

func TestMetricsOnlyAPIStartupMessage(t *testing.T) {
	origOut := log.StandardLogger().Out
	origLevel := log.StandardLogger().Level
	var buf bytes.Buffer
	log.SetOutput(&buf)
	log.SetLevel(log.InfoLevel)
	defer func() {
		log.SetOutput(origOut)
		log.SetLevel(origLevel)
	}()

	recorder := &eventRecorder{}
	client := newFakeClient(nil, "")
	notifier := &fakeNotifier{recorder: recorder}
	api := newFakeAPI(recorder)
	cmd := newTestCommand(t, testDeps(client, notifier, api, nil),
		"--schedule", "@every 1h",
		"--http-api-metrics",
		"--http-api-token", "token",
	)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, cmd.ExecuteContext(ctx))
	require.Contains(t, buf.String(), "The HTTP API is enabled at :8080.")
}

func TestNotifyUpgradeCommandRejectedWithGuidance(t *testing.T) {
	recorder := &eventRecorder{}
	client := newFakeClient(nil, "")
	notifier := &fakeNotifier{recorder: recorder}
	api := newFakeAPI(recorder)
	cmd := newTestCommand(t, testDeps(client, notifier, api, nil), "notify-upgrade", "--run-once")

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "notify-upgrade")
	require.Contains(t, err.Error(), "WATCHTOWER_NOTIFICATION_URL")
	require.Zero(t, client.listCalls.Load())
	require.Zero(t, notifier.closeCalls.Load())
}

func TestWaitForDockerReadyRetries(t *testing.T) {
	wrapped := &retryPingClient{fakeClient: newFakeClient(nil, ""), failures: 2}
	require.NoError(t, waitForDockerReady(context.Background(), wrapped))
	require.Equal(t, int32(3), wrapped.calls.Load())
}

type retryPingClient struct {
	*fakeClient
	failures int32
	calls    atomic.Int32
}

func (c *retryPingClient) Ping(context.Context) error {
	if c.calls.Add(1) <= c.failures {
		return errors.New("not ready")
	}
	return nil
}

func TestLegacyNotificationFlagAndEnvFailWithGuidance(t *testing.T) {
	recorder := &eventRecorder{}
	client := newFakeClient(nil, "")
	notifier := &fakeNotifier{recorder: recorder}
	api := newFakeAPI(recorder)
	deps := testDeps(client, notifier, api, nil)

	cmd := newTestCommand(t, deps, "--notifications", "slack")
	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "WATCHTOWER_NOTIFICATION_URL")
	require.Zero(t, notifier.closeCalls.Load())

	t.Setenv("WATCHTOWER_NOTIFICATIONS", "slack")
	cmd = newTestCommand(t, deps)
	err = cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "WATCHTOWER_NOTIFICATION_URL"))
}
