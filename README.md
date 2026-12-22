# Watchtower

A maintained fork of the discontinued [containrrr/watchtower](https://github.com/containrrr/watchtower) project.

Watchtower automates Docker container base image updates. It pulls a new image, gracefully stops the existing container, and restarts it with the same options.

## Quick Start

```bash
docker run -d \
  --name watchtower \
  -v /var/run/docker.sock:/var/run/docker.sock \
  ghcr.io/mrckndt/watchtower
```

## Documentation

See the [docs](docs/) directory for configuration and usage.

## License

Apache-2.0. See [LICENSE.md](LICENSE.md).
