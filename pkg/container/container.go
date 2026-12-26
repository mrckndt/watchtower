// Package container contains code related to dealing with docker containers
package container

import (
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/mrckndt/watchtower/internal/util"
	wt "github.com/mrckndt/watchtower/pkg/types"
	"github.com/sirupsen/logrus"

	dockerspec "github.com/moby/docker-image-spec/specs-go/v1"
	dockercontainer "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
)

// NewContainer returns a new Container instance instantiated with the
// specified ContainerInfo and ImageInfo structs.
func NewContainer(containerInfo *dockercontainer.InspectResponse, imageInfo *image.InspectResponse) *Container {
	return &Container{
		containerInfo: containerInfo,
		imageInfo:     imageInfo,
	}
}

// Container represents a running Docker container.
type Container struct {
	LinkedToRestarting bool
	Stale              bool

	containerInfo *dockercontainer.InspectResponse
	imageInfo     *image.InspectResponse
}

// IsLinkedToRestarting returns the current value of the LinkedToRestarting field for the container
func (c *Container) IsLinkedToRestarting() bool {
	return c.LinkedToRestarting
}

// IsStale returns the current value of the Stale field for the container
func (c *Container) IsStale() bool {
	return c.Stale
}

// SetLinkedToRestarting sets the LinkedToRestarting field for the container
func (c *Container) SetLinkedToRestarting(value bool) {
	c.LinkedToRestarting = value
}

// SetStale implements sets the Stale field for the container
func (c *Container) SetStale(value bool) {
	c.Stale = value
}

// ContainerInfo fetches JSON info for the container
func (c Container) ContainerInfo() *dockercontainer.InspectResponse {
	return c.containerInfo
}

// ID returns the Docker container ID.
func (c Container) ID() wt.ContainerID {
	if c.containerInfo == nil {
		return ""
	}
	return wt.ContainerID(c.containerInfo.ID)
}

// IsRunning returns a boolean flag indicating whether or not the current
// container is running. The status is determined by the value of the
// container's "State.Running" property.
func (c Container) IsRunning() bool {
	return c.containerInfo != nil && c.containerInfo.State != nil && c.containerInfo.State.Running
}

// IsRestarting returns a boolean flag indicating whether or not the current
// container is restarting. The status is determined by the value of the
// container's "State.Restarting" property.
func (c Container) IsRestarting() bool {
	return c.containerInfo != nil && c.containerInfo.State != nil && c.containerInfo.State.Restarting
}

// Name returns the Docker container name.
func (c Container) Name() string {
	if c.containerInfo == nil {
		return ""
	}
	return c.containerInfo.Name
}

// ImageID returns the ID of the Docker image that was used to start the
// container. May cause nil dereference if imageInfo is not set!
func (c Container) ImageID() wt.ImageID {
	return wt.ImageID(c.imageInfo.ID)
}

// SafeImageID returns the ID of the Docker image that was used to start the container if available,
// otherwise returns an empty string
func (c Container) SafeImageID() wt.ImageID {
	if c.imageInfo == nil {
		return ""
	}
	return wt.ImageID(c.imageInfo.ID)
}

// ImageName returns the name of the Docker image that was used to start the
// container. If the original image was specified without a particular tag, the
// "latest" tag is assumed.
func (c Container) ImageName() string {
	// Compatibility w/ Zodiac deployments
	imageName, ok := c.getLabelValue(zodiacLabel)
	if !ok {
		imageName = c.getImageFromConfig()
	}

	return ensureDefaultImageTag(imageName)
}

func (c Container) getImageFromConfig() string {
	if c.containerInfo == nil || c.containerInfo.Config == nil {
		return ""
	}
	return c.containerInfo.Config.Image
}

func ensureDefaultImageTag(imageName string) string {
	if imageName == "" || strings.Contains(imageName, "@") {
		return imageName
	}
	lastSlash := strings.LastIndexByte(imageName, '/')
	if strings.LastIndexByte(imageName, ':') > lastSlash {
		return imageName
	}
	return imageName + ":latest"
}

// Enabled returns the value of the container enabled label and if the label
// was set.
func (c Container) Enabled() (bool, bool) {
	rawBool, ok := c.getLabelValue(enableLabel)
	if !ok {
		return false, false
	}

	parsedBool, err := strconv.ParseBool(rawBool)
	if err != nil {
		return false, false
	}

	return parsedBool, true
}

// IsMonitorOnly returns whether the container should only be monitored based on values of
// the monitor-only label, the monitor-only argument and the label-take-precedence argument.
func (c Container) IsMonitorOnly(params wt.UpdateParams) bool {
	return c.getContainerOrGlobalBool(params.MonitorOnly, monitorOnlyLabel, params.LabelPrecedence)
}

// IsNoPull returns whether the image should be pulled based on values of
// the no-pull label, the no-pull argument and the label-take-precedence argument.
func (c Container) IsNoPull(params wt.UpdateParams) bool {
	return c.getContainerOrGlobalBool(params.NoPull, noPullLabel, params.LabelPrecedence)
}

func (c Container) getContainerOrGlobalBool(globalVal bool, label string, contPrecedence bool) bool {
	if contVal, err := c.getBoolLabelValue(label); err != nil {
		if !errors.Is(err, errorLabelNotFound) {
			logrus.WithField("error", err).WithField("label", label).Warn("Failed to parse label value")
		}
		return globalVal
	} else {
		if contPrecedence {
			return contVal
		} else {
			return contVal || globalVal
		}
	}
}

// Scope returns the value of the scope UID label and if the label
// was set.
func (c Container) Scope() (string, bool) {
	rawString, ok := c.getLabelValue(scope)
	if !ok {
		return "", false
	}

	return rawString, true
}

// Links returns a list containing the names of all the containers to which
// this container is linked.
func (c Container) Links() []string {
	var links []string

	dependsOnLabelValue := c.getLabelValueOrEmpty(dependsOnLabel)

	if dependsOnLabelValue != "" {
		for link := range strings.SplitSeq(dependsOnLabelValue, ",") {
			// Since the container names need to start with '/', let's prepend it if it's missing
			if !strings.HasPrefix(link, "/") {
				link = "/" + link
			}
			links = append(links, link)
		}

		return links
	}

	if (c.containerInfo != nil) && (c.containerInfo.HostConfig != nil) {
		for _, link := range c.containerInfo.HostConfig.Links {
			name, _, _ := strings.Cut(link, ":")
			links = append(links, name)
		}

		// If the container uses another container for networking, it can be considered an implicit link
		// since the container would stop working if the network supplier were to be recreated
		networkMode := c.containerInfo.HostConfig.NetworkMode
		if networkMode.IsContainer() {
			links = append(links, networkMode.ConnectedContainer())
		}
	}

	return links
}

// ToRestart return whether the container should be restarted, either because
// is stale or linked to another stale container.
func (c Container) ToRestart() bool {
	return c.Stale || c.LinkedToRestarting
}

// IsWatchtower returns a boolean flag indicating whether or not the current
// container is the watchtower container itself. The watchtower container is
// identified by the presence of the "com.centurylinklabs.watchtower" label in
// the container metadata.
func (c Container) IsWatchtower() bool {
	if c.containerInfo == nil || c.containerInfo.Config == nil {
		return false
	}
	return ContainsWatchtowerLabel(c.containerInfo.Config.Labels)
}

// PreUpdateTimeout checks whether a container has a specific timeout set
// for how long the pre-update command is allowed to run. This value is expressed
// either as an integer, in minutes, or as 0 which will allow the command/script
// to run indefinitely. Users should be cautious with the 0 option, as that
// could result in watchtower waiting forever.
func (c Container) PreUpdateTimeout() int {
	return c.updateTimeout(preUpdateTimeoutLabel)
}

// PostUpdateTimeout checks whether a container has a specific timeout set
// for how long the post-update command is allowed to run. This value is expressed
// either as an integer, in minutes, or as 0 which will allow the command/script
// to run indefinitely. Users should be cautious with the 0 option, as that
// could result in watchtower waiting forever.
func (c Container) PostUpdateTimeout() int {
	return c.updateTimeout(postUpdateTimeoutLabel)
}

func (c Container) updateTimeout(label string) int {
	val := c.getLabelValueOrEmpty(label)
	minutes, err := strconv.Atoi(val)
	if err != nil || val == "" {
		return 1
	}
	return minutes
}

// StopSignal returns the custom stop signal (if any) from the container label,
// container config, or image config. If none is configured, the empty string
// is returned.
func (c Container) StopSignal() string {
	if signal := c.getLabelValueOrEmpty(signalLabel); signal != "" {
		return signal
	}
	if c.containerInfo != nil && c.containerInfo.Config != nil && c.containerInfo.Config.StopSignal != "" {
		return c.containerInfo.Config.StopSignal
	}
	if c.imageInfo != nil && c.imageInfo.Config != nil && c.imageInfo.Config.StopSignal != "" {
		return c.imageInfo.Config.StopSignal
	}
	return ""
}

// GetCreateConfig returns the container's current Config converted into a format
// that can be re-submitted to the Docker create API.
//
// Ideally, we'd just be able to take the ContainerConfig from the old container
// and use it as the starting point for creating the new container; however,
// the ContainerConfig that comes back from the Inspect call merges the default
// configuration (the stuff specified in the metadata for the image itself)
// with the overridden configuration (the stuff that you might specify as part
// of the "docker run").
//
// In order to avoid unintentionally overriding the
// defaults in the new image we need to separate the override options from the
// default options. To do this we have to compare the ContainerConfig for the
// running container with the ContainerConfig from the image that container was
// started from. This function returns a ContainerConfig which contains just
// the options overridden at runtime.
func (c Container) GetCreateConfig() *dockercontainer.Config {
	if c.containerInfo == nil || c.containerInfo.Config == nil {
		return nil
	}
	configCopy := *c.containerInfo.Config
	config := &configCopy
	if config.Healthcheck != nil {
		healthcheckCopy := *config.Healthcheck
		config.Healthcheck = &healthcheckCopy
	}
	config.ExposedPorts = maps.Clone(config.ExposedPorts)
	hostConfig := c.containerInfo.HostConfig
	if hostConfig == nil {
		hostConfig = &dockercontainer.HostConfig{}
	}
	imageConfig := &dockerspec.DockerOCIImageConfig{}
	if c.imageInfo != nil && c.imageInfo.Config != nil {
		imageConfig = c.imageInfo.Config
	}

	if config.WorkingDir == imageConfig.WorkingDir {
		config.WorkingDir = ""
	}

	if config.User == imageConfig.User {
		config.User = ""
	}

	if hostConfig.NetworkMode.IsContainer() {
		config.Hostname = ""
	}

	// When sharing the host's UTS namespace, inspect reports the host's
	// hostname and domain name. The daemon rejects creating a container with
	// both a hostname and UTS mode "host" set, so they must not be passed on.
	if hostConfig.UTSMode.IsHost() {
		config.Hostname = ""
		config.Domainname = ""
	}

	if util.SliceEqual(config.Entrypoint, imageConfig.Entrypoint) {
		config.Entrypoint = nil
		if util.SliceEqual(config.Cmd, imageConfig.Cmd) {
			config.Cmd = nil
		}
	}

	// Clear HEALTHCHECK configuration (if default)
	if config.Healthcheck != nil && imageConfig.Healthcheck != nil {
		if util.SliceEqual(config.Healthcheck.Test, imageConfig.Healthcheck.Test) {
			config.Healthcheck.Test = nil
		}

		if config.Healthcheck.Retries == imageConfig.Healthcheck.Retries {
			config.Healthcheck.Retries = 0
		}

		if config.Healthcheck.Interval == imageConfig.Healthcheck.Interval {
			config.Healthcheck.Interval = 0
		}

		if config.Healthcheck.Timeout == imageConfig.Healthcheck.Timeout {
			config.Healthcheck.Timeout = 0
		}

		if config.Healthcheck.StartPeriod == imageConfig.Healthcheck.StartPeriod {
			config.Healthcheck.StartPeriod = 0
		}

		if config.Healthcheck.StartInterval == imageConfig.Healthcheck.StartInterval {
			config.Healthcheck.StartInterval = 0
		}
	}

	config.Env = util.SliceSubtract(config.Env, imageConfig.Env)

	config.Labels = util.StringMapSubtract(config.Labels, imageConfig.Labels)

	config.Volumes = util.StructMapSubtract(config.Volumes, imageConfig.Volumes)

	// subtract ports exposed in image from container
	for k := range config.ExposedPorts {
		if _, ok := imageConfig.ExposedPorts[k.String()]; ok {
			delete(config.ExposedPorts, k)
		}
	}
	for p := range hostConfig.PortBindings {
		if config.ExposedPorts == nil {
			config.ExposedPorts = make(network.PortSet)
		}
		config.ExposedPorts[p] = struct{}{}
	}

	config.Image = c.ImageName()
	return config
}

// GetCreateHostConfig returns the container's current HostConfig with any links
// re-written so that they can be re-submitted to the Docker create API.
func (c Container) GetCreateHostConfig() *dockercontainer.HostConfig {
	if c.containerInfo == nil || c.containerInfo.HostConfig == nil {
		return nil
	}
	hostConfigCopy := *c.containerInfo.HostConfig
	hostConfig := &hostConfigCopy
	var links []string
	if len(hostConfig.Links) > 0 {
		links = make([]string, 0, len(hostConfig.Links))
		for _, link := range hostConfig.Links {
			colon := strings.Index(link, ":")
			slash := strings.LastIndex(link, "/")
			if colon <= 0 || colon == len(link)-1 || slash <= colon || slash == len(link)-1 {
				logrus.WithField("link", link).Warn("Skipping malformed container link")
				continue
			}
			name := link[:colon]
			alias := link[slash:]
			links = append(links, fmt.Sprintf("%s:%s", name, alias))
		}
	}
	hostConfig.Links = links

	return hostConfig
}

// HasImageInfo returns whether image information could be retrieved for the container
func (c Container) HasImageInfo() bool {
	return c.imageInfo != nil
}

// ImageInfo fetches the ImageInspect data of the current container
func (c Container) ImageInfo() *image.InspectResponse {
	return c.imageInfo
}

// VerifyConfiguration checks the container and image configurations for nil references to make sure
// that the container can be recreated once deleted
func (c Container) VerifyConfiguration() error {
	if c.imageInfo == nil {
		return errorNoImageInfo
	}

	containerInfo := c.ContainerInfo()
	if containerInfo == nil {
		return errorNoContainerInfo
	}

	containerConfig := containerInfo.Config
	if containerConfig == nil {
		return errorInvalidConfig
	}

	hostConfig := containerInfo.HostConfig
	if hostConfig == nil {
		return errorInvalidConfig
	}

	// Instead of returning an error here, we just create an empty map
	// This should allow for updating containers where the exposed ports are missing
	if len(hostConfig.PortBindings) > 0 && containerConfig.ExposedPorts == nil {
		containerConfig.ExposedPorts = make(network.PortSet)
	}

	return nil
}
