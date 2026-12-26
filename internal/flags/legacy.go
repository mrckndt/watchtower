package flags

import (
	"fmt"
	"os"
	"strings"
)

var legacyNotificationEnvVars = []string{
	"WATCHTOWER_NOTIFICATIONS",
	"WATCHTOWER_NOTIFICATION_EMAIL_FROM",
	"WATCHTOWER_NOTIFICATION_EMAIL_TO",
	"WATCHTOWER_NOTIFICATION_EMAIL_DELAY",
	"WATCHTOWER_NOTIFICATION_EMAIL_SERVER",
	"WATCHTOWER_NOTIFICATION_EMAIL_SERVER_PORT",
	"WATCHTOWER_NOTIFICATION_EMAIL_SERVER_TLS_SKIP_VERIFY",
	"WATCHTOWER_NOTIFICATION_EMAIL_SERVER_USER",
	"WATCHTOWER_NOTIFICATION_EMAIL_SERVER_PASSWORD",
	"WATCHTOWER_NOTIFICATION_EMAIL_SUBJECTTAG",
	"WATCHTOWER_NOTIFICATION_SLACK_HOOK_URL",
	"WATCHTOWER_NOTIFICATION_SLACK_IDENTIFIER",
	"WATCHTOWER_NOTIFICATION_SLACK_CHANNEL",
	"WATCHTOWER_NOTIFICATION_SLACK_ICON_EMOJI",
	"WATCHTOWER_NOTIFICATION_SLACK_ICON_URL",
	"WATCHTOWER_NOTIFICATION_MSTEAMS_HOOK_URL",
	"WATCHTOWER_NOTIFICATION_MSTEAMS_USE_LOG_DATA",
	"WATCHTOWER_NOTIFICATION_GOTIFY_URL",
	"WATCHTOWER_NOTIFICATION_GOTIFY_TOKEN",
	"WATCHTOWER_NOTIFICATION_GOTIFY_TLS_SKIP_VERIFY",
}

var legacyNotificationFlagNames = map[string]struct{}{
	"notifications":                             {},
	"notification-email-from":                   {},
	"notification-email-to":                     {},
	"notification-email-delay":                  {},
	"notification-email-server":                 {},
	"notification-email-server-port":            {},
	"notification-email-server-tls-skip-verify": {},
	"notification-email-server-user":            {},
	"notification-email-server-password":        {},
	"notification-email-subjecttag":             {},
	"notification-slack-hook-url":               {},
	"notification-slack-identifier":             {},
	"notification-slack-channel":                {},
	"notification-slack-icon-emoji":             {},
	"notification-slack-icon-url":               {},
	"notification-msteams-hook":                 {},
	"notification-msteams-data":                 {},
	"notification-gotify-url":                   {},
	"notification-gotify-token":                 {},
	"notification-gotify-tls-skip-verify":       {},
}

const legacyNotificationGuidance = "legacy notification configuration has been removed; migrate to WATCHTOWER_NOTIFICATION_URL (--notification-url) with shoutrrr URLs; see docs/notifications.md"

// RejectLegacyNotificationEnv fails when removed legacy notification environment variables are configured.
func RejectLegacyNotificationEnv() error {
	var found []string
	for _, key := range legacyNotificationEnvVars {
		if value, ok := os.LookupEnv(key); ok && value != "" {
			found = append(found, key)
		}
	}
	if len(found) == 0 {
		return nil
	}
	return fmt.Errorf("%s (found: %s)", legacyNotificationGuidance, strings.Join(found, ", "))
}

// IsLegacyNotificationFlag reports whether a removed legacy notification flag was requested.
func IsLegacyNotificationFlag(name string) bool {
	name = strings.TrimLeft(name, "-")
	_, found := legacyNotificationFlagNames[name]
	return found
}

// LegacyNotificationGuidance returns migration guidance for removed notification options.
func LegacyNotificationGuidance() string {
	return legacyNotificationGuidance
}
