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

## Development

Watchtower requires Go 1.27 or newer (the repository pins the current Go 1.27 patch toolchain for reproducible builds).

Run the local checks before submitting changes:

```bash
test -z "$(gofmt -l .)"
go fix -diff ./...
go vet ./...
golangci-lint run
go mod tidy -diff
go mod verify
go build ./...
go test -race -shuffle=on ./...
```

`go run golang.org/x/vuln/cmd/govulncheck@latest ./...` is an optional local vulnerability check. CI does not run `govulncheck` as a blocking gate, and CodeQL is not part of this repository's CI.

## Versioning and Releases

Watchtower uses annotated [Semantic Versioning](https://semver.org/) tags on `main`:

- Patch releases (`v0.2.1`, `v0.2.2`, ...) for fixes and small compatible changes.
- Minor releases (`v0.3.0`, ...) for larger or breaking changes while pre-1.0.
- `v1.0.0` marks the first stable API baseline.

Create the tag on a commit that is already on `main`, give it a descriptive message, and push it to both remotes:

```bash
git tag -a v0.2.1 -m "v0.2.1: describe the release"
git push origin v0.2.1
git push github v0.2.1
```

Pushing to `main` publishes the `latest` and `sha-<commit>` images. Pushing a `v*` tag publishes the versioned image tag, for example `v0.2.1` publishes `ghcr.io/mrckndt/watchtower:0.2.1`. Version-tag builds do not move `latest`.

## License

Apache-2.0. See [LICENSE.md](LICENSE.md).
