package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mrckndt/watchtower/internal/actions"
	"github.com/mrckndt/watchtower/internal/flags"
	"github.com/mrckndt/watchtower/internal/meta"
	"github.com/mrckndt/watchtower/pkg/api"
	apiMetrics "github.com/mrckndt/watchtower/pkg/api/metrics"
	"github.com/mrckndt/watchtower/pkg/api/update"
	"github.com/mrckndt/watchtower/pkg/container"
	"github.com/mrckndt/watchtower/pkg/filters"
	"github.com/mrckndt/watchtower/pkg/metrics"
	"github.com/mrckndt/watchtower/pkg/notifications"
	t "github.com/mrckndt/watchtower/pkg/types"
	"github.com/robfig/cron/v3"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	dockerReadinessTimeout        = 10 * time.Second
	dockerReadinessInitialBackoff = 100 * time.Millisecond
	dockerReadinessMaxBackoff     = time.Second
	apiReadinessTimeout           = 10 * time.Second
)

type apiServer interface {
	RegisterFunc(path string, fn http.HandlerFunc)
	RegisterHandler(path string, handler http.Handler)
	Start(block bool) error
	Done() <-chan struct{}
	Err() error
	Shutdown(ctx context.Context) error
}

type commandDeps struct {
	newClient   func(container.ClientOptions) (container.Client, error)
	newNotifier func(*cobra.Command) (t.Notifier, error)
	newAPI      func(token string) apiServer
	probeAPI    func(ctx context.Context, url string) error
}

func defaultDeps() commandDeps {
	return commandDeps{
		newClient:   container.NewClient,
		newNotifier: notifications.NewNotifier,
		newAPI: func(token string) apiServer {
			return api.New(token)
		},
		probeAPI: probeHTTPAPI,
	}
}

type application struct {
	deps commandDeps

	scheduleSpec      string
	cleanup           bool
	noRestart         bool
	noPull            bool
	monitorOnly       bool
	enableLabel       bool
	disableContainers []string
	notifier          t.Notifier
	timeout           time.Duration
	lifecycleHooks    bool
	rollingRestart    bool
	scope             string
	labelPrecedence   bool
	client            container.Client

	runOnce          bool
	enableUpdateAPI  bool
	enableMetricsAPI bool
	unblockHTTPAPI   bool
	apiToken         string
	healthCheck      bool
	noStartupMessage bool
}

var rootCmd = NewRootCommand()

// NewRootCommand creates the root command for watchtower
func NewRootCommand() *cobra.Command {
	return newRootCommand(defaultDeps())
}

func newRootCommand(deps commandDeps) *cobra.Command {
	app := &application{deps: deps}
	cmd := &cobra.Command{
		Use:   "watchtower",
		Short: "Automatically updates running Docker containers",
		Long: `
	Watchtower automatically updates running Docker containers whenever a new image is released.
	More information available at https://github.com/mrckndt/watchtower/.
	`,
		RunE:          app.run,
		PreRunE:       app.preRun,
		Args:          validatePositionalArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return addLegacyNotificationGuidance(err)
	})
	return cmd
}

func validatePositionalArgs(_ *cobra.Command, args []string) error {
	if slices.Contains(args, "notify-upgrade") {
		return fmt.Errorf("the notify-upgrade command has been removed; %s", flags.LegacyNotificationGuidance())
	}
	return nil
}

func init() {
	flags.SetDefaults()
	flags.RegisterDockerFlags(rootCmd)
	flags.RegisterSystemFlags(rootCmd)
	flags.RegisterNotificationFlags(rootCmd)
}

// Execute the root func and return any command error.
func Execute() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return rootCmd.ExecuteContext(ctx)
}

func addLegacyNotificationGuidance(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "unknown shorthand flag: 'n'") {
		return fmt.Errorf("%w: %s", err, flags.LegacyNotificationGuidance())
	}
	for field := range strings.FieldsSeq(msg) {
		if flags.IsLegacyNotificationFlag(field) {
			return fmt.Errorf("%w: %s", err, flags.LegacyNotificationGuidance())
		}
	}
	return err
}

func flagString(f *pflag.FlagSet, name string) (string, error) {
	value, err := f.GetString(name)
	if err != nil {
		return "", fmt.Errorf("get flag %q: %w", name, err)
	}
	return value, nil
}

func flagBool(f *pflag.FlagSet, name string) (bool, error) {
	value, err := f.GetBool(name)
	if err != nil {
		return false, fmt.Errorf("get flag %q: %w", name, err)
	}
	return value, nil
}

func flagStringSlice(f *pflag.FlagSet, name string) ([]string, error) {
	value, err := f.GetStringSlice(name)
	if err != nil {
		return nil, fmt.Errorf("get flag %q: %w", name, err)
	}
	return value, nil
}

// preRun is a lifecycle hook that runs before the command is executed.
func (app *application) preRun(cmd *cobra.Command, _ []string) error {
	f := cmd.PersistentFlags()
	if err := flags.ProcessFlagAliases(f); err != nil {
		return err
	}
	if err := flags.SetupLogging(f); err != nil {
		return fmt.Errorf("failed to initialize logging: %w", err)
	}

	scheduleSpec, err := flagString(f, "schedule")
	if err != nil {
		return err
	}
	app.scheduleSpec = scheduleSpec

	if err := flags.RejectLegacyNotificationEnv(); err != nil {
		return err
	}
	if err := flags.GetSecretsFromFiles(cmd); err != nil {
		return err
	}

	cleanup, noRestart, monitorOnly, timeout, err := flags.ReadFlags(cmd)
	if err != nil {
		return err
	}
	if timeout < 0 {
		return errors.New("please specify a positive value for timeout value")
	}
	app.cleanup = cleanup
	app.noRestart = noRestart
	app.monitorOnly = monitorOnly
	app.timeout = timeout

	enableLabel, err := flagBool(f, "label-enable")
	if err != nil {
		return err
	}
	disableContainers, err := flagStringSlice(f, "disable-containers")
	if err != nil {
		return err
	}
	lifecycleHooks, err := flagBool(f, "enable-lifecycle-hooks")
	if err != nil {
		return err
	}
	rollingRestart, err := flagBool(f, "rolling-restart")
	if err != nil {
		return err
	}
	scope, err := flagString(f, "scope")
	if err != nil {
		return err
	}
	labelPrecedence, err := flagBool(f, "label-take-precedence")
	if err != nil {
		return err
	}
	app.enableLabel = enableLabel
	app.disableContainers = disableContainers
	app.lifecycleHooks = lifecycleHooks
	app.rollingRestart = rollingRestart
	app.scope = scope
	app.labelPrecedence = labelPrecedence

	if scope != "" {
		log.Debugf(`Using scope %q`, scope)
	}

	noPull, err := flagBool(f, "no-pull")
	if err != nil {
		return err
	}
	includeStopped, err := flagBool(f, "include-stopped")
	if err != nil {
		return err
	}
	includeRestarting, err := flagBool(f, "include-restarting")
	if err != nil {
		return err
	}
	reviveStopped, err := flagBool(f, "revive-stopped")
	if err != nil {
		return err
	}
	removeVolumes, err := flagBool(f, "remove-volumes")
	if err != nil {
		return err
	}
	warnOnHeadPullFailed, err := flagString(f, "warn-on-head-failure")
	if err != nil {
		return err
	}
	app.noPull = noPull

	runOnce, err := flagBool(f, "run-once")
	if err != nil {
		return err
	}
	enableUpdateAPI, err := flagBool(f, "http-api-update")
	if err != nil {
		return err
	}
	enableMetricsAPI, err := flagBool(f, "http-api-metrics")
	if err != nil {
		return err
	}
	unblockHTTPAPI, err := flagBool(f, "http-api-periodic-polls")
	if err != nil {
		return err
	}
	apiToken, err := flagString(f, "http-api-token")
	if err != nil {
		return err
	}
	healthCheck, err := flagBool(f, "health-check")
	if err != nil {
		return err
	}
	noStartupMessage, err := flagBool(f, "no-startup-message")
	if err != nil {
		return err
	}
	app.runOnce = runOnce
	app.enableUpdateAPI = enableUpdateAPI
	app.enableMetricsAPI = enableMetricsAPI
	app.unblockHTTPAPI = unblockHTTPAPI
	app.apiToken = apiToken
	app.healthCheck = healthCheck
	app.noStartupMessage = noStartupMessage

	if monitorOnly && noPull {
		log.Warn("Using `WATCHTOWER_NO_PULL` and `WATCHTOWER_MONITOR_ONLY` simultaneously might lead to no action being taken at all. If this is intentional, you may safely ignore this message.")
	}

	if err := flags.EnvConfig(cmd); err != nil {
		return err
	}

	newClient, err := app.deps.newClient(container.ClientOptions{
		IncludeStopped:    includeStopped,
		ReviveStopped:     reviveStopped,
		RemoveVolumes:     removeVolumes,
		IncludeRestarting: includeRestarting,
		WarnOnHeadFailed:  container.WarningStrategy(warnOnHeadPullFailed),
	})
	if err != nil {
		return fmt.Errorf("error instantiating Docker client: %w", err)
	}

	notifier, err := app.deps.newNotifier(cmd)
	if err != nil {
		if closeErr := newClient.Close(); closeErr != nil {
			log.WithError(closeErr).Debug("Failed to close Docker client after notifier initialization failure")
		}
		return fmt.Errorf("failed to initialize notifier: %w", err)
	}
	app.client = newClient
	app.notifier = notifier
	app.notifier.AddLogHook()
	return nil
}

// run is the main execution flow of the command.
func (app *application) run(cmd *cobra.Command, names []string) (runErr error) {
	defer func() {
		metrics.CloseDefault()
		if app.notifier != nil {
			app.notifier.Close()
		}
		if app.client != nil {
			if err := app.client.Close(); err != nil {
				log.WithError(err).Debug("Failed to close Docker client")
			}
		}
	}()

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	if app.healthCheck {
		if err := app.runHealthCheck(ctx); err != nil {
			return cleanSignalCancellation(ctx, err)
		}
		return nil
	}

	if app.rollingRestart && app.monitorOnly {
		return errors.New("rolling restarts is not compatible with the global monitor only flag")
	}

	if err := awaitDockerClient(ctx, app.client); err != nil {
		return cleanSignalCancellation(ctx, err)
	}

	filter, filterDesc := filters.BuildFilter(names, app.disableContainers, app.enableLabel, app.scope)
	if err := actions.CheckForSanity(app.client, filter, app.rollingRestart); err != nil {
		return err
	}

	if app.runOnce {
		if err := app.writeStartupMessage(time.Time{}, filterDesc); err != nil {
			return err
		}
		_, err := app.runUpdatesWithNotifications(filter)
		return err
	}

	if err := actions.CheckForMultipleWatchtowerInstances(app.client, app.cleanup, app.scope); err != nil {
		return err
	}

	// The lock is shared between the scheduler and the HTTP API. It only allows one update to run at a time.
	updateLock := make(chan bool, 1)
	updateLock <- true

	httpAPI := app.deps.newAPI(app.apiToken)

	if app.enableUpdateAPI {
		updateHandler := update.New(func(images []string) {
			metric, err := app.runUpdatesWithNotifications(filters.FilterByImage(images, filter))
			if err != nil {
				log.WithError(err).Error("Update triggered by HTTP API failed")
			}
			if err := metrics.RegisterScan(metric); err != nil {
				log.WithError(err).Error("Failed to register scan metric")
			}
		}, updateLock)
		httpAPI.RegisterFunc(updateHandler.Path, updateHandler.Handle)
	}

	if app.enableMetricsAPI {
		metricsHandler, err := apiMetrics.New()
		if err != nil {
			return fmt.Errorf("failed to initialize metrics API: %w", err)
		}
		httpAPI.RegisterHandler(metricsHandler.Path, metricsHandler.Handle)
	}

	periodic := !app.enableUpdateAPI || app.unblockHTTPAPI
	var scheduler *cron.Cron
	var nextRun time.Time
	if periodic {
		scheduler = newCronScheduler()
		_, err := scheduler.AddFunc(app.scheduleSpec, func() {
			app.runScheduledUpdate(filter, updateLock, scheduler)
		})
		if err != nil {
			return fmt.Errorf("failed to schedule updates: %w", err)
		}
		entries := scheduler.Entries()
		if len(entries) > 0 {
			nextRun = entries[0].Schedule.Next(time.Now())
		}
	}

	// Send the startup message before the API and scheduler can start work.
	if err := app.writeStartupMessage(nextRun, filterDesc); err != nil {
		return err
	}

	if err := httpAPI.Start(false); err != nil {
		return fmt.Errorf("failed to start API: %w", err)
	}
	if scheduler != nil {
		scheduler.Start()
	}

	var apiDone <-chan struct{}
	if app.enableUpdateAPI || app.enableMetricsAPI {
		apiDone = httpAPI.Done()
	}

	var waitErr error
	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			waitErr = ctx.Err()
		} else {
			log.Info("Shutdown signal received")
		}
	case <-apiDone:
		waitErr = httpAPI.Err()
		if waitErr != nil {
			waitErr = fmt.Errorf("HTTP API stopped: %w", waitErr)
		}
	}

	if scheduler != nil {
		stopCtx := scheduler.Stop()
		<-stopCtx.Done()
	}

	// Stop accepting new API requests and drain an active HTTP-triggered update
	// without imposing a fixed shutdown deadline that would turn a clean signal
	// into a failed exit.
	if err := httpAPI.Shutdown(context.Background()); err != nil {
		if waitErr == nil {
			waitErr = fmt.Errorf("failed to shut down API: %w", err)
		}
	}

	// Wait for any active update to finish.
	<-updateLock

	if app.notifier != nil {
		app.notifier.Close()
	}
	return waitErr
}

func (app *application) runScheduledUpdate(filter t.Filter, lock chan bool, scheduler *cron.Cron) {
	select {
	case v := <-lock:
		defer func() { lock <- v }()
		metric, err := app.runUpdatesWithNotifications(filter)
		if err != nil {
			log.WithError(err).Error("Scheduled update failed")
		}
		if err := metrics.RegisterScan(metric); err != nil {
			log.WithError(err).Error("Failed to register scan metric")
		}
	default:
		if err := metrics.RegisterScan(nil); err != nil {
			log.WithError(err).Error("Failed to register skipped scan metric")
		}
		log.Debug("Skipped another update already running.")
	}

	entries := scheduler.Entries()
	if len(entries) > 0 && !entries[0].Next.IsZero() {
		log.Debug("Scheduled next run: " + entries[0].Next.String())
	}
}

func cleanSignalCancellation(ctx context.Context, err error) error {
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		log.Info("Shutdown signal received")
		return nil
	}
	return err
}

func awaitDockerClient(ctx context.Context, client container.Client) error {
	readyCtx, cancel := context.WithTimeout(ctx, dockerReadinessTimeout)
	defer cancel()
	return waitForDockerReady(readyCtx, client)
}

func waitForDockerReady(ctx context.Context, client container.Client) error {
	backoff := dockerReadinessInitialBackoff
	var lastErr error
	for {
		if err := client.Ping(ctx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("docker daemon not ready: %w", errors.Join(lastErr, ctx.Err()))
		case <-timer.C:
		}
		backoff *= 2
		if backoff > dockerReadinessMaxBackoff {
			backoff = dockerReadinessMaxBackoff
		}
	}
}

func (app *application) runHealthCheck(ctx context.Context) error {
	if os.Getpid() == 1 {
		return errors.New("the health check flag should never be passed to the main watchtower container process")
	}
	if err := awaitDockerClient(ctx, app.client); err != nil {
		return err
	}
	if !app.enableUpdateAPI && !app.enableMetricsAPI {
		return nil
	}
	if app.apiToken == "" {
		return errors.New("api token is empty or has not been set. exiting")
	}
	path := "/v1/update"
	if app.enableMetricsAPI {
		path = "/v1/metrics"
	}
	probeCtx, cancel := context.WithTimeout(ctx, apiReadinessTimeout)
	defer cancel()
	if err := app.deps.probeAPI(probeCtx, "http://127.0.0.1:8080"+path); err != nil {
		return fmt.Errorf("HTTP API readiness probe failed: %w", err)
	}
	return nil
}

func probeHTTPAPI(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: apiReadinessTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.WithError(closeErr).Debug("Failed to close API readiness response body")
		}
	}()
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20)); err != nil {
		return err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("unexpected status %s", resp.Status)
	}
	return nil
}

func formatDuration(d time.Duration) string {
	sb := strings.Builder{}

	hours := int64(d.Hours())
	minutes := int64(math.Mod(d.Minutes(), 60))
	seconds := int64(math.Mod(d.Seconds(), 60))

	if hours == 1 {
		sb.WriteString("1 hour")
	} else if hours != 0 {
		sb.WriteString(strconv.FormatInt(hours, 10))
		sb.WriteString(" hours")
	}

	if hours != 0 && (seconds != 0 || minutes != 0) {
		sb.WriteString(", ")
	}

	if minutes == 1 {
		sb.WriteString("1 minute")
	} else if minutes != 0 {
		sb.WriteString(strconv.FormatInt(minutes, 10))
		sb.WriteString(" minutes")
	}

	if minutes != 0 && (seconds != 0) {
		sb.WriteString(", ")
	}

	if seconds == 1 {
		sb.WriteString("1 second")
	} else if seconds != 0 || (hours == 0 && minutes == 0) {
		sb.WriteString(strconv.FormatInt(seconds, 10))
		sb.WriteString(" seconds")
	}

	return sb.String()
}

func (app *application) writeStartupMessage(sched time.Time, filtering string) error {
	var startupLog *log.Entry
	if app.noStartupMessage {
		startupLog = notifications.LocalLog
	} else {
		startupLog = log.NewEntry(log.StandardLogger())
		// Batch up startup messages to send them as a single notification
		app.notifier.StartNotification()
	}

	startupLog.Info("Watchtower ", meta.Version)

	notifierNames := app.notifier.GetNames()
	if len(notifierNames) > 0 {
		startupLog.Info("Using notifications: " + strings.Join(notifierNames, ", "))
	} else {
		startupLog.Info("Using no notifications")
	}

	startupLog.Info(filtering)

	if !sched.IsZero() {
		until := formatDuration(time.Until(sched))
		startupLog.Info("Scheduling first run: " + sched.Format("2006-01-02 15:04:05 -0700 MST"))
		startupLog.Info("Note that the first check will be performed in " + until)
	} else if app.runOnce {
		startupLog.Info("Running a one time update.")
	} else {
		startupLog.Info("Periodic runs are not enabled.")
	}

	if app.enableUpdateAPI || app.enableMetricsAPI {
		startupLog.Info("The HTTP API is enabled at :8080.")
	}

	if !app.noStartupMessage {
		// Send the queued up startup messages, not including the trace warning below (to make sure it's noticed)
		if err := app.notifier.SendNotification(nil); err != nil {
			return fmt.Errorf("failed to send startup notification: %w", err)
		}
	}

	if log.IsLevelEnabled(log.TraceLevel) {
		startupLog.Warn("Trace level enabled: log will include sensitive information as credentials and tokens")
	}

	return nil
}

func newCronScheduler() *cron.Cron {
	return cron.New(cron.WithSeconds())
}

func (app *application) runUpdatesWithNotifications(filter t.Filter) (*metrics.Metric, error) {
	app.notifier.StartNotification()
	updateParams := t.UpdateParams{
		Filter:          filter,
		Cleanup:         app.cleanup,
		NoRestart:       app.noRestart,
		Timeout:         app.timeout,
		MonitorOnly:     app.monitorOnly,
		LifecycleHooks:  app.lifecycleHooks,
		RollingRestart:  app.rollingRestart,
		LabelPrecedence: app.labelPrecedence,
		NoPull:          app.noPull,
	}
	result, err := actions.Update(app.client, updateParams)
	if err != nil {
		log.WithError(err).Error("Update failed")
	}
	if sendErr := app.notifier.SendNotification(result); sendErr != nil {
		log.WithError(sendErr).Error("Failed to send notification")
	}
	metricResults := metrics.NewMetric(result)
	notifications.LocalLog.WithFields(log.Fields{
		"Scanned": metricResults.Scanned,
		"Updated": metricResults.Updated,
		"Failed":  metricResults.Failed,
	}).Info("Session done")
	if err != nil {
		return metricResults, err
	}
	return metricResults, nil
}
