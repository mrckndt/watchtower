package notifications_test

import (
	"testing"
	"time"

	"github.com/mrckndt/watchtower/cmd"
	"github.com/mrckndt/watchtower/internal/flags"
	"github.com/mrckndt/watchtower/pkg/notifications"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func newNotificationCommand(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	command := cmd.NewRootCommand()
	flags.RegisterNotificationFlags(command)
	require.NoError(t, command.ParseFlags(args))
	return command
}

func TestNewNotifierGenericConfiguration(t *testing.T) {
	command := newNotificationCommand(t,
		"--notifications-level", "debug",
		"--notifications-delay", "1",
		"--notifications-hostname", "test.host",
		"--notification-title-tag", "PREFIX",
		"--notification-url", "logger://",
		"--notification-template", "{{ .Title }}",
		"--notification-report",
		"--notification-log-stdout",
	)

	notifier, err := notifications.NewNotifier(command)
	require.NoError(t, err)
	require.Equal(t, []string{"logger"}, notifier.GetNames())
	notifier.Close()
	notifier.Close()
}

func TestNewNotifierWithoutURLs(t *testing.T) {
	command := newNotificationCommand(t)
	notifier, err := notifications.NewNotifier(command)
	require.NoError(t, err)
	require.Empty(t, notifier.GetNames())
	notifier.Close()
}

func TestNewNotifierRejectsInvalidLevel(t *testing.T) {
	command := newNotificationCommand(t, "--notifications-level", "invalid-level")
	notifier, err := notifications.NewNotifier(command)
	require.Error(t, err)
	require.Nil(t, notifier)
}

func TestGetTemplateData(t *testing.T) {
	t.Run("hostname override", func(t *testing.T) {
		command := newNotificationCommand(t, "--notifications-hostname", "test.host")
		data, err := notifications.GetTemplateData(command)
		require.NoError(t, err)
		require.Equal(t, "Watchtower updates on test.host", data.Title)
	})

	t.Run("title tag", func(t *testing.T) {
		command := newNotificationCommand(t, "--notification-title-tag", "PREFIX")
		data, err := notifications.GetTemplateData(command)
		require.NoError(t, err)
		require.Contains(t, data.Title, "[PREFIX]")
	})

	t.Run("skip title", func(t *testing.T) {
		command := newNotificationCommand(t, "--notification-skip-title")
		data, err := notifications.GetTemplateData(command)
		require.NoError(t, err)
		require.Empty(t, data.Title)
	})
}

func TestGetTitleDefault(t *testing.T) {
	require.Equal(t, "Watchtower updates", notifications.GetTitle("", ""))
}

func TestGetDelay(t *testing.T) {
	command := newNotificationCommand(t)
	delay, err := notifications.GetDelay(command)
	require.NoError(t, err)
	require.Equal(t, time.Duration(0), delay)

	command = newNotificationCommand(t, "--notifications-delay", "5")
	delay, err = notifications.GetDelay(command)
	require.NoError(t, err)
	require.Equal(t, 5*time.Second, delay)
}
