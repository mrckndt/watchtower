package notifications

import (
	"bytes"
	"errors"
	"fmt"
	stdlog "log"
	"os"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/containrrr/shoutrrr"
	"github.com/containrrr/shoutrrr/pkg/types"
	"github.com/mrckndt/watchtower/pkg/notifications/templates"
	t "github.com/mrckndt/watchtower/pkg/types"
	log "github.com/sirupsen/logrus"
)

// LocalLog is a logrus logger that does not send entries as notifications
var LocalLog = log.WithField("notify", "no")

const queueCapacity = 1

type router interface {
	Send(message string, params *types.Params) []error
}

// Implements Notifier, logrus.Hook
type shoutrrrTypeNotifier struct {
	Urls           []string
	Router         router
	logLevel       log.Level
	template       *template.Template
	simpleTemplate bool
	params         *types.Params
	data           StaticData
	delay          time.Duration

	mu            sync.Mutex
	cond          *sync.Cond
	queue         []string
	entries       []*log.Entry
	receiving     bool
	workerStarted bool
	closed        bool
	done          chan struct{}
	closeOnce     sync.Once
}

// GetScheme returns the scheme part of a Shoutrrr URL
func GetScheme(url string) string {
	schemeEnd := strings.Index(url, ":")
	if schemeEnd <= 0 {
		return "invalid"
	}
	return url[:schemeEnd]
}

// GetNames returns a list of notification services that has been added
func (n *shoutrrrTypeNotifier) GetNames() []string {
	names := make([]string, len(n.Urls))
	for i, u := range n.Urls {
		names[i] = GetScheme(u)
	}
	return names
}

// AddLogHook adds the notifier as a receiver of log messages and starts the worker goroutine.
func (n *shoutrrrTypeNotifier) AddLogHook() {
	n.mu.Lock()
	if n.receiving || n.closed {
		n.mu.Unlock()
		return
	}
	n.receiving = true
	n.ensureWorkerLocked()
	n.mu.Unlock()
	log.AddHook(n)
}

func createNotifier(urls []string, level log.Level, tplString string, simpleTemplate bool, data StaticData, stdout bool, delay time.Duration) (*shoutrrrTypeNotifier, error) {
	tpl, err := getShoutrrrTemplate(tplString, simpleTemplate)
	if err != nil {
		log.Errorf("Could not use configured notification template: %s. Using default template", err)
	}
	if tpl == nil {
		return nil, fmt.Errorf("initialize notification template: %w", err)
	}

	var logger types.StdLogger
	if stdout {
		logger = stdlog.New(os.Stdout, ``, 0)
	} else {
		logger = stdlog.New(log.StandardLogger().WriterLevel(log.TraceLevel), "Shoutrrr: ", 0)
	}
	r, err := shoutrrr.NewSender(logger, urls...)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize Shoutrrr notifications: %w", err)
	}

	params := &types.Params{}
	if data.Title != "" {
		params.SetTitle(data.Title)
	}

	return &shoutrrrTypeNotifier{
		Urls:           urls,
		Router:         r,
		logLevel:       level,
		template:       tpl,
		simpleTemplate: simpleTemplate,
		data:           data,
		params:         params,
		delay:          delay,
		done:           make(chan struct{}),
	}, nil
}

func (n *shoutrrrTypeNotifier) ensureWorkerLocked() {
	if n.workerStarted {
		return
	}
	if n.cond == nil {
		n.cond = sync.NewCond(&n.mu)
	}
	if n.done == nil {
		n.done = make(chan struct{})
	}
	n.workerStarted = true
	go func() {
		defer close(n.done)
		n.sendNotifications()
	}()
}

func (n *shoutrrrTypeNotifier) sendNotifications() {
	for {
		n.mu.Lock()
		for len(n.queue) == 0 && !n.closed {
			n.cond.Wait()
		}
		if len(n.queue) == 0 && n.closed {
			n.mu.Unlock()
			return
		}
		msg := n.queue[0]
		n.queue = n.queue[1:]
		n.cond.Broadcast()
		n.mu.Unlock()

		if n.delay > 0 {
			timer := time.NewTimer(n.delay)
			<-timer.C
		}
		if n.Router == nil {
			continue
		}
		errs := n.Router.Send(msg, n.params)
		for i, err := range errs {
			if err != nil {
				scheme := "unknown"
				if i < len(n.Urls) {
					scheme = GetScheme(n.Urls[i])
				}
				// Use fmt so it doesn't trigger another notification.
				LocalLog.WithFields(log.Fields{
					"service": scheme,
					"index":   i,
				}).WithError(err).Error("Failed to send shoutrrr notification")
			}
		}
	}
}

func (n *shoutrrrTypeNotifier) buildMessage(data Data) (string, error) {
	var body bytes.Buffer
	var templateData any = data
	if n.simpleTemplate {
		templateData = data.Entries
	}
	if err := n.template.Execute(&body, templateData); err != nil {
		return "", err
	}

	return body.String(), nil
}

func (n *shoutrrrTypeNotifier) sendEntries(entries []*log.Entry, report t.Report) error {
	msg, err := n.buildMessage(Data{StaticData: n.data, Entries: entries, Report: report})
	if err != nil {
		LocalLog.WithError(err).Error("Notification template error")
		return err
	}

	if msg == "" {
		if len(n.Urls) > 1 {
			LocalLog.Info("Skipping notification due to empty message")
		}
		return nil
	}
	return n.enqueue(msg)
}

func (n *shoutrrrTypeNotifier) enqueue(msg string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return nil
	}
	n.ensureWorkerLocked()
	for len(n.queue) >= queueCapacity && !n.closed {
		n.cond.Wait()
	}
	if n.closed {
		return nil
	}
	n.queue = append(n.queue, msg)
	n.cond.Broadcast()
	return nil
}

// StartNotification begins queueing up messages to send them as a batch
func (n *shoutrrrTypeNotifier) StartNotification() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	if n.entries == nil {
		n.entries = make([]*log.Entry, 0, 10)
	}
}

// SendNotification sends the queued up messages as a notification
func (n *shoutrrrTypeNotifier) SendNotification(report t.Report) error {
	n.mu.Lock()
	entries := n.entries
	n.entries = nil
	n.mu.Unlock()
	return n.sendEntries(entries, report)
}

// Close prevents further messages from being queued and waits until all the currently queued up messages have been sent
func (n *shoutrrrTypeNotifier) Close() {
	n.closeOnce.Do(func() {
		n.mu.Lock()
		n.closed = true
		started := n.workerStarted
		done := n.done
		if n.cond != nil {
			n.cond.Broadcast()
		}
		n.mu.Unlock()

		if started && done != nil {
			// Use fmt so it doesn't trigger another notification.
			LocalLog.Info("Waiting for the notification goroutine to finish")
			<-done
		}
	})
}

// Levels return what log levels trigger notifications
func (n *shoutrrrTypeNotifier) Levels() []log.Level {
	return log.AllLevels[:n.logLevel+1]
}

// Fire is the hook that logrus calls on a new log message
func (n *shoutrrrTypeNotifier) Fire(entry *log.Entry) error {
	if entry == nil || entry.Data["notify"] == "no" {
		// Skip logging if explicitly tagged as non-notify
		return nil
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	if n.entries != nil {
		n.entries = append(n.entries, entry)
		n.mu.Unlock()
		return nil
	}
	n.mu.Unlock()
	// Log output generated outside a cycle is sent immediately.
	return n.sendEntries([]*log.Entry{entry}, nil)
}

func getShoutrrrTemplate(tplString string, simpleTemplate bool) (*template.Template, error) {
	tplBase := template.New("").Funcs(templates.Funcs)

	if builtin, found := commonTemplates[tplString]; found {
		log.WithField(`template`, tplString).Debug(`Using common template`)
		tplString = builtin
	}

	var parseErr error
	if tplString != "" {
		tpl, err := tplBase.Parse(tplString)
		if err == nil {
			return tpl, nil
		}
		parseErr = err
	}

	defaultKey := `default`
	if simpleTemplate {
		defaultKey = `default-simple`
	}
	tpl, err := tplBase.Parse(commonTemplates[defaultKey])
	if err != nil {
		return nil, errors.Join(parseErr, fmt.Errorf("parse default notification template: %w", err))
	}
	return tpl, parseErr
}
