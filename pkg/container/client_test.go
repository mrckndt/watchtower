package container

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/containerd/errdefs"
	dockerContainer "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	cli "github.com/moby/moby/client"
	"github.com/mrckndt/watchtower/internal/util"
	"github.com/mrckndt/watchtower/pkg/container/mocks"
	"github.com/mrckndt/watchtower/pkg/filters"
	t "github.com/mrckndt/watchtower/pkg/types"
	"github.com/onsi/gomega/gbytes"
	"github.com/onsi/gomega/ghttp"
	"github.com/sirupsen/logrus"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	gt "github.com/onsi/gomega/types"
)

var _ = Describe("the client", func() {
	var docker *cli.Client
	var mockServer *ghttp.Server
	BeforeEach(func() {
		mockServer = ghttp.NewServer()
		var err error
		docker, err = cli.New(
			cli.WithHost(mockServer.URL()),
			cli.WithHTTPClient(mockServer.HTTPTestServer.Client()),
			cli.WithAPIVersion("1.57"))
		Expect(err).NotTo(HaveOccurred())
	})
	AfterEach(func() {
		mockServer.Close()
	})
	Describe("WarnOnHeadPullFailed", func() {
		containerUnknown := MockContainer(WithImageName("unknown.repo/prefix/imagename:latest"))
		containerKnown := MockContainer(WithImageName("docker.io/prefix/imagename:latest"))

		When(`warn on head failure is set to "always"`, func() {
			c := dockerClient{WarnOnHeadFailed: WarnAlways}
			It("should always return true", func() {
				Expect(c.WarnOnHeadPullFailed(containerUnknown)).To(BeTrue())
				Expect(c.WarnOnHeadPullFailed(containerKnown)).To(BeTrue())
			})
		})
		When(`warn on head failure is set to "auto"`, func() {
			c := dockerClient{WarnOnHeadFailed: WarnAuto}
			It("should return false for unknown repos", func() {
				Expect(c.WarnOnHeadPullFailed(containerUnknown)).To(BeFalse())
			})
			It("should return true for known repos", func() {
				Expect(c.WarnOnHeadPullFailed(containerKnown)).To(BeTrue())
			})
		})
		When(`warn on head failure is set to "never"`, func() {
			c := dockerClient{WarnOnHeadFailed: WarnNever}
			It("should never return true", func() {
				Expect(c.WarnOnHeadPullFailed(containerUnknown)).To(BeFalse())
				Expect(c.WarnOnHeadPullFailed(containerKnown)).To(BeFalse())
			})
		})
	})
	When("pulling the latest image", func() {
		When("the image consist of a pinned hash", func() {
			It("should gracefully fail with a useful message", func() {
				c := dockerClient{}
				pinnedContainer := MockContainer(WithImageName("sha256:fa5269854a5e615e51a72b17ad3fd1e01268f278a6684c8ed3c5f0cdce3f230b"))
				err := c.PullImage(context.Background(), pinnedContainer)
				Expect(err).To(MatchError(`container uses a pinned image, and cannot be updated by watchtower`))
			})
		})
	})
	When("removing a running container", func() {
		When("the container still exist after stopping", func() {
			It("should attempt to remove the container", func() {
				container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))
				containerStopped := MockContainer(WithContainerState(dockerContainer.State{Running: false}))

				cid := container.ContainerInfo().ID
				mockServer.AppendHandlers(
					mocks.KillContainerHandler(cid, mocks.Found),
					mocks.GetContainerHandler(cid, containerStopped.ContainerInfo()),
					mocks.RemoveContainerHandler(cid, mocks.Found),
					mocks.GetContainerHandler(cid, nil),
				)

				Expect(dockerClient{api: docker}.StopContainer(container, time.Minute)).To(Succeed())
			})
		})
		When("the container does not exist after stopping", func() {
			It("should not cause an error", func() {
				container := MockContainer(WithContainerState(dockerContainer.State{Running: true}))

				cid := container.ContainerInfo().ID
				mockServer.AppendHandlers(
					mocks.KillContainerHandler(cid, mocks.Found),
					mocks.GetContainerHandler(cid, nil),
					mocks.RemoveContainerHandler(cid, mocks.Missing),
				)

				Expect(dockerClient{api: docker}.StopContainer(container, time.Minute)).To(Succeed())
			})
		})
	})
	When("removing a image", func() {
		When("debug logging is enabled", func() {
			It("should log removed and untagged images", func() {
				imageA := util.GenerateRandomSHA256()
				imageAParent := util.GenerateRandomSHA256()
				images := map[string][]string{imageA: {imageAParent}}
				mockServer.AppendHandlers(mocks.RemoveImageHandler(images))
				c := dockerClient{api: docker}

				resetLogrus, logbuf := captureLogrus(logrus.DebugLevel)
				defer resetLogrus()

				Expect(c.RemoveImageByID(t.ImageID(imageA))).To(Succeed())

				shortA := t.ImageID(imageA).ShortID()
				shortAParent := t.ImageID(imageAParent).ShortID()

				Eventually(logbuf).Should(gbytes.Say(`deleted="%v, %v" untagged="?%v"?`, shortA, shortAParent, shortA))
			})
		})
		When("image is not found", func() {
			It("should return an error", func() {
				image := util.GenerateRandomSHA256()
				mockServer.AppendHandlers(mocks.RemoveImageHandler(nil))
				c := dockerClient{api: docker}

				err := c.RemoveImageByID(t.ImageID(image))
				Expect(errdefs.IsNotFound(err)).To(BeTrue())
			})
		})
	})
	When("listing containers", func() {
		When("no filter is provided", func() {
			It("should return all available containers", func() {
				mockServer.AppendHandlers(mocks.ListContainersHandler("running"))
				mockServer.AppendHandlers(mocks.GetContainerHandlers(&mocks.Watchtower, &mocks.Running)...)
				client := dockerClient{
					api:           docker,
					ClientOptions: ClientOptions{},
				}
				containers, err := client.ListContainers(filters.NoFilter)
				Expect(err).NotTo(HaveOccurred())
				Expect(containers).To(HaveLen(2))
			})
		})
		When("a filter matching nothing", func() {
			It("should return an empty array", func() {
				mockServer.AppendHandlers(mocks.ListContainersHandler("running"))
				mockServer.AppendHandlers(mocks.GetContainerHandlers(&mocks.Watchtower, &mocks.Running)...)
				filter := filters.FilterByNames([]string{"lollercoaster"}, filters.NoFilter)
				client := dockerClient{
					api:           docker,
					ClientOptions: ClientOptions{},
				}
				containers, err := client.ListContainers(filter)
				Expect(err).NotTo(HaveOccurred())
				Expect(containers).To(BeEmpty())
			})
		})
		When("a watchtower filter is provided", func() {
			It("should return only the watchtower container", func() {
				mockServer.AppendHandlers(mocks.ListContainersHandler("running"))
				mockServer.AppendHandlers(mocks.GetContainerHandlers(&mocks.Watchtower, &mocks.Running)...)
				client := dockerClient{
					api:           docker,
					ClientOptions: ClientOptions{},
				}
				containers, err := client.ListContainers(filters.WatchtowerContainersFilter)
				Expect(err).NotTo(HaveOccurred())
				Expect(containers).To(ConsistOf(withContainerImageName(Equal("mrckndt/watchtower:latest"))))
			})
		})
		When(`include stopped is enabled`, func() {
			It("should return both stopped and running containers", func() {
				mockServer.AppendHandlers(mocks.ListContainersHandler("running", "exited", "created"))
				mockServer.AppendHandlers(mocks.GetContainerHandlers(&mocks.Stopped, &mocks.Watchtower, &mocks.Running)...)
				client := dockerClient{
					api:            docker,
					IncludeStopped: true,
				}
				containers, err := client.ListContainers(filters.NoFilter)
				Expect(err).NotTo(HaveOccurred())
				Expect(containers).To(ContainElement(havingRunningState(false)))
			})
		})
		When(`include restarting is enabled`, func() {
			It("should return both restarting and running containers", func() {
				mockServer.AppendHandlers(mocks.ListContainersHandler("running", "restarting"))
				mockServer.AppendHandlers(mocks.GetContainerHandlers(&mocks.Watchtower, &mocks.Running, &mocks.Restarting)...)
				client := dockerClient{
					api:               docker,
					IncludeRestarting: true,
				}
				containers, err := client.ListContainers(filters.NoFilter)
				Expect(err).NotTo(HaveOccurred())
				Expect(containers).To(ContainElement(havingRestartingState(true)))
			})
		})
		When(`include restarting is disabled`, func() {
			It("should not return restarting containers", func() {
				mockServer.AppendHandlers(mocks.ListContainersHandler("running"))
				mockServer.AppendHandlers(mocks.GetContainerHandlers(&mocks.Watchtower, &mocks.Running)...)
				client := dockerClient{
					api:               docker,
					IncludeRestarting: false,
				}
				containers, err := client.ListContainers(filters.NoFilter)
				Expect(err).NotTo(HaveOccurred())
				Expect(containers).NotTo(ContainElement(havingRestartingState(true)))
			})
		})
		When(`a container uses container network mode`, func() {
			When(`the network container can be resolved`, func() {
				It("should return the container name instead of the ID", func() {
					consumerContainerRef := mocks.NetConsumerOK
					mockServer.AppendHandlers(mocks.GetContainerHandlers(&consumerContainerRef)...)
					client := dockerClient{
						api:           docker,
						ClientOptions: ClientOptions{},
					}
					container, err := client.GetContainer(consumerContainerRef.ContainerID())
					Expect(err).NotTo(HaveOccurred())
					networkMode := container.ContainerInfo().HostConfig.NetworkMode
					Expect(networkMode.ConnectedContainer()).To(Equal(mocks.NetSupplierContainerName))
				})
			})
			When(`the network container cannot be resolved`, func() {
				It("should still return the container ID", func() {
					consumerContainerRef := mocks.NetConsumerInvalidSupplier
					mockServer.AppendHandlers(mocks.GetContainerHandlers(&consumerContainerRef)...)
					client := dockerClient{
						api:           docker,
						ClientOptions: ClientOptions{},
					}
					container, err := client.GetContainer(consumerContainerRef.ContainerID())
					Expect(err).NotTo(HaveOccurred())
					networkMode := container.ContainerInfo().HostConfig.NetworkMode
					Expect(networkMode.ConnectedContainer()).To(Equal(mocks.NetSupplierNotFoundID))
				})
			})
		})
	})
	Describe(`ExecuteCommand`, func() {
		When(`logging`, func() {
			It("should include container id field", func() {
				client := dockerClient{
					api:           docker,
					ClientOptions: ClientOptions{},
				}

				// Capture logrus output in buffer
				resetLogrus, logbuf := captureLogrus(logrus.DebugLevel)
				defer resetLogrus()

				user := ""
				containerID := t.ContainerID("ex-cont-id")
				execID := "ex-exec-id"
				cmd := "exec-cmd"

				mockServer.AppendHandlers(
					// API.ContainerExecCreate
					ghttp.CombineHandlers(
						ghttp.VerifyRequest("POST", HaveSuffix("containers/%v/exec", containerID)),
						ghttp.VerifyJSONRepresenting(dockerContainer.ExecCreateRequest{
							User: user,
							Tty:  true,
							Cmd: []string{
								"sh",
								"-c",
								cmd,
							},
						}),
						ghttp.RespondWithJSONEncoded(http.StatusOK, dockerContainer.ExecCreateResponse{ID: execID}),
					),
					// API.ContainerExecStart
					ghttp.CombineHandlers(
						ghttp.VerifyRequest("POST", HaveSuffix("exec/%v/start", execID)),
						ghttp.VerifyJSONRepresenting(dockerContainer.ExecStartRequest{
							Detach: false,
							Tty:    true,
						}),
						ghttp.RespondWith(http.StatusOK, nil),
					),
					// API.ContainerExecInspect
					ghttp.CombineHandlers(
						ghttp.VerifyRequest("GET", HaveSuffix("exec/ex-exec-id/json")),
						ghttp.RespondWithJSONEncoded(http.StatusOK, dockerContainer.ExecInspectResponse{
							ID:       execID,
							Running:  false,
							ExitCode: nil,
							ProcessConfig: &dockerContainer.ExecProcessConfig{
								Tty:        true,
								Entrypoint: "sh",
								Arguments:  []string{"-c", cmd},
								User:       user,
							},
							ContainerID: string(containerID),
						}),
					),
				)

				_, err := client.ExecuteCommand(containerID, cmd, 1)
				Expect(err).NotTo(HaveOccurred())
				// Note: Since Execute requires opening up a raw TCP stream to the daemon for the output, this will fail
				// when using the mock API server. Regardless of the outcome, the log should include the container ID
				Eventually(logbuf).Should(gbytes.Say(`containerID="?ex-cont-id"?`))
			})
		})
	})
	Describe(`GetNetworkConfig`, func() {
		When(`providing a container with network aliases`, func() {
			It(`should omit the container ID alias without mutating inspected data`, func() {
				client := dockerClient{
					api:               docker,
					IncludeRestarting: false,
				}
				container := MockContainer(WithImageName("docker.io/prefix/imagename:latest"))

				aliases := []string{"One", "Two", container.ID().ShortID(), "Four"}
				endpoints := map[string]*network.EndpointSettings{
					`test`: {Aliases: aliases},
				}
				container.containerInfo.NetworkSettings = &dockerContainer.NetworkSettings{Networks: endpoints}
				Expect(container.ContainerInfo().NetworkSettings.Networks[`test`].Aliases).To(Equal(aliases))
				Expect(client.GetNetworkConfig(container).EndpointsConfig[`test`].Aliases).To(Equal([]string{"One", "Two", "Four"}))
				Expect(container.ContainerInfo().NetworkSettings.Networks[`test`].Aliases).To(Equal(aliases))
			})
		})
		When(`providing inspected endpoint state`, func() {
			It(`should preserve configuration and clear runtime fields`, func() {
				client := dockerClient{api: docker}
				container := MockContainer(WithImageName("docker.io/prefix/imagename:latest"))
				ip, err := netip.ParseAddr("172.17.0.2")
				Expect(err).NotTo(HaveOccurred())
				ipv6, err := netip.ParseAddr("2001:db8::2")
				Expect(err).NotTo(HaveOccurred())
				hw, err := net.ParseMAC("02:42:ac:11:00:02")
				Expect(err).NotTo(HaveOccurred())
				original := &network.EndpointSettings{
					Aliases:             []string{"One", container.ID().ShortID(), "Two"},
					IPAMConfig:          &network.EndpointIPAMConfig{IPv4Address: ip},
					Links:               []string{"other:alias"},
					DriverOpts:          map[string]string{"opt": "value"},
					GwPriority:          10,
					NetworkID:           "network-id",
					EndpointID:          "endpoint-id",
					Gateway:             ip,
					IPAddress:           ip,
					IPPrefixLen:         16,
					MacAddress:          network.HardwareAddr(hw),
					IPv6Gateway:         ipv6,
					GlobalIPv6Address:   ipv6,
					GlobalIPv6PrefixLen: 64,
					DNSNames:            []string{"name"},
				}
				container.containerInfo.NetworkSettings = &dockerContainer.NetworkSettings{
					Networks: map[string]*network.EndpointSettings{
						"test": original,
						"nil":  nil,
					},
				}

				config := client.GetNetworkConfig(container)
				Expect(config.EndpointsConfig["nil"]).To(BeNil())
				ep := config.EndpointsConfig["test"]
				Expect(ep).NotTo(BeNil())
				Expect(ep.Aliases).To(Equal([]string{"One", "Two"}))
				Expect(ep.IPAMConfig).To(Equal(original.IPAMConfig))
				Expect(ep.Links).To(Equal([]string{"other:alias"}))
				Expect(ep.DriverOpts).To(Equal(map[string]string{"opt": "value"}))
				Expect(ep.GwPriority).To(Equal(10))
				Expect(ep.MacAddress).To(Equal(original.MacAddress))
				Expect(ep.NetworkID).To(BeEmpty())
				Expect(ep.EndpointID).To(BeEmpty())
				Expect(ep.Gateway).To(Equal(netip.Addr{}))
				Expect(ep.IPAddress).To(Equal(netip.Addr{}))
				Expect(ep.IPPrefixLen).To(Equal(0))
				Expect(ep.IPv6Gateway).To(Equal(netip.Addr{}))
				Expect(ep.GlobalIPv6Address).To(Equal(netip.Addr{}))
				Expect(ep.GlobalIPv6PrefixLen).To(Equal(0))
				Expect(ep.DNSNames).To(BeNil())
				Expect(original.NetworkID).To(Equal("network-id"))
				Expect(original.IPAddress).To(Equal(ip))
			})
			It(`should clear the MAC address on API versions below 1.44`, func() {
				oldClient, err := cli.New(cli.WithAPIVersion("1.43"))
				Expect(err).NotTo(HaveOccurred())
				container := MockContainer()
				hw, err := net.ParseMAC("02:42:ac:11:00:02")
				Expect(err).NotTo(HaveOccurred())
				container.containerInfo.NetworkSettings = &dockerContainer.NetworkSettings{
					Networks: map[string]*network.EndpointSettings{
						"test": {MacAddress: network.HardwareAddr(hw)},
					},
				}
				Expect(dockerClient{api: oldClient}.GetNetworkConfig(container).EndpointsConfig["test"].MacAddress).To(BeNil())
			})
			It(`should clear the MAC address for a watchtower self-update`, func() {
				container := MockContainer(WithLabels(map[string]string{"com.centurylinklabs.watchtower": "true"}))
				hw, err := net.ParseMAC("02:42:ac:11:00:02")
				Expect(err).NotTo(HaveOccurred())
				container.containerInfo.NetworkSettings = &dockerContainer.NetworkSettings{
					Networks: map[string]*network.EndpointSettings{
						"test": {MacAddress: network.HardwareAddr(hw)},
					},
				}
				Expect(dockerClient{api: docker}.GetNetworkConfig(container).EndpointsConfig["test"].MacAddress).To(BeNil())
			})
		})
	})
	Describe(`StartContainer`, func() {
		It(`should create with the full sanitized network config and start it`, func() {
			container := MockContainer(WithImageName("docker.io/prefix/imagename:latest"))
			container.containerInfo.State = &dockerContainer.State{Running: true}
			hw, err := net.ParseMAC("02:42:ac:11:00:02")
			Expect(err).NotTo(HaveOccurred())
			ip, err := netip.ParseAddr("172.17.0.2")
			Expect(err).NotTo(HaveOccurred())
			container.containerInfo.NetworkSettings = &dockerContainer.NetworkSettings{
				Networks: map[string]*network.EndpointSettings{
					"test": {
						Aliases:    []string{container.ID().ShortID(), "alias"},
						MacAddress: network.HardwareAddr(hw),
						IPAddress:  ip,
					},
				},
			}

			var createRequest dockerContainer.CreateRequest
			mockServer.AppendHandlers(
				ghttp.CombineHandlers(
					ghttp.VerifyRequest("POST", HaveSuffix("/containers/create")),
					func(w http.ResponseWriter, r *http.Request) {
						body, readErr := io.ReadAll(r.Body)
						if readErr != nil {
							ghttp.RespondWith(http.StatusInternalServerError, readErr.Error())(w, r)
							return
						}
						if unmarshalErr := json.Unmarshal(body, &createRequest); unmarshalErr != nil {
							ghttp.RespondWith(http.StatusBadRequest, unmarshalErr.Error())(w, r)
							return
						}
						ghttp.RespondWithJSONEncoded(http.StatusCreated, dockerContainer.CreateResponse{ID: "created-id"})(w, r)
					},
				),
				ghttp.CombineHandlers(
					ghttp.VerifyRequest("POST", HaveSuffix("/containers/created-id/start")),
					ghttp.RespondWith(http.StatusNoContent, nil),
				),
			)
			client := dockerClient{api: docker}
			id, err := client.StartContainer(container)
			Expect(err).NotTo(HaveOccurred())
			Expect(id).To(Equal(t.ContainerID("created-id")))
			Expect(createRequest.NetworkingConfig).NotTo(BeNil())
			ep := createRequest.NetworkingConfig.EndpointsConfig["test"]
			Expect(ep).NotTo(BeNil())
			Expect(ep.Aliases).To(Equal([]string{"alias"}))
			Expect(ep.IPAddress).To(Equal(netip.Addr{}))
			Expect(ep.MacAddress).To(Equal(network.HardwareAddr(hw)))
		})
		It(`should keep the single-endpoint flow for API versions before 1.44`, func() {
			legacyClient, err := cli.New(
				cli.WithHost(mockServer.URL()),
				cli.WithHTTPClient(mockServer.HTTPTestServer.Client()),
				cli.WithAPIVersion("1.43"))
			Expect(err).NotTo(HaveOccurred())
			container := MockContainer(WithImageName("docker.io/prefix/imagename:latest"))
			container.containerInfo.State = &dockerContainer.State{Running: true}
			container.containerInfo.NetworkSettings = &dockerContainer.NetworkSettings{
				Networks: map[string]*network.EndpointSettings{
					"net1": {},
					"net2": {},
				},
			}

			var createRequest dockerContainer.CreateRequest
			mockServer.AppendHandlers(
				ghttp.CombineHandlers(
					ghttp.VerifyRequest("POST", HaveSuffix("/containers/create")),
					func(w http.ResponseWriter, r *http.Request) {
						body, readErr := io.ReadAll(r.Body)
						if readErr != nil {
							ghttp.RespondWith(http.StatusInternalServerError, readErr.Error())(w, r)
							return
						}
						if unmarshalErr := json.Unmarshal(body, &createRequest); unmarshalErr != nil {
							ghttp.RespondWith(http.StatusBadRequest, unmarshalErr.Error())(w, r)
							return
						}
						ghttp.RespondWithJSONEncoded(http.StatusCreated, dockerContainer.CreateResponse{ID: "created-id"})(w, r)
					},
				),
				ghttp.CombineHandlers(
					ghttp.VerifyRequest("POST", MatchRegexp("/networks/net[12]/disconnect")),
					ghttp.RespondWith(http.StatusNoContent, nil),
				),
				ghttp.CombineHandlers(
					ghttp.VerifyRequest("POST", MatchRegexp("/networks/net[12]/connect")),
					ghttp.RespondWith(http.StatusOK, nil),
				),
				ghttp.CombineHandlers(
					ghttp.VerifyRequest("POST", MatchRegexp("/networks/net[12]/connect")),
					ghttp.RespondWith(http.StatusOK, nil),
				),
				ghttp.CombineHandlers(
					ghttp.VerifyRequest("POST", HaveSuffix("/containers/created-id/start")),
					ghttp.RespondWith(http.StatusNoContent, nil),
				),
			)
			id, err := dockerClient{api: legacyClient}.StartContainer(container)
			Expect(err).NotTo(HaveOccurred())
			Expect(id).To(Equal(t.ContainerID("created-id")))
			Expect(createRequest.NetworkingConfig).NotTo(BeNil())
			Expect(createRequest.NetworkingConfig.EndpointsConfig).To(HaveLen(1))
		})
	})
})

var _ = Describe("legacy network creation flow", func() {
	It("should create with one endpoint and connect the remaining networks on API below 1.44", func() {
		mockServer := ghttp.NewServer()
		defer mockServer.Close()
		legacyDocker, err := cli.New(
			cli.WithHost(mockServer.URL()),
			cli.WithHTTPClient(mockServer.HTTPTestServer.Client()),
			cli.WithAPIVersion("1.43"),
		)
		Expect(err).NotTo(HaveOccurred())

		container := MockContainer(WithImageName("docker.io/prefix/imagename:latest"))
		container.containerInfo.State = &dockerContainer.State{Running: true}
		container.containerInfo.NetworkSettings = &dockerContainer.NetworkSettings{
			Networks: map[string]*network.EndpointSettings{
				"one": {Aliases: []string{"alias-one"}},
				"two": {Aliases: []string{"alias-two"}},
			},
		}

		var createRequest dockerContainer.CreateRequest
		var networkPaths []string
		recordNetwork := func(w http.ResponseWriter, r *http.Request) {
			networkPaths = append(networkPaths, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		}
		mockServer.AppendHandlers(
			ghttp.CombineHandlers(
				ghttp.VerifyRequest("POST", HaveSuffix("/containers/create")),
				func(w http.ResponseWriter, r *http.Request) {
					body, readErr := io.ReadAll(r.Body)
					if readErr != nil {
						ghttp.RespondWith(http.StatusInternalServerError, readErr.Error())(w, r)
						return
					}
					if unmarshalErr := json.Unmarshal(body, &createRequest); unmarshalErr != nil {
						ghttp.RespondWith(http.StatusBadRequest, unmarshalErr.Error())(w, r)
						return
					}
					ghttp.RespondWithJSONEncoded(http.StatusCreated, dockerContainer.CreateResponse{ID: "created-id"})(w, r)
				},
			),
			recordNetwork,
			recordNetwork,
			recordNetwork,
			ghttp.CombineHandlers(
				ghttp.VerifyRequest("POST", HaveSuffix("/containers/created-id/start")),
				ghttp.RespondWith(http.StatusNoContent, nil),
			),
		)

		_, err = dockerClient{api: legacyDocker}.StartContainer(container)
		Expect(err).NotTo(HaveOccurred())
		Expect(createRequest.NetworkingConfig).NotTo(BeNil())
		Expect(createRequest.NetworkingConfig.EndpointsConfig).To(HaveLen(1))
		Expect(networkPaths).To(HaveLen(3))
		Expect(networkPaths[0]).To(HaveSuffix("/disconnect"))
		Expect(networkPaths[1]).To(HaveSuffix("/connect"))
		Expect(networkPaths[2]).To(HaveSuffix("/connect"))
	})
})

var _ = Describe("client API version negotiation", func() {
	It("should negotiate down to the daemon API version", func() {
		mockServer := ghttp.NewServer()
		defer mockServer.Close()
		mockServer.AppendHandlers(ghttp.CombineHandlers(
			ghttp.VerifyRequest("HEAD", "/_ping"),
			ghttp.RespondWith(http.StatusOK, nil, http.Header{"Api-Version": []string{"1.44"}}),
		))
		apiClient, err := cli.New(
			cli.WithHost(mockServer.URL()),
			cli.WithHTTPClient(mockServer.HTTPTestServer.Client()),
		)
		Expect(err).NotTo(HaveOccurred())
		_, err = apiClient.Ping(context.Background(), cli.PingOptions{NegotiateAPIVersion: true})
		Expect(err).NotTo(HaveOccurred())
		Expect(apiClient.ClientVersion()).To(Equal("1.44"))
	})
	It("should keep an explicitly configured API version", func() {
		mockServer := ghttp.NewServer()
		defer mockServer.Close()
		mockServer.AppendHandlers(ghttp.CombineHandlers(
			ghttp.VerifyRequest("HEAD", "/_ping"),
			ghttp.RespondWith(http.StatusOK, nil, http.Header{"Api-Version": []string{"1.44"}}),
		))
		apiClient, err := cli.New(
			cli.WithHost(mockServer.URL()),
			cli.WithHTTPClient(mockServer.HTTPTestServer.Client()),
			cli.WithAPIVersion("1.50"),
		)
		Expect(err).NotTo(HaveOccurred())
		_, err = apiClient.Ping(context.Background(), cli.PingOptions{NegotiateAPIVersion: true})
		Expect(err).NotTo(HaveOccurred())
		Expect(apiClient.ClientVersion()).To(Equal("1.50"))
	})
	It("should honor DOCKER_API_VERSION from the environment", func() {
		GinkgoT().Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
		GinkgoT().Setenv("DOCKER_TLS_VERIFY", "")
		GinkgoT().Setenv("DOCKER_API_VERSION", "1.45")
		apiClient, err := cli.New(cli.FromEnv)
		Expect(err).NotTo(HaveOccurred())
		Expect(apiClient.ClientVersion()).To(Equal("1.45"))
	})
})

// Capture logrus output in buffer
func captureLogrus(level logrus.Level) (func(), *gbytes.Buffer) {

	logbuf := gbytes.NewBuffer()

	origOut := logrus.StandardLogger().Out
	logrus.SetOutput(logbuf)

	origLev := logrus.StandardLogger().Level
	logrus.SetLevel(level)

	return func() {
		logrus.SetOutput(origOut)
		logrus.SetLevel(origLev)
	}, logbuf
}

// Gomega matcher helpers

func withContainerImageName(matcher gt.GomegaMatcher) gt.GomegaMatcher {
	return WithTransform(containerImageName, matcher)
}

func containerImageName(container t.Container) string {
	return container.ImageName()
}

func havingRestartingState(expected bool) gt.GomegaMatcher {
	return WithTransform(func(container t.Container) bool {
		return container.ContainerInfo().State.Restarting
	}, Equal(expected))
}

func havingRunningState(expected bool) gt.GomegaMatcher {
	return WithTransform(func(container t.Container) bool {
		return container.ContainerInfo().State.Running
	}, Equal(expected))
}
