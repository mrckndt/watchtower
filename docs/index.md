# Watchtower

A maintained fork of the discontinued [containrrr/watchtower](https://github.com/containrrr/watchtower) project.

Watchtower is a container-based solution for automating Docker container base image updates.

## Quick Start

Run the watchtower container:

```bash
docker run -d \
  --name watchtower \
  -v /var/run/docker.sock:/var/run/docker.sock \
  ghcr.io/mrckndt/watchtower
```
