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

## License

Apache-2.0. See [LICENSE.md](LICENSE.md).
