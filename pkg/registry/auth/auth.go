package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	ref "github.com/distribution/reference"
	"github.com/mrckndt/watchtower/pkg/registry/helpers"
	"github.com/mrckndt/watchtower/pkg/types"
	"github.com/sirupsen/logrus"
)

// ChallengeHeader is the HTTP Header containing challenge instructions
const ChallengeHeader = "WWW-Authenticate"

// GetToken fetches a token for the registry hosting the provided image
func GetToken(ctx context.Context, container types.Container, registryAuth string) (string, error) {
	normalizedRef, err := ref.ParseNormalizedNamed(container.ImageName())
	if err != nil {
		return "", err
	}

	URL, err := GetChallengeURL(normalizedRef)
	if err != nil {
		return "", err
	}
	logrus.WithField("URL", URL.String()).Debug("Built challenge URL")

	req, err := GetChallengeRequest(ctx, URL)
	if err != nil {
		return "", err
	}

	client := &http.Client{Timeout: helpers.HTTPTimeout}
	defer client.CloseIdleConnections()
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			logrus.WithError(closeErr).Debug("Failed to close registry challenge response body")
		}
	}()
	v := res.Header.Get(ChallengeHeader)

	logrus.WithFields(logrus.Fields{
		"status": res.Status,
		"header": v,
	}).Debug("Got response to challenge request")

	lowerChallenge := strings.ToLower(v)
	if strings.HasPrefix(lowerChallenge, "basic") {
		if registryAuth == "" {
			return "", fmt.Errorf("no credentials available")
		}

		return fmt.Sprintf("Basic %s", registryAuth), nil
	}
	if strings.HasPrefix(lowerChallenge, "bearer") {
		return GetBearerHeader(ctx, v, normalizedRef, registryAuth)
	}

	return "", errors.New("unsupported challenge type from registry")
}

// GetChallengeRequest creates a request for getting challenge instructions
func GetChallengeRequest(ctx context.Context, URL url.URL) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, URL.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", "Watchtower (Docker)")
	return req, nil
}

// GetBearerHeader tries to fetch a bearer token from the registry based on the challenge instructions
func GetBearerHeader(ctx context.Context, challenge string, imageRef ref.Named, registryAuth string) (string, error) {
	client := &http.Client{Timeout: helpers.HTTPTimeout}
	defer client.CloseIdleConnections()
	authURL, err := GetAuthURL(challenge, imageRef)
	if err != nil {
		return "", err
	}

	r, err := http.NewRequestWithContext(ctx, http.MethodGet, authURL.String(), nil)
	if err != nil {
		return "", err
	}

	if registryAuth != "" {
		logrus.Debug("Credentials found.")
		// CREDENTIAL: Uncomment to log registry credentials
		// logrus.Tracef("Credentials: %v", registryAuth)
		r.Header.Add("Authorization", fmt.Sprintf("Basic %s", registryAuth))
	} else {
		logrus.Debug("No credentials found.")
	}

	authResponse, err := client.Do(r)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := authResponse.Body.Close(); closeErr != nil {
			logrus.WithError(closeErr).Debug("Failed to close registry token response body")
		}
	}()

	if authResponse.StatusCode < http.StatusOK || authResponse.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("registry token request failed with %q", authResponse.Status)
	}

	body, err := io.ReadAll(io.LimitReader(authResponse.Body, helpers.MaxAuthResponseBytes+1))
	if err != nil {
		return "", err
	}
	if len(body) > helpers.MaxAuthResponseBytes {
		return "", fmt.Errorf("registry token response exceeded %d bytes", helpers.MaxAuthResponseBytes)
	}
	tokenResponse := &types.TokenResponse{}

	if err = json.Unmarshal(body, tokenResponse); err != nil {
		return "", err
	}
	if strings.TrimSpace(tokenResponse.Token) == "" {
		return "", errors.New("registry token response did not include a token")
	}

	return fmt.Sprintf("Bearer %s", tokenResponse.Token), nil
}

// GetAuthURL from the instructions in the challenge
func GetAuthURL(challenge string, imageRef ref.Named) (*url.URL, error) {
	raw := strings.TrimSpace(challenge)
	if len(raw) >= len("bearer") && strings.EqualFold(raw[:len("bearer")], "bearer") {
		raw = strings.TrimSpace(raw[len("bearer"):])
	}

	pairs := strings.Split(raw, ",")
	values := make(map[string]string, len(pairs))

	for _, pair := range pairs {
		trimmed := strings.TrimSpace(pair)
		if key, val, ok := strings.Cut(trimmed, "="); ok {
			values[strings.ToLower(strings.TrimSpace(key))] = strings.Trim(strings.TrimSpace(val), `"`)
		}
	}
	logrus.WithFields(logrus.Fields{
		"realm":   values["realm"],
		"service": values["service"],
	}).Debug("Checking challenge header content")
	if values["realm"] == "" || values["service"] == "" {
		return nil, fmt.Errorf("challenge header did not include all values needed to construct an auth url")
	}

	authURL, err := url.Parse(values["realm"])
	if err != nil {
		return nil, fmt.Errorf("invalid auth realm URL: %w", err)
	}
	q := authURL.Query()
	q.Add("service", values["service"])

	scopeImage := ref.Path(imageRef)

	scope := fmt.Sprintf("repository:%s:pull", scopeImage)
	logrus.WithFields(logrus.Fields{"scope": scope, "image": imageRef.Name()}).Debug("Setting scope for auth token")
	q.Add("scope", scope)

	authURL.RawQuery = q.Encode()
	return authURL, nil
}

// GetChallengeURL returns the URL to check auth requirements
// for access to a given image
func GetChallengeURL(imageRef ref.Named) (url.URL, error) {
	host, err := helpers.GetRegistryAddress(imageRef.Name())
	if err != nil {
		return url.URL{}, err
	}

	return url.URL{
		Scheme: "https",
		Host:   host,
		Path:   "/v2/",
	}, nil
}
