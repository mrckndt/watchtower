package digest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/mrckndt/watchtower/internal/meta"
	"github.com/mrckndt/watchtower/pkg/registry/auth"
	"github.com/mrckndt/watchtower/pkg/registry/helpers"
	"github.com/mrckndt/watchtower/pkg/registry/manifest"
	"github.com/mrckndt/watchtower/pkg/types"
	"github.com/sirupsen/logrus"
)

// ContentDigestHeader is the key for the key-value pair containing the digest header
const ContentDigestHeader = "Docker-Content-Digest"

// CompareDigest ...
func CompareDigest(ctx context.Context, container types.Container, registryAuth string) (bool, error) {
	if !container.HasImageInfo() {
		return false, errors.New("container image info missing")
	}

	transformedAuth, err := TransformAuth(registryAuth)
	if err != nil {
		return false, err
	}
	token, err := auth.GetToken(ctx, container, transformedAuth)
	if err != nil {
		return false, err
	}

	digestURL, err := manifest.BuildManifestURL(container)
	if err != nil {
		return false, err
	}

	digest, err := GetDigest(ctx, digestURL, token)
	if err != nil {
		return false, err
	}

	logrus.WithField("remote", digest).Debug("Found a remote digest to compare with")

	for _, dig := range container.ImageInfo().RepoDigests {
		_, localDigest, found := strings.Cut(dig, "@")
		if !found {
			logrus.WithField("digest", dig).Debug("Skipping malformed local repo digest")
			continue
		}
		fields := logrus.Fields{"local": localDigest, "remote": digest}
		logrus.WithFields(fields).Debug("Comparing")

		if localDigest == digest {
			logrus.Debug("Found a match")
			return true, nil
		}
	}

	return false, nil
}

// TransformAuth from a base64 encoded json object to base64 encoded string
func TransformAuth(registryAuth string) (string, error) {
	if registryAuth == "" {
		return "", nil
	}

	decoded, err := decodeAuthConfig(registryAuth)
	if err != nil {
		return "", fmt.Errorf("decode registry auth config: %w", err)
	}
	credentials := &types.RegistryCredentials{}
	if err := json.Unmarshal(decoded, credentials); err != nil {
		return "", fmt.Errorf("parse registry auth config: %w", err)
	}
	if credentials.Username == "" && credentials.Password == "" {
		return "", nil
	}
	if credentials.Username == "" || credentials.Password == "" {
		return "", errors.New("registry auth config must include both username and password")
	}

	basic := []byte(credentials.Username + ":" + credentials.Password)
	return base64.StdEncoding.EncodeToString(basic), nil
}

func decodeAuthConfig(encoded string) ([]byte, error) {
	encodings := []*base64.Encoding{
		base64.URLEncoding,
		base64.RawURLEncoding,
		base64.StdEncoding,
		base64.RawStdEncoding,
	}
	var lastErr error
	for _, encoding := range encodings {
		decoded, err := encoding.DecodeString(encoded)
		if err == nil {
			return decoded, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// GetDigest from registry using a HEAD request to prevent rate limiting
func GetDigest(ctx context.Context, url string, token string) (string, error) {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   helpers.HTTPTimeout,
	}
	defer tr.CloseIdleConnections()

	if token == "" {
		return "", errors.New("could not fetch token")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", meta.UserAgent)

	// CREDENTIAL: Uncomment to log the request token
	// logrus.WithField("token", token).Trace("Setting request token")

	req.Header.Add("Authorization", token)
	req.Header.Add("Accept", "application/vnd.docker.distribution.manifest.v2+json")
	req.Header.Add("Accept", "application/vnd.docker.distribution.manifest.list.v2+json")
	req.Header.Add("Accept", "application/vnd.docker.distribution.manifest.v1+json")
	req.Header.Add("Accept", "application/vnd.oci.image.index.v1+json")

	logrus.WithField("url", url).Debug("Doing a HEAD request to fetch a digest")

	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			logrus.WithError(closeErr).Debug("Failed to close registry digest response body")
		}
	}()

	if res.StatusCode != http.StatusOK {
		wwwAuthHeader := res.Header.Get("www-authenticate")
		if wwwAuthHeader == "" {
			wwwAuthHeader = "not present"
		}
		return "", fmt.Errorf("registry responded to head request with %q, auth: %q", res.Status, wwwAuthHeader)
	}
	return res.Header.Get(ContentDigestHeader), nil
}
