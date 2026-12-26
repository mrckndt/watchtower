package registry

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func decodeAuthConfig(t *testing.T, encoded string) (string, string) {
	t.Helper()
	raw, err := base64.URLEncoding.DecodeString(encoded)
	require.NoError(t, err)
	var authConfig struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	require.NoError(t, json.Unmarshal(raw, &authConfig))
	return authConfig.Username, authConfig.Password
}

func clearRegistryAuthEnv(t *testing.T) {
	t.Helper()
	t.Setenv("REPO_USER", "")
	t.Setenv("REPO_PASS", "")
	t.Setenv("DOCKER_AUTH_CONFIG", "")
}

func TestEncodedConfigAuthFromFileStore(t *testing.T) {
	clearRegistryAuthEnv(t)
	configDir := t.TempDir()
	authValue := base64.StdEncoding.EncodeToString([]byte("file-user:file-pass"))
	config := map[string]any{
		"auths": map[string]any{
			"registry.example": map[string]string{"auth": authValue},
		},
	}
	writeConfig(t, configDir, config)
	t.Setenv("DOCKER_CONFIG", configDir)

	encoded, err := EncodedConfigAuth("registry.example/repo:latest")
	require.NoError(t, err)
	username, password := decodeAuthConfig(t, encoded)
	require.Equal(t, "file-user", username)
	require.Equal(t, "file-pass", password)
}

func TestEncodedConfigAuthHonorsPerRegistryCredHelper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell credential helper script requires a Unix shell")
	}
	clearRegistryAuthEnv(t)
	binDir := t.TempDir()
	helper := filepath.Join(binDir, "docker-credential-testhelper")
	script := `#!/bin/sh
if [ "$1" != "get" ]; then
  exit 1
fi
read server
printf '{"ServerURL":"%s","Username":"helper-user","Secret":"helper-pass"}' "$server"
`
	require.NoError(t, os.WriteFile(helper, []byte(script), 0o755))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	configDir := t.TempDir()
	writeConfig(t, configDir, map[string]any{
		"credHelpers": map[string]string{"registry.example": "testhelper"},
	})
	t.Setenv("DOCKER_CONFIG", configDir)

	encoded, err := EncodedConfigAuth("registry.example/repo:latest")
	require.NoError(t, err)
	username, password := decodeAuthConfig(t, encoded)
	require.Equal(t, "helper-user", username)
	require.Equal(t, "helper-pass", password)
}

func TestEncodedConfigAuthPropagatesCredentialHelperErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell credential helper script requires a Unix shell")
	}
	clearRegistryAuthEnv(t)
	binDir := t.TempDir()
	helper := filepath.Join(binDir, "docker-credential-failinghelper")
	require.NoError(t, os.WriteFile(helper, []byte("#!/bin/sh\nexit 1\n"), 0o755))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	configDir := t.TempDir()
	writeConfig(t, configDir, map[string]any{
		"credHelpers": map[string]string{"registry.example": "failinghelper"},
	})
	t.Setenv("DOCKER_CONFIG", configDir)

	encoded, err := EncodedConfigAuth("registry.example/repo:latest")
	require.Error(t, err)
	require.Empty(t, encoded)
}

func TestEncodedConfigAuthHonorsDockerAuthConfig(t *testing.T) {
	clearRegistryAuthEnv(t)
	configDir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", configDir)

	authValue := base64.StdEncoding.EncodeToString([]byte("env-user:env-pass"))
	envConfig, err := json.Marshal(map[string]any{
		"auths": map[string]any{
			"registry.example": map[string]string{"auth": authValue},
		},
	})
	require.NoError(t, err)
	t.Setenv("DOCKER_AUTH_CONFIG", string(envConfig))

	encoded, err := EncodedConfigAuth("registry.example/repo:latest")
	require.NoError(t, err)
	username, password := decodeAuthConfig(t, encoded)
	require.Equal(t, "env-user", username)
	require.Equal(t, "env-pass", password)
}

func writeConfig(t *testing.T, dir string, config any) {
	t.Helper()
	data, err := json.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600))
}
