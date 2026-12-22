<p style="text-align: center; margin-left: 1.6rem;">
  <img alt="Logotype depicting a lighthouse" src="./images/logo-450px.png" width="450" />
</p>
<h1 align="center">
  Watchtower
</h1>

<p align="center">
  A container-based solution for automating Docker container base image updates.
  <br/><br/>
  <a href="https://github.com/mrckndt/watchtower/actions/workflows/pull-request.yml">
    <img alt="Pull Request" src="https://github.com/mrckndt/watchtower/actions/workflows/pull-request.yml/badge.svg" />
  </a>
  <a href="https://pkg.go.dev/github.com/mrckndt/watchtower">
    <img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/mrckndt/watchtower.svg" />
  </a>
  <a href="https://github.com/mrckndt/watchtower/releases">
    <img alt="latest version" src="https://img.shields.io/github/v/tag/mrckndt/watchtower.svg" />
  </a>
  <a href="https://www.apache.org/licenses/LICENSE-2.0">
    <img alt="Apache-2.0 License" src="https://img.shields.io/github/license/mrckndt/watchtower.svg" />
  </a>
  <a href="https://github.com/mrckndt/watchtower/#contributors">
    <img alt="All Contributors" src="https://img.shields.io/github/all-contributors/mrckndt/watchtower" />
  </a>
  <a href="https://github.com/mrckndt/watchtower/pkgs/container/watchtower">
    <img alt="ghcr.io" src="https://img.shields.io/badge/container-ghcr.io%2Fmrckndt%2Fwatchtower-blue" />
  </a>
</p>

## Quick Start

With watchtower you can update the running version of your containerized app simply by pushing a new image to the Docker
Hub or your own image registry. Watchtower will pull down your new image, gracefully shut down your existing container
and restart it with the same options that were used when it was deployed initially. Run the watchtower container with
the following command:

=== "docker run"

    ```bash
    $ docker run -d \
    --name watchtower \
    -v /var/run/docker.sock:/var/run/docker.sock \
    ghcr.io/mrckndt/watchtower
    ```

=== "docker-compose.yml"

    ```yaml
    version: "3"
    services:
      watchtower:
        image: ghcr.io/mrckndt/watchtower
        volumes:
          - /var/run/docker.sock:/var/run/docker.sock
    ```
