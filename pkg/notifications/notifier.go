package notifications

import (
	"fmt"
	"os"
	"strings"
	"time"

	ty "github.com/mrckndt/watchtower/pkg/types"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

// NewNotifier creates and returns a new Notifier, using global configuration.
func NewNotifier(c *cobra.Command) (ty.Notifier, error) {
	f := c.PersistentFlags()

	level, err := f.GetString("notifications-level")
	if err != nil {
		return nil, fmt.Errorf("get notifications-level flag: %w", err)
	}
	logLevel, err := log.ParseLevel(level)
	if err != nil {
		return nil, fmt.Errorf("notifications invalid log level: %w", err)
	}

	reportTemplate, err := f.GetBool("notification-report")
	if err != nil {
		return nil, fmt.Errorf("get notification-report flag: %w", err)
	}
	stdout, err := f.GetBool("notification-log-stdout")
	if err != nil {
		return nil, fmt.Errorf("get notification-log-stdout flag: %w", err)
	}
	tplString, err := f.GetString("notification-template")
	if err != nil {
		return nil, fmt.Errorf("get notification-template flag: %w", err)
	}
	urls, err := f.GetStringArray("notification-url")
	if err != nil {
		return nil, fmt.Errorf("get notification-url flag: %w", err)
	}

	data, err := GetTemplateData(c)
	if err != nil {
		return nil, err
	}
	delay, err := GetDelay(c)
	if err != nil {
		return nil, err
	}

	return createNotifier(urls, logLevel, tplString, !reportTemplate, data, stdout, delay)
}

// GetDelay returns the configured notification delay.
func GetDelay(c *cobra.Command) (time.Duration, error) {
	delay, err := c.PersistentFlags().GetInt("notifications-delay")
	if err != nil {
		return 0, fmt.Errorf("get notifications-delay flag: %w", err)
	}
	if delay > 0 {
		return time.Duration(delay) * time.Second, nil
	}
	return 0, nil
}

// GetTitle formats the title based on the passed hostname and tag
func GetTitle(hostname string, tag string) string {
	tb := strings.Builder{}

	if tag != "" {
		tb.WriteRune('[')
		tb.WriteString(tag)
		tb.WriteRune(']')
		tb.WriteRune(' ')
	}

	tb.WriteString("Watchtower updates")

	if hostname != "" {
		tb.WriteString(" on ")
		tb.WriteString(hostname)
	}

	return tb.String()
}

// GetTemplateData populates the static notification data from flags and environment
func GetTemplateData(c *cobra.Command) (StaticData, error) {
	f := c.PersistentFlags()

	hostname, err := f.GetString("notifications-hostname")
	if err != nil {
		return StaticData{}, fmt.Errorf("get notifications-hostname flag: %w", err)
	}
	if hostname == "" {
		hostname, err = os.Hostname()
		if err != nil {
			log.WithError(err).Warn("Could not determine hostname for notification title")
			hostname = ""
		}
	}

	title := ""
	skip, err := f.GetBool("notification-skip-title")
	if err != nil {
		return StaticData{}, fmt.Errorf("get notification-skip-title flag: %w", err)
	}
	if !skip {
		tag, err := f.GetString("notification-title-tag")
		if err != nil {
			return StaticData{}, fmt.Errorf("get notification-title-tag flag: %w", err)
		}
		title = GetTitle(hostname, tag)
	}

	return StaticData{
		Host:  hostname,
		Title: title,
	}, nil
}
