## Prerequisites
To contribute code changes to this project you will need the following development kits.
 * [Go](https://golang.org/doc/install)
 * [Docker](https://docs.docker.com/engine/installation/)
 
Watchtower uses Go modules and requires Go 1.27 or newer.
You can check your current version of Go as follows:
```bash
  ~ $ go version
  go version go1.27.5 darwin/arm64
```


## Checking out the code
Do not place your code in the go source path.
```bash
git clone git@github.com:<yourfork>/watchtower.git
cd watchtower
```

## Building and testing
watchtower is a go application and is built with go commands. The following commands assume that you are at the root level of your repo.
```bash
go build                               # compiles and packages an executable binary, watchtower
go test ./... -v                       # runs tests with verbose output
./watchtower                           # runs the application (outside of a container)
```

To build a Watchtower image of your own, use the multi-stage Dockerfile in `dockerfiles/Dockerfile`:

```bash
docker build . -f dockerfiles/Dockerfile -t ghcr.io/mrckndt/watchtower
```

Multi-architecture images can be built with Buildx:

```bash
docker buildx build --platform linux/amd64,linux/386,linux/arm/v6,linux/arm64/v8 -f dockerfiles/Dockerfile -t ghcr.io/mrckndt/watchtower .
```