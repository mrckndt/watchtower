package flags

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnvConfig_Defaults(t *testing.T) {
	viper.Reset()
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_API_VERSION", "")

	cmd := new(cobra.Command)
	SetDefaults()
	RegisterDockerFlags(cmd)

	err := EnvConfig(cmd)
	require.NoError(t, err)

	assert.Equal(t, "unix:///var/run/docker.sock", os.Getenv("DOCKER_HOST"))
	assert.Equal(t, "", os.Getenv("DOCKER_TLS_VERIFY"))
	assert.Equal(t, "", os.Getenv("DOCKER_API_VERSION"))
}

func TestEnvConfig_Custom(t *testing.T) {
	viper.Reset()
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_API_VERSION", "")

	cmd := new(cobra.Command)
	SetDefaults()
	RegisterDockerFlags(cmd)

	err := cmd.ParseFlags([]string{"--host", "some-custom-docker-host", "--tlsverify", "--api-version", "1.99"})
	require.NoError(t, err)

	err = EnvConfig(cmd)
	require.NoError(t, err)

	assert.Equal(t, "some-custom-docker-host", os.Getenv("DOCKER_HOST"))
	assert.Equal(t, "1", os.Getenv("DOCKER_TLS_VERIFY"))
	assert.Equal(t, "1.99", os.Getenv("DOCKER_API_VERSION"))
}

func TestEnvConfig_API_VERSIONFromEnvironment(t *testing.T) {
	viper.Reset()
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_API_VERSION", "1.44")

	cmd := new(cobra.Command)
	SetDefaults()
	RegisterDockerFlags(cmd)

	err := EnvConfig(cmd)
	require.NoError(t, err)

	assert.Equal(t, "1.44", os.Getenv("DOCKER_API_VERSION"))
}

func TestGetSecretsFromFilesWithString(t *testing.T) {
	value := "supersecretstring"
	t.Setenv("WATCHTOWER_HTTP_API_TOKEN", value)

	testGetSecretsFromFiles(t, "http-api-token", value)
}

func TestGetSecretsFromFilesWithFile(t *testing.T) {
	value := "megasecretstring"

	// Create the temporary file which will contain a secret.
	file, err := os.CreateTemp(t.TempDir(), "watchtower-")
	require.NoError(t, err)

	// Write the secret to the temporary file.
	_, err = file.Write([]byte(value))
	require.NoError(t, err)
	require.NoError(t, file.Close())

	t.Setenv("WATCHTOWER_HTTP_API_TOKEN", file.Name())

	testGetSecretsFromFiles(t, "http-api-token", value)
}

func TestGetSliceSecretsFromFiles(t *testing.T) {
	values := []string{"entry2", "", "entry3"}

	// Create the temporary file which will contain a secret.
	file, err := os.CreateTemp(t.TempDir(), "watchtower-")
	require.NoError(t, err)

	// Write the secret to the temporary file.
	for _, value := range values {
		_, err = file.WriteString("\n" + value)
		require.NoError(t, err)
	}
	require.NoError(t, file.Close())

	testGetSecretsFromFiles(t, "notification-url", `[entry1,entry2,entry3]`,
		`--notification-url`, "entry1",
		`--notification-url`, file.Name())
}

func testGetSecretsFromFiles(t *testing.T, flagName string, expected string, args ...string) {
	cmd := new(cobra.Command)
	SetDefaults()
	RegisterSystemFlags(cmd)
	RegisterNotificationFlags(cmd)
	require.NoError(t, cmd.ParseFlags(args))
	require.NoError(t, GetSecretsFromFiles(cmd))
	flag := cmd.PersistentFlags().Lookup(flagName)
	require.NotNil(t, flag)
	value := flag.Value.String()

	assert.Equal(t, expected, value)
}

func TestHTTPAPIPeriodicPollsFlag(t *testing.T) {
	cmd := new(cobra.Command)
	SetDefaults()
	RegisterDockerFlags(cmd)
	RegisterSystemFlags(cmd)

	err := cmd.ParseFlags([]string{"--http-api-periodic-polls"})
	require.NoError(t, err)

	periodicPolls, err := cmd.PersistentFlags().GetBool("http-api-periodic-polls")
	require.NoError(t, err)

	assert.Equal(t, true, periodicPolls)
}

func TestIsFile(t *testing.T) {
	assert.False(t, isFile("https://google.com"), "an URL should never be considered a file")
	assert.True(t, isFile(os.Args[0]), "the currently running binary path should always be considered a file")
}

func TestProcessFlagAliases(t *testing.T) {
	cmd := new(cobra.Command)
	SetDefaults()
	RegisterDockerFlags(cmd)
	RegisterSystemFlags(cmd)
	RegisterNotificationFlags(cmd)

	require.NoError(t, cmd.ParseFlags([]string{
		`--porcelain`, `v1`,
		`--interval`, `10`,
		`--trace`,
	}))
	flags := cmd.Flags()
	require.NoError(t, ProcessFlagAliases(flags))

	urls, _ := flags.GetStringArray(`notification-url`)
	assert.Contains(t, urls, `logger://`)

	logStdout, _ := flags.GetBool(`notification-log-stdout`)
	assert.True(t, logStdout)

	report, _ := flags.GetBool(`notification-report`)
	assert.True(t, report)

	template, _ := flags.GetString(`notification-template`)
	assert.Equal(t, `porcelain.v1.summary-no-log`, template)

	sched, _ := flags.GetString(`schedule`)
	assert.Equal(t, `@every 10s`, sched)

	logLevel, _ := flags.GetString(`log-level`)
	assert.Equal(t, `trace`, logLevel)
}

func TestProcessFlagAliasesLogLevelFromEnvironment(t *testing.T) {
	cmd := new(cobra.Command)
	t.Setenv("WATCHTOWER_DEBUG", `true`)

	SetDefaults()
	RegisterDockerFlags(cmd)
	RegisterSystemFlags(cmd)
	RegisterNotificationFlags(cmd)

	require.NoError(t, cmd.ParseFlags([]string{}))
	flags := cmd.Flags()
	require.NoError(t, ProcessFlagAliases(flags))

	logLevel, _ := flags.GetString(`log-level`)
	assert.Equal(t, `debug`, logLevel)
}

func TestLogFormatFlag(t *testing.T) {
	noColor, hadNoColor := os.LookupEnv("NO_COLOR")
	require.NoError(t, os.Unsetenv("NO_COLOR"))
	t.Cleanup(func() {
		if hadNoColor {
			require.NoError(t, os.Setenv("NO_COLOR", noColor))
		}
	})
	viper.Reset()

	cmd := new(cobra.Command)

	SetDefaults()
	RegisterDockerFlags(cmd)
	RegisterSystemFlags(cmd)

	// Ensure the default value is Auto
	require.NoError(t, cmd.ParseFlags([]string{}))
	require.NoError(t, SetupLogging(cmd.Flags()))
	assert.IsType(t, &logrus.TextFormatter{}, logrus.StandardLogger().Formatter)

	// Test JSON format
	require.NoError(t, cmd.ParseFlags([]string{`--log-format`, `JSON`}))
	require.NoError(t, SetupLogging(cmd.Flags()))
	assert.IsType(t, &logrus.JSONFormatter{}, logrus.StandardLogger().Formatter)

	// Test Pretty format
	require.NoError(t, cmd.ParseFlags([]string{`--log-format`, `pretty`}))
	require.NoError(t, SetupLogging(cmd.Flags()))
	assert.IsType(t, &logrus.TextFormatter{}, logrus.StandardLogger().Formatter)
	textFormatter, ok := (logrus.StandardLogger().Formatter).(*logrus.TextFormatter)
	assert.True(t, ok)
	assert.True(t, textFormatter.ForceColors)
	assert.False(t, textFormatter.FullTimestamp)

	// Test LogFmt format
	require.NoError(t, cmd.ParseFlags([]string{`--log-format`, `logfmt`}))
	require.NoError(t, SetupLogging(cmd.Flags()))
	textFormatter, ok = (logrus.StandardLogger().Formatter).(*logrus.TextFormatter)
	assert.True(t, ok)
	assert.True(t, textFormatter.DisableColors)
	assert.True(t, textFormatter.FullTimestamp)

	// Test invalid format
	require.NoError(t, cmd.ParseFlags([]string{`--log-format`, `cowsay`}))
	require.Error(t, SetupLogging(cmd.Flags()))
}

func TestLogLevelFlag(t *testing.T) {
	cmd := new(cobra.Command)

	SetDefaults()
	RegisterDockerFlags(cmd)
	RegisterSystemFlags(cmd)

	// Test invalid format
	require.NoError(t, cmd.ParseFlags([]string{`--log-level`, `gossip`}))
	err := SetupLogging(cmd.Flags())
	require.Error(t, err)
	assert.ErrorContains(t, err, "invalid log level")
	assert.NotContains(t, err.Error(), "%!")
	assert.NotNil(t, errors.Unwrap(err))
}

func TestProcessFlagAliasesSchedAndInterval(t *testing.T) {
	cmd := new(cobra.Command)
	SetDefaults()
	RegisterDockerFlags(cmd)
	RegisterSystemFlags(cmd)
	RegisterNotificationFlags(cmd)

	require.NoError(t, cmd.ParseFlags([]string{`--schedule`, `@hourly`, `--interval`, `10`}))
	flags := cmd.Flags()
	require.Error(t, ProcessFlagAliases(flags))
}

func TestProcessFlagAliasesScheduleFromEnvironment(t *testing.T) {
	cmd := new(cobra.Command)

	t.Setenv("WATCHTOWER_SCHEDULE", `@hourly`)

	SetDefaults()
	RegisterDockerFlags(cmd)
	RegisterSystemFlags(cmd)
	RegisterNotificationFlags(cmd)

	require.NoError(t, cmd.ParseFlags([]string{}))
	flags := cmd.Flags()
	require.NoError(t, ProcessFlagAliases(flags))

	sched, _ := flags.GetString(`schedule`)
	assert.Equal(t, `@hourly`, sched)
}

func TestProcessFlagAliasesInvalidPorcelaineVersion(t *testing.T) {
	cmd := new(cobra.Command)
	SetDefaults()
	RegisterDockerFlags(cmd)
	RegisterSystemFlags(cmd)
	RegisterNotificationFlags(cmd)

	require.NoError(t, cmd.ParseFlags([]string{`--porcelain`, `cowboy`}))
	flags := cmd.Flags()
	require.Error(t, ProcessFlagAliases(flags))
}

func TestGetSecretsFromFilesMissingFlag(t *testing.T) {
	flagSet := pflag.NewFlagSet("test", pflag.ContinueOnError)
	err := getSecretFromFile(flagSet, "missing-secret-flag")
	require.Error(t, err)
}

func TestGetSecretsFromFilesErrorsDoNotReplaceSecrets(t *testing.T) {
	t.Run("unreadable scalar secret", func(t *testing.T) {
		dir := t.TempDir()
		cmd := new(cobra.Command)
		SetDefaults()
		RegisterSystemFlags(cmd)
		RegisterNotificationFlags(cmd)
		require.NoError(t, cmd.ParseFlags([]string{`--http-api-token`, dir}))
		require.Error(t, GetSecretsFromFiles(cmd))
		value, err := cmd.PersistentFlags().GetString("http-api-token")
		require.NoError(t, err)
		require.Equal(t, dir, value)
	})

	t.Run("overlong line in slice secret", func(t *testing.T) {
		file, err := os.CreateTemp(t.TempDir(), "watchtower-")
		require.NoError(t, err)
		_, err = file.WriteString(strings.Repeat("x", 70*1024))
		require.NoError(t, err)
		require.NoError(t, file.Close())

		cmd := new(cobra.Command)
		SetDefaults()
		RegisterSystemFlags(cmd)
		RegisterNotificationFlags(cmd)
		require.NoError(t, cmd.ParseFlags([]string{
			`--notification-url`, "logger://",
			`--notification-url`, file.Name(),
		}))
		require.Error(t, GetSecretsFromFiles(cmd))
		urls, err := cmd.PersistentFlags().GetStringArray("notification-url")
		require.NoError(t, err)
		require.Equal(t, []string{"logger://", file.Name()}, urls)
	})

	t.Run("directory in slice secret", func(t *testing.T) {
		dir := t.TempDir()
		cmd := new(cobra.Command)
		SetDefaults()
		RegisterSystemFlags(cmd)
		RegisterNotificationFlags(cmd)
		require.NoError(t, cmd.ParseFlags([]string{`--notification-url`, dir}))
		require.Error(t, GetSecretsFromFiles(cmd))
		urls, err := cmd.PersistentFlags().GetStringArray("notification-url")
		require.NoError(t, err)
		require.Equal(t, []string{dir}, urls)
	})
}

func TestEnvConfig_ExplicitFalseAndEmptyOverrideEnvironment(t *testing.T) {
	viper.Reset()
	t.Setenv("DOCKER_HOST", "tcp://env-host:2376")
	t.Setenv("DOCKER_TLS_VERIFY", "1")
	t.Setenv("DOCKER_API_VERSION", "1.44")

	cmd := new(cobra.Command)
	SetDefaults()
	RegisterDockerFlags(cmd)
	require.NoError(t, cmd.ParseFlags([]string{
		"--host", "",
		"--tlsverify=false",
		"--api-version", "",
	}))
	require.NoError(t, EnvConfig(cmd))

	assert.Equal(t, "", os.Getenv("DOCKER_HOST"))
	assert.Equal(t, "", os.Getenv("DOCKER_TLS_VERIFY"))
	assert.Equal(t, "", os.Getenv("DOCKER_API_VERSION"))
}

func TestRejectLegacyNotificationEnv(t *testing.T) {
	t.Setenv("WATCHTOWER_NOTIFICATIONS", "slack")
	t.Setenv("WATCHTOWER_NOTIFICATION_SLACK_HOOK_URL", "https://example.invalid")
	err := RejectLegacyNotificationEnv()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "WATCHTOWER_NOTIFICATIONS")
	assert.Contains(t, err.Error(), "WATCHTOWER_NOTIFICATION_URL")

	t.Setenv("WATCHTOWER_NOTIFICATIONS", "")
	t.Setenv("WATCHTOWER_NOTIFICATION_SLACK_HOOK_URL", "")
	t.Setenv("WATCHTOWER_NOTIFICATION_URL", "logger://")
	require.NoError(t, RejectLegacyNotificationEnv())
}

func TestLegacyNotificationFlagsAreRemoved(t *testing.T) {
	cmd := new(cobra.Command)
	RegisterNotificationFlags(cmd)
	for _, name := range []string{
		"notifications",
		"notification-email-from",
		"notification-email-server-tls-skip-verify",
		"notification-slack-hook-url",
		"notification-msteams-hook",
		"notification-gotify-url",
		"notification-gotify-tls-skip-verify",
	} {
		assert.Nil(t, cmd.PersistentFlags().Lookup(name), "legacy flag %q should be removed", name)
	}
	for _, name := range []string{
		"notification-url",
		"notification-template",
		"notification-report",
		"notifications-level",
		"notifications-delay",
		"notifications-hostname",
		"notification-title-tag",
		"notification-skip-title",
		"notification-log-stdout",
	} {
		assert.NotNil(t, cmd.PersistentFlags().Lookup(name), "generic flag %q should exist", name)
	}
}

func TestFlagsArePrecentInDocumentation(t *testing.T) {
	cmd := new(cobra.Command)
	SetDefaults()
	RegisterDockerFlags(cmd)
	RegisterSystemFlags(cmd)
	RegisterNotificationFlags(cmd)

	flags := cmd.PersistentFlags()

	docFiles := []string{
		"../../docs/arguments.md",
		"../../docs/lifecycle-hooks.md",
		"../../docs/notifications.md",
	}
	allDocs := ""
	for _, f := range docFiles {
		bytes, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("Could not load docs file %q: %v", f, err)
		}
		allDocs += string(bytes)
	}

	flags.VisitAll(func(f *pflag.Flag) {
		if !strings.Contains(allDocs, "--"+f.Name) {
			t.Logf("Docs does not mention flag long name %q", f.Name)
			t.Fail()
		}
		if !strings.Contains(allDocs, "-"+f.Shorthand) {
			t.Logf("Docs does not mention flag shorthand %q (%q)", f.Shorthand, f.Name)
			t.Fail()
		}
	})

	for _, key := range viper.AllKeys() {
		envKey := strings.ToUpper(key)
		if !strings.Contains(allDocs, envKey) {
			t.Logf("Docs does not mention environment variable %q", envKey)
			t.Fail()
		}
	}
}
