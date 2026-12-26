package notifications

import (
	"bytes"
	"sync"
	"testing"
	"time"

	"github.com/containrrr/shoutrrr/pkg/types"
	"github.com/mrckndt/watchtower/internal/actions/mocks"
	s "github.com/mrckndt/watchtower/pkg/session"
	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

type recordingRouter struct {
	mu       sync.Mutex
	messages []string
	block    chan struct{}
	started  chan struct{}
	sent     chan struct{}
}

func (r *recordingRouter) Send(message string, _ *types.Params) []error {
	if r.started != nil {
		close(r.started)
	}
	if r.block != nil {
		<-r.block
	}
	r.mu.Lock()
	r.messages = append(r.messages, message)
	r.mu.Unlock()
	if r.sent != nil {
		close(r.sent)
	}
	return nil
}

func (r *recordingRouter) allMessages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.messages...)
}

type gatedRouter struct {
	mu       sync.Mutex
	messages []string
	started  chan struct{}
	release  chan struct{}
}

func (r *gatedRouter) Send(message string, _ *types.Params) []error {
	r.started <- struct{}{}
	<-r.release
	r.mu.Lock()
	r.messages = append(r.messages, message)
	r.mu.Unlock()
	return nil
}

func (r *gatedRouter) allMessages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.messages...)
}

func waitGatedSend(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("router did not start sending")
	}
}

func TestNotificationTemplates(t *testing.T) {
	t.Run("simple default template", func(t *testing.T) {
		data := Data{Entries: []*log.Entry{{Message: "foo bar"}}}
		expectTemplated(t, "", true, data, "foo bar\n")
	})

	t.Run("simple custom template", func(t *testing.T) {
		tplString := `{{range .}}{{.Level}}: {{.Message}}{{println}}{{end}}`
		data := Data{Entries: []*log.Entry{{Level: log.InfoLevel, Message: "foo bar"}}}
		expectTemplated(t, tplString, true, data, "info: foo bar\n")
	})

	t.Run("invalid custom template falls back to default", func(t *testing.T) {
		tpl, err := getShoutrrrTemplate(`{{ intentionalSyntaxError`, true)
		require.Error(t, err)
		require.NotNil(t, tpl)
		notifier := &shoutrrrTypeNotifier{template: tpl, simpleTemplate: true}
		msg, err := notifier.buildMessage(Data{Entries: []*log.Entry{{Message: "foo bar"}}})
		require.NoError(t, err)
		require.Equal(t, "foo bar\n", msg)
	})

	t.Run("template functions", func(t *testing.T) {
		entries := Data{Entries: []*log.Entry{{Message: "foo bar"}}}
		expectTemplated(t, `{{range .}}{{ .Message | ToUpper }}{{end}}`, true, entries, "FOO BAR")
		expectTemplated(t, `{{range .}}{{ .Message | ToLower }}{{end}}`, true, entries, "foo bar")
		expectTemplated(t, `{{range .}}{{ .Message | Title }}{{end}}`, true, entries, "Foo Bar")
	})

	t.Run("all fresh report produces empty message", func(t *testing.T) {
		expectTemplated(t, "", false, mockDataFromStates(s.FreshState), "")
	})

	t.Run("report default template", func(t *testing.T) {
		expected := `4 Scanned, 2 Updated, 1 Failed
- updt1 (mock/updt1:latest): 01d110000000 updated to d0a110000000
- updt2 (mock/updt2:latest): 01d120000000 updated to d0a120000000
- frsh1 (mock/frsh1:latest): Fresh
- skip1 (mock/skip1:latest): Skipped: unpossible
- fail1 (mock/fail1:latest): Failed: accidentally the whole container`
		data := mockDataFromStates(s.UpdatedState, s.FreshState, s.FailedState, s.SkippedState, s.UpdatedState)
		expectTemplated(t, "", false, data, expected)
	})

	t.Run("report template fields", func(t *testing.T) {
		data := mockDataFromStates(s.UpdatedState)
		expectTemplated(t, `{{ .Title }}`, false, data, "Watchtower updates on Mock")
		expectTemplated(t, `{{ .Host }}`, false, data, "Mock")
	})

	t.Run("nil report uses simple entries", func(t *testing.T) {
		data := Data{Entries: []*log.Entry{
			{Message: "The situation is under control"},
			{Message: "All the smoke might be covering up some problems"},
			{Message: "Turns out everything is on fire"},
		}}
		expected := "The situation is under control\nAll the smoke might be covering up some problems\nTurns out everything is on fire\n"
		expectTemplated(t, "", false, data, expected)
	})

	t.Run("porcelain common template", func(t *testing.T) {
		data := mockDataFromStates(s.UpdatedState)
		expectTemplated(t, "porcelain.v1.summary-no-log", false, data, "updt1 (mock/updt1:latest): Updated\n")
	})
}

func TestNotificationBatchAndClose(t *testing.T) {
	t.Run("no queued messages sends nothing", func(t *testing.T) {
		router := &recordingRouter{}
		notifier := testNotifier(t, router, "", true)
		notifier.StartNotification()
		require.NoError(t, notifier.SendNotification(nil))
		notifier.Close()
		require.Empty(t, router.allMessages())
	})

	t.Run("queued messages are sent and close waits", func(t *testing.T) {
		router := &recordingRouter{
			block:   make(chan struct{}),
			started: make(chan struct{}),
			sent:    make(chan struct{}),
		}
		notifier := testNotifier(t, router, "", true)
		notifier.StartNotification()
		require.NoError(t, notifier.Fire(&log.Entry{Message: "foo bar"}))
		require.NoError(t, notifier.SendNotification(nil))

		select {
		case <-router.started:
		case <-time.After(time.Second):
			t.Fatal("router did not start sending")
		}
		close(router.block)
		notifier.Close()
		notifier.Close()
		require.Equal(t, []string{"foo bar\n"}, router.allMessages())
	})

	t.Run("close without log hook is safe and idempotent", func(t *testing.T) {
		router := &recordingRouter{}
		notifier := testNotifier(t, router, "", true)
		require.NoError(t, notifier.Fire(&log.Entry{Message: "direct"}))
		notifier.Close()
		notifier.Close()
		require.Equal(t, []string{"direct\n"}, router.allMessages())
	})

	t.Run("template errors are synchronous and do not send partial output", func(t *testing.T) {
		router := &recordingRouter{}
		tpl, err := getShoutrrrTemplate(`{{ .Title }}{{ . | ToJSON }}`, false)
		require.NoError(t, err)
		notifier := &shoutrrrTypeNotifier{
			template:       tpl,
			simpleTemplate: false,
			Router:         router,
			data:           StaticData{Title: "partial"},
			params:         &types.Params{},
			done:           make(chan struct{}),
		}

		origOut := log.StandardLogger().Out
		var buf bytes.Buffer
		log.SetOutput(&buf)
		defer log.SetOutput(origOut)

		entry := &log.Entry{Message: "bad", Data: map[string]any{"unsupported": make(chan int)}}
		err = notifier.Fire(entry)
		require.Error(t, err)
		require.Contains(t, buf.String(), "Notification template error")
		require.Empty(t, router.allMessages())
		notifier.Close()
	})

	t.Run("concurrent fire and close is race free", func(t *testing.T) {
		router := &recordingRouter{}
		notifier := testNotifier(t, router, "", true)

		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				_ = notifier.Fire(&log.Entry{Message: "concurrent"})
			})
		}
		wg.Go(func() {
			notifier.Close()
		})
		wg.Wait()
		notifier.Close()
	})

	t.Run("full queue blocks enqueue until worker drains", func(t *testing.T) {
		router := &gatedRouter{
			started: make(chan struct{}, 4),
			release: make(chan struct{}),
		}
		notifier := testNotifier(t, router, "", true)
		t.Cleanup(func() {
			close(router.release)
			notifier.Close()
		})

		require.NoError(t, notifier.enqueue("one"))
		waitGatedSend(t, router.started)
		require.NoError(t, notifier.enqueue("two"))

		third := make(chan error, 1)
		go func() {
			third <- notifier.enqueue("three")
		}()
		select {
		case err := <-third:
			t.Fatalf("enqueue returned while queue was full: %v", err)
		case <-time.After(100 * time.Millisecond):
		}

		router.release <- struct{}{}
		waitGatedSend(t, router.started)
		select {
		case err := <-third:
			require.NoError(t, err)
		case <-time.After(time.Second):
			t.Fatal("enqueue did not resume after queue drained")
		}

		router.release <- struct{}{}
		waitGatedSend(t, router.started)
		router.release <- struct{}{}
		notifier.Close()
		require.Equal(t, []string{"one", "two", "three"}, router.allMessages())
	})

	t.Run("close releases blocked enqueue without queueing", func(t *testing.T) {
		router := &gatedRouter{
			started: make(chan struct{}, 4),
			release: make(chan struct{}),
		}
		notifier := testNotifier(t, router, "", true)
		t.Cleanup(func() {
			close(router.release)
			notifier.Close()
		})

		require.NoError(t, notifier.enqueue("one"))
		waitGatedSend(t, router.started)
		require.NoError(t, notifier.enqueue("two"))

		third := make(chan error, 1)
		go func() {
			third <- notifier.enqueue("three")
		}()
		select {
		case err := <-third:
			t.Fatalf("enqueue returned while queue was full: %v", err)
		case <-time.After(100 * time.Millisecond):
		}

		closed := make(chan struct{})
		go func() {
			notifier.Close()
			close(closed)
		}()
		select {
		case err := <-third:
			require.NoError(t, err)
		case <-time.After(time.Second):
			t.Fatal("close did not release blocked enqueue")
		}

		router.release <- struct{}{}
		waitGatedSend(t, router.started)
		router.release <- struct{}{}
		select {
		case <-closed:
		case <-time.After(time.Second):
			t.Fatal("close did not finish after queue drained")
		}
		require.Equal(t, []string{"one", "two"}, router.allMessages())
	})
}

func TestAddLogHook(t *testing.T) {
	setup := func(t *testing.T) (*log.Logger, *shoutrrrTypeNotifier) {
		t.Helper()
		logger := log.StandardLogger()
		originalHooks := logger.ReplaceHooks(make(log.LevelHooks))
		t.Cleanup(func() {
			logger.ReplaceHooks(originalHooks)
		})

		notifier, err := createNotifier([]string{}, log.DebugLevel, "", true, StaticData{}, false, 0)
		require.NoError(t, err)
		t.Cleanup(notifier.Close)
		return logger, notifier
	}

	t.Run("registers hook once and starts worker", func(t *testing.T) {
		logger, notifier := setup(t)
		level := log.DebugLevel
		hooksBefore := len(logger.Hooks[level])
		notifier.AddLogHook()
		require.Len(t, logger.Hooks[level], hooksBefore+1)
		require.Contains(t, logger.Hooks[level], log.Hook(notifier))

		notifier.mu.Lock()
		started := notifier.workerStarted
		receiving := notifier.receiving
		done := notifier.done
		notifier.mu.Unlock()
		require.True(t, started)
		require.True(t, receiving)
		require.NotNil(t, done)
	})

	t.Run("ignores duplicate calls", func(t *testing.T) {
		logger, notifier := setup(t)
		level := log.DebugLevel
		notifier.AddLogHook()
		hooksAfterFirst := len(logger.Hooks[level])
		notifier.AddLogHook()
		require.Len(t, logger.Hooks[level], hooksAfterFirst)
		require.Contains(t, logger.Hooks[level], log.Hook(notifier))
	})
}

func TestEmptyTitleLeavesParamUnset(t *testing.T) {
	notifier, err := createNotifier([]string{"logger://"}, log.DebugLevel, "", true, StaticData{
		Host:  "test.host",
		Title: "",
	}, false, 0)
	require.NoError(t, err)
	t.Cleanup(notifier.Close)

	_, found := notifier.params.Title()
	require.False(t, found)
}

func TestJSONTemplateErrorsPropagate(t *testing.T) {
	tpl, err := getShoutrrrTemplate("json.v1", false)
	require.NoError(t, err)
	notifier := &shoutrrrTypeNotifier{template: tpl}
	data := Data{
		Title: "Mock",
		Host:  "Mock",
		Entries: []*log.Entry{{
			Level:   log.InfoLevel,
			Message: "foo Bar",
			Data:    map[string]any{"unsupported": make(chan int)},
		}},
	}
	msg, err := notifier.buildMessage(data)
	require.Error(t, err)
	require.Empty(t, msg)
}

func testNotifier(t *testing.T, router router, tplString string, simple bool) *shoutrrrTypeNotifier {
	t.Helper()
	tpl, err := getShoutrrrTemplate(tplString, simple)
	require.NoError(t, err)
	return &shoutrrrTypeNotifier{
		template:       tpl,
		simpleTemplate: simple,
		Router:         router,
		params:         &types.Params{},
		done:           make(chan struct{}),
	}
}

func mockDataFromStates(states ...s.State) Data {
	hostname := "Mock"
	return Data{
		Entries: []*log.Entry{{Level: log.InfoLevel, Message: "foo Bar"}},
		Report:  mocks.CreateMockProgressReport(states...),
		Title:   GetTitle(hostname, ""),
		Host:    hostname,
	}
}

func expectTemplated(t *testing.T, tplString string, simple bool, data Data, expected string) {
	t.Helper()
	tpl, err := getShoutrrrTemplate(tplString, simple)
	require.NoError(t, err)
	notifier := &shoutrrrTypeNotifier{template: tpl, simpleTemplate: simple}
	msg, err := notifier.buildMessage(data)
	require.NoError(t, err)
	require.Equal(t, expected, msg)
}
