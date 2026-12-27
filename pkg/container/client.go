package container

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	sdkClient "github.com/moby/moby/client"
	"github.com/moby/moby/client/pkg/versions"
	log "github.com/sirupsen/logrus"

	"github.com/mrckndt/watchtower/pkg/registry"
	"github.com/mrckndt/watchtower/pkg/registry/digest"
	t "github.com/mrckndt/watchtower/pkg/types"
)

const (
	defaultStopSignal = "SIGTERM"
	exTempFail        = 75

	dockerControlTimeout = 30 * time.Second
	imagePullTimeout     = 15 * time.Minute
)

// minMultiEndpointAPIVersion is the first Docker Engine API version that accepts
// multiple network endpoints in a container create request.
const minMultiEndpointAPIVersion = "1.44"

// A Client is the interface through which watchtower interacts with the
// Docker API.
type Client interface {
	ListContainers(t.Filter) ([]t.Container, error)
	GetContainer(containerID t.ContainerID) (t.Container, error)
	StopContainer(t.Container, time.Duration) error
	StartContainer(t.Container) (t.ContainerID, error)
	RenameContainer(t.Container, string) error
	IsContainerStale(t.Container, t.UpdateParams) (stale bool, latestImage t.ImageID, err error)
	ExecuteCommand(containerID t.ContainerID, command string, timeout int) (SkipUpdate bool, err error)
	RemoveImageByID(t.ImageID) error
	Ping(ctx context.Context) error
	Close() error
	WarnOnHeadPullFailed(container t.Container) bool
}

// NewClient returns a new Client instance which can be used to interact with
// the Docker API.
// The client reads its configuration from the following environment variables:
//   - DOCKER_HOST			the docker-engine host to send api requests to
//   - DOCKER_TLS_VERIFY		whether to verify tls certificates
//   - DOCKER_API_VERSION	explicit api version override; when unset the client negotiates
func NewClient(opts ClientOptions) (Client, error) {
	cli, err := sdkClient.New(sdkClient.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("error instantiating Docker client: %w", err)
	}

	return dockerClient{
		api:           cli,
		ClientOptions: opts,
	}, nil
}

func withControlTimeout(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, dockerControlTimeout)
}

// ClientOptions contains the options for how the docker client wrapper should behave
type ClientOptions struct {
	RemoveVolumes     bool
	IncludeStopped    bool
	ReviveStopped     bool
	IncludeRestarting bool
	WarnOnHeadFailed  WarningStrategy
}

// WarningStrategy is a value determining when to show warnings
type WarningStrategy string

const (
	// WarnAlways warns whenever the problem occurs
	WarnAlways WarningStrategy = "always"
	// WarnNever never warns when the problem occurs
	WarnNever WarningStrategy = "never"
	// WarnAuto skips warning when the problem was expected
	WarnAuto WarningStrategy = "auto"
)

type dockerClient struct {
	api sdkClient.APIClient
	ClientOptions
}

func (client dockerClient) WarnOnHeadPullFailed(container t.Container) bool {
	if client.WarnOnHeadFailed == WarnAlways {
		return true
	}
	if client.WarnOnHeadFailed == WarnNever {
		return false
	}

	return registry.WarnOnAPIConsumption(container)
}

func (client dockerClient) ListContainers(fn t.Filter) ([]t.Container, error) {
	cs := []t.Container{}
	ctx, cancel := withControlTimeout(context.Background())
	defer cancel()

	if client.IncludeStopped && client.IncludeRestarting {
		log.Debug("Retrieving running, stopped, restarting and exited containers")
	} else if client.IncludeStopped {
		log.Debug("Retrieving running, stopped and exited containers")
	} else if client.IncludeRestarting {
		log.Debug("Retrieving running and restarting containers")
	} else {
		log.Debug("Retrieving running containers")
	}

	filter := client.createListFilter()
	result, err := client.api.ContainerList(
		ctx,
		sdkClient.ContainerListOptions{
			Filters: filter,
		})

	if err != nil {
		return nil, err
	}

	for _, runningContainer := range result.Items {

		c, err := client.GetContainer(t.ContainerID(runningContainer.ID))
		if err != nil {
			return nil, err
		}

		if fn(c) {
			cs = append(cs, c)
		}
	}

	return cs, nil
}

func (client dockerClient) createListFilter() sdkClient.Filters {
	filterArgs := make(sdkClient.Filters)
	filterArgs.Add("status", "running")

	if client.IncludeStopped {
		filterArgs.Add("status", "created")
		filterArgs.Add("status", "exited")
	}

	if client.IncludeRestarting {
		filterArgs.Add("status", "restarting")
	}

	return filterArgs
}

func (client dockerClient) GetContainer(containerID t.ContainerID) (t.Container, error) {
	ctx, cancel := withControlTimeout(context.Background())
	defer cancel()
	return client.getContainer(ctx, containerID)
}

func (client dockerClient) getContainer(ctx context.Context, containerID t.ContainerID) (t.Container, error) {
	inspectResult, err := client.api.ContainerInspect(ctx, string(containerID), sdkClient.ContainerInspectOptions{})
	if err != nil {
		return &Container{}, err
	}
	containerInfo := inspectResult.Container

	if containerInfo.HostConfig != nil {
		netType, netContainerId, found := strings.Cut(string(containerInfo.HostConfig.NetworkMode), ":")
		if found && netType == "container" {
			parentResult, err := client.api.ContainerInspect(ctx, netContainerId, sdkClient.ContainerInspectOptions{})
			if err != nil {
				log.WithFields(map[string]any{
					"container":         containerInfo.Name,
					"error":             err,
					"network-container": netContainerId,
				}).Warnf("Unable to resolve network container: %v", err)

			} else {
				// Replace the container ID with a container name to allow it to reference the re-created network container
				containerInfo.HostConfig.NetworkMode = container.NetworkMode(fmt.Sprintf("container:%s", parentResult.Container.Name))
			}
		}
	}

	imageResult, err := client.api.ImageInspect(ctx, containerInfo.Image)
	if err != nil {
		log.Warnf("Failed to retrieve container image info: %v", err)
		return &Container{containerInfo: &containerInfo, imageInfo: nil}, nil
	}

	imageInfo := imageResult.InspectResponse
	return &Container{containerInfo: &containerInfo, imageInfo: &imageInfo}, nil
}

func (client dockerClient) StopContainer(c t.Container, timeout time.Duration) error {
	signal := c.StopSignal()
	if signal == "" {
		signal = defaultStopSignal
	}

	idStr := string(c.ID())
	shortID := c.ID().ShortID()

	if c.IsRunning() {
		log.Infof("Stopping %s (%s) with %s", c.Name(), shortID, signal)
		ctx, cancel := withControlTimeout(context.Background())
		_, err := client.api.ContainerKill(ctx, idStr, sdkClient.ContainerKillOptions{Signal: signal})
		cancel()
		if err != nil {
			return err
		}
	}

	autoRemove := false
	if info := c.ContainerInfo(); info != nil && info.HostConfig != nil {
		autoRemove = info.HostConfig.AutoRemove
	}

	if err := client.waitForContainerStopped(c, timeout); err != nil {
		if errors.Is(err, errStopTimeout) {
			log.WithError(err).Debugf("Container %s did not report a stopped state before removal", shortID)
			if autoRemove {
				killCtx, cancel := withControlTimeout(context.Background())
				_, killErr := client.api.ContainerKill(killCtx, idStr, sdkClient.ContainerKillOptions{Signal: "SIGKILL"})
				cancel()
				if killErr != nil && !cerrdefs.IsNotFound(killErr) {
					log.WithError(killErr).Debugf("Failed to force stop AutoRemove container %s", shortID)
				}
			}
		} else {
			return err
		}
	}

	if autoRemove {
		log.Debugf("AutoRemove container %s, skipping ContainerRemove call.", shortID)
	} else {
		log.Debugf("Removing container %s", shortID)

		ctx, cancel := withControlTimeout(context.Background())
		_, err := client.api.ContainerRemove(ctx, idStr, sdkClient.ContainerRemoveOptions{Force: true, RemoveVolumes: client.RemoveVolumes})
		cancel()
		if err != nil {
			if cerrdefs.IsNotFound(err) {
				log.Debugf("Container %s not found, skipping removal.", shortID)
				return nil
			}
			return err
		}
	}

	if err := client.waitForContainerRemoval(c, timeout); err != nil {
		if errors.Is(err, errStopTimeout) {
			return fmt.Errorf("container %s (%s) could not be removed: %w", c.Name(), shortID, err)
		}
		return err
	}

	return nil
}

func (client dockerClient) GetNetworkConfig(c t.Container) *network.NetworkingConfig {
	config := &network.NetworkingConfig{
		EndpointsConfig: make(map[string]*network.EndpointSettings),
	}

	info := c.ContainerInfo()
	if info == nil || info.NetworkSettings == nil {
		return config
	}

	clearMAC := versions.LessThan(client.api.ClientVersion(), minMultiEndpointAPIVersion) || c.IsWatchtower()
	cidAlias := c.ID().ShortID()

	for name, original := range info.NetworkSettings.Networks {
		if original == nil {
			config.EndpointsConfig[name] = nil
			continue
		}

		ep := original.Copy()

		// Remove the old container ID alias, as it would accumulate across updates otherwise.
		aliases := make([]string, 0, len(ep.Aliases))
		for _, alias := range ep.Aliases {
			if alias == cidAlias {
				continue
			}
			aliases = append(aliases, alias)
		}
		ep.Aliases = aliases

		// Inspect reports runtime state alongside configuration. Only pass configuration
		// back to the create API so the daemon can assign fresh runtime network state.
		ep.NetworkID = ""
		ep.EndpointID = ""
		ep.Gateway = netip.Addr{}
		ep.IPAddress = netip.Addr{}
		ep.IPPrefixLen = 0
		ep.IPv6Gateway = netip.Addr{}
		ep.GlobalIPv6Address = netip.Addr{}
		ep.GlobalIPv6PrefixLen = 0
		ep.DNSNames = nil
		if clearMAC {
			ep.MacAddress = nil
		}

		config.EndpointsConfig[name] = ep
	}
	return config
}

func (client dockerClient) StartContainer(c t.Container) (t.ContainerID, error) {
	pingCtx, cancelPing := withControlTimeout(context.Background())
	_, pingErr := client.api.Ping(pingCtx, sdkClient.PingOptions{NegotiateAPIVersion: true})
	cancelPing()
	if pingErr != nil {
		return "", fmt.Errorf("negotiate Docker API version: %w", pingErr)
	}

	config := c.GetCreateConfig()
	hostConfig := c.GetCreateHostConfig()
	if config == nil || hostConfig == nil {
		return "", errorInvalidConfig
	}
	networkConfig := client.GetNetworkConfig(c)

	// API versions before 1.44 reject multiple endpoints on container create.
	// For old daemons, keep the previous create-one-and-connect-the-rest flow.
	legacyNetworkFlow := versions.LessThan(client.api.ClientVersion(), minMultiEndpointAPIVersion)
	createNetworkConfig := networkConfig
	if legacyNetworkFlow {
		oneEndpoint := make(map[string]*network.EndpointSettings, 1)
		for k, v := range networkConfig.EndpointsConfig {
			oneEndpoint[k] = v
			break
		}
		createNetworkConfig = &network.NetworkingConfig{EndpointsConfig: oneEndpoint}
	}

	name := c.Name()

	log.Infof("Creating %s", name)

	createCtx, cancelCreate := withControlTimeout(context.Background())
	createdContainer, createErr := client.api.ContainerCreate(createCtx, sdkClient.ContainerCreateOptions{
		Config:           config,
		HostConfig:       hostConfig,
		NetworkingConfig: createNetworkConfig,
		Name:             name,
	})
	cancelCreate()
	if createErr != nil {
		return "", createErr
	}

	if legacyNetworkFlow && !hostConfig.NetworkMode.IsHost() {
		for k := range createNetworkConfig.EndpointsConfig {
			disconnectCtx, cancelDisconnect := withControlTimeout(context.Background())
			_, err := client.api.NetworkDisconnect(disconnectCtx, k, sdkClient.NetworkDisconnectOptions{
				Container: createdContainer.ID,
				Force:     true,
			})
			cancelDisconnect()
			if err != nil {
				return t.ContainerID(createdContainer.ID), err
			}
		}

		for k, v := range networkConfig.EndpointsConfig {
			connectCtx, cancelConnect := withControlTimeout(context.Background())
			_, err := client.api.NetworkConnect(connectCtx, k, sdkClient.NetworkConnectOptions{
				Container:      createdContainer.ID,
				EndpointConfig: v,
			})
			cancelConnect()
			if err != nil {
				return t.ContainerID(createdContainer.ID), err
			}
		}
	}

	createdContainerID := t.ContainerID(createdContainer.ID)
	if !c.IsRunning() && !client.ReviveStopped {
		return createdContainerID, nil
	}

	startCtx, cancelStart := withControlTimeout(context.Background())
	defer cancelStart()
	return createdContainerID, client.doStartContainer(startCtx, c, createdContainer.ID)
}

func (client dockerClient) doStartContainer(ctx context.Context, c t.Container, creationID string) error {
	name := c.Name()

	log.Debugf("Starting container %s (%s)", name, t.ContainerID(creationID).ShortID())
	if _, err := client.api.ContainerStart(ctx, creationID, sdkClient.ContainerStartOptions{}); err != nil {
		return err
	}
	return nil
}

func (client dockerClient) RenameContainer(c t.Container, newName string) error {
	ctx, cancel := withControlTimeout(context.Background())
	defer cancel()
	log.Debugf("Renaming container %s (%s) to %s", c.Name(), c.ID().ShortID(), newName)
	_, err := client.api.ContainerRename(ctx, string(c.ID()), sdkClient.ContainerRenameOptions{NewName: newName})
	return err
}

func (client dockerClient) IsContainerStale(container t.Container, params t.UpdateParams) (stale bool, latestImage t.ImageID, err error) {
	ctx := context.Background()

	if container.IsNoPull(params) {
		log.Debugf("Skipping image pull.")
	} else if err := client.PullImage(ctx, container); err != nil {
		return false, container.SafeImageID(), err
	}

	return client.HasNewImage(ctx, container)
}

func (client dockerClient) HasNewImage(parent context.Context, container t.Container) (hasNew bool, latestImage t.ImageID, err error) {
	ctx, cancel := withControlTimeout(parent)
	defer cancel()
	currentImageID := t.ImageID(container.ContainerInfo().Image)
	imageName := container.ImageName()

	imageResult, err := client.api.ImageInspect(ctx, imageName)
	if err != nil {
		return false, currentImageID, err
	}

	newImageID := t.ImageID(imageResult.ID)
	if newImageID == currentImageID {
		log.Debugf("No new images found for %s", container.Name())
		return false, currentImageID, nil
	}

	log.Infof("Found new %s image (%s)", imageName, newImageID.ShortID())
	return true, newImageID, nil
}

// PullImage pulls the latest image for the supplied container, optionally skipping if it's digest can be confirmed
// to match the one that the registry reports via a HEAD request
func (client dockerClient) PullImage(parent context.Context, container t.Container) error {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, imagePullTimeout)
	defer cancel()

	containerName := container.Name()
	imageName := container.ImageName()

	fields := log.Fields{
		"image":     imageName,
		"container": containerName,
	}

	if isPinnedImage(imageName) {
		return fmt.Errorf("container uses a pinned image, and cannot be updated by watchtower")
	}

	log.WithFields(fields).Debugf("Trying to load authentication credentials.")
	opts, err := registry.GetPullOptions(imageName)
	if err != nil {
		log.Debugf("Error loading authentication credentials %s", err)
		return err
	}
	if opts.RegistryAuth != "" {
		log.Debug("Credentials loaded")
	}

	log.WithFields(fields).Debugf("Checking if pull is needed")

	if match, err := digest.CompareDigest(ctx, container, opts.RegistryAuth); err != nil {
		headLevel := log.DebugLevel
		if client.WarnOnHeadPullFailed(container) {
			headLevel = log.WarnLevel
		}
		log.WithFields(fields).Logf(headLevel, "Could not do a head request for %q, falling back to regular pull.", imageName)
		log.WithFields(fields).Log(headLevel, "Reason: ", err)
	} else if match {
		log.Debug("No pull needed. Skipping image.")
		return nil
	} else {
		log.Debug("Digests did not match, doing a pull.")
	}

	log.WithFields(fields).Debugf("Pulling image")

	response, err := client.api.ImagePull(ctx, imageName, opts)
	if err != nil {
		log.Debugf("Error pulling image %s, %s", imageName, err)
		return err
	}

	defer func() {
		if closeErr := response.Close(); closeErr != nil {
			log.WithError(closeErr).Debug("Failed to close image pull response")
		}
	}()
	if err := response.Wait(ctx); err != nil {
		log.WithFields(fields).WithError(err).Error("Image pull failed")
		return err
	}
	return nil
}

func isPinnedImage(imageName string) bool {
	return strings.HasPrefix(imageName, "sha256:") ||
		strings.HasPrefix(imageName, "sha512:") ||
		strings.Contains(imageName, "@")
}

func (client dockerClient) RemoveImageByID(id t.ImageID) error {
	log.Infof("Removing image %s", id.ShortID())

	ctx, cancel := withControlTimeout(context.Background())
	defer cancel()
	result, err := client.api.ImageRemove(
		ctx,
		string(id),
		sdkClient.ImageRemoveOptions{
			Force: true,
		})
	if err != nil {
		return err
	}

	if log.IsLevelEnabled(log.DebugLevel) {
		deleted := strings.Builder{}
		untagged := strings.Builder{}
		for _, item := range result.Items {
			if item.Deleted != "" {
				if deleted.Len() > 0 {
					deleted.WriteString(`, `)
				}
				deleted.WriteString(t.ImageID(item.Deleted).ShortID())
			}
			if item.Untagged != "" {
				if untagged.Len() > 0 {
					untagged.WriteString(`, `)
				}
				untagged.WriteString(t.ImageID(item.Untagged).ShortID())
			}
		}
		fields := log.Fields{`deleted`: deleted.String(), `untagged`: untagged.String()}
		log.WithFields(fields).Debug("Image removal completed")
	}

	return nil
}

func (client dockerClient) ExecuteCommand(containerID t.ContainerID, command string, timeout int) (skipUpdate bool, err error) {
	return client.executeCommand(containerID, command, time.Duration(timeout)*time.Minute)
}

func (client dockerClient) executeCommand(containerID t.ContainerID, command string, timeout time.Duration) (bool, error) {
	clog := log.WithField("containerID", containerID)
	clog.Debug("Executing command in container")

	controlCtx, cancelControl := withControlTimeout(context.Background())
	execConfig := sdkClient.ExecCreateOptions{
		TTY: true,
		Cmd: []string{"sh", "-c", command},
	}
	execResult, err := client.api.ExecCreate(controlCtx, string(containerID), execConfig)
	cancelControl()
	if err != nil {
		return false, err
	}

	var ctx context.Context
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(context.Background(), timeout)
	} else {
		ctx, cancel = context.WithCancel(context.Background())
	}
	defer cancel()

	attachResult, err := client.api.ExecAttach(ctx, execResult.ID, sdkClient.ExecAttachOptions{TTY: true})
	if err != nil {
		return false, err
	}
	response := attachResult.HijackedResponse
	if response.Conn == nil {
		return false, errors.New("exec attach returned no connection")
	}

	closed := false
	closeResponse := func() {
		if !closed {
			response.Close()
			closed = true
		}
	}
	defer closeResponse()

	if timeout > 0 {
		deadline, ok := ctx.Deadline()
		if ok {
			if err := response.Conn.SetReadDeadline(deadline); err != nil {
				closeResponse()
				return false, fmt.Errorf("set exec read deadline: %w", err)
			}
		}
	}

	var writer bytes.Buffer
	written, readErr := writer.ReadFrom(response.Reader)
	closeResponse()

	var output string
	if readErr != nil {
		if timeout > 0 && (errors.Is(readErr, os.ErrDeadlineExceeded) || ctx.Err() != nil) {
			return false, execTimeoutError(ctx.Err())
		}
		clog.WithError(readErr).Debug("Failed to read command exec logs")
	} else if written > 0 {
		output = strings.TrimSpace(writer.String())
	}

	return client.waitForExecOrTimeout(ctx, execResult.ID, output)
}

func execTimeoutError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("command timed out: %w", err)
	}
	if err != nil {
		return fmt.Errorf("command canceled: %w", err)
	}
	return errors.New("command timed out")
}

func (client dockerClient) waitForExecOrTimeout(ctx context.Context, ID string, execOutput string) (bool, error) {
	for {
		inspectCtx, cancel := withControlTimeout(ctx)
		execInspect, err := client.api.ExecInspect(inspectCtx, ID, sdkClient.ExecInspectOptions{})
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return false, execTimeoutError(ctx.Err())
			}
			if errors.Is(err, context.DeadlineExceeded) {
				return false, fmt.Errorf("command timed out while inspecting status: %w", err)
			}
			return false, err
		}

		log.WithFields(log.Fields{
			"exit-code":    execInspect.ExitCode,
			"exec-id":      execInspect.ID,
			"running":      execInspect.Running,
			"container-id": execInspect.ContainerID,
		}).Debug("Awaiting timeout or completion")

		if execInspect.Running {
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false, execTimeoutError(ctx.Err())
			case <-timer.C:
			}
			continue
		}
		if len(execOutput) > 0 {
			log.Infof("Command output:\n%v", execOutput)
		}

		if execInspect.ExitCode == exTempFail {
			return true, nil
		}
		if execInspect.ExitCode > 0 {
			return false, fmt.Errorf("command exited with code %v  %s", execInspect.ExitCode, execOutput)
		}
		return false, nil
	}
}

func (client dockerClient) waitForContainerStopped(c t.Container, waitTime time.Duration) error {
	return client.waitForContainerState(c, waitTime, true)
}

func (client dockerClient) waitForContainerRemoval(c t.Container, waitTime time.Duration) error {
	return client.waitForContainerState(c, waitTime, false)
}

func (client dockerClient) waitForContainerState(c t.Container, waitTime time.Duration, detectStopped bool) error {
	if waitTime <= 0 {
		done, err := client.inspectContainerState(c, detectStopped, dockerControlTimeout)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		return errStopTimeout
	}

	deadline := time.Now().Add(waitTime)
	var lastErr error
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return stopWaitTimeoutError(lastErr)
		}
		done, inspectErr := client.inspectContainerState(c, detectStopped, min(dockerControlTimeout, remaining))
		if done {
			return nil
		}
		if inspectErr != nil {
			if !retryableInspectError(inspectErr) {
				return inspectErr
			}
			lastErr = inspectErr
		} else {
			lastErr = nil
		}
		remaining = time.Until(deadline)
		if remaining <= 0 {
			return stopWaitTimeoutError(lastErr)
		}
		timer := time.NewTimer(min(remaining, time.Second))
		<-timer.C
	}
}

func (client dockerClient) inspectContainerState(c t.Container, detectStopped bool, timeout time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result, err := client.api.ContainerInspect(ctx, string(c.ID()), sdkClient.ContainerInspectOptions{})
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return true, nil
		}
		return false, err
	}
	if detectStopped && (result.Container.State == nil || !result.Container.State.Running) {
		return true, nil
	}
	return false, nil
}

func retryableInspectError(err error) bool {
	if cerrdefs.IsInvalidArgument(err) || cerrdefs.IsUnauthorized(err) ||
		cerrdefs.IsPermissionDenied(err) || cerrdefs.IsNotImplemented(err) {
		return false
	}
	return true
}

func stopWaitTimeoutError(lastErr error) error {
	if lastErr == nil {
		return errStopTimeout
	}
	return errors.Join(errStopTimeout, lastErr)
}

func (client dockerClient) Ping(ctx context.Context) error {
	if client.api == nil {
		return errors.New("docker client is not initialized")
	}
	pingCtx, cancel := withControlTimeout(ctx)
	defer cancel()
	_, err := client.api.Ping(pingCtx, sdkClient.PingOptions{NegotiateAPIVersion: true})
	return err
}

func (client dockerClient) Close() error {
	if client.api == nil {
		return nil
	}
	return client.api.Close()
}
