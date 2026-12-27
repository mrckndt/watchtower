Watchtower provides an HTTP API mode that enables an HTTP endpoint that can be requested to trigger container updating. The current available endpoint list is:

-   `/v1/update` - triggers an update for all of the containers monitored by this Watchtower instance.

---

To enable this mode, use the flag `--http-api-update` or set `WATCHTOWER_HTTP_API_UPDATE=true`. For example, in a Docker Compose config file:

```yaml
version: '3'

services:
  app-monitored-by-watchtower:
    image: myapps/monitored-by-watchtower
    labels:
      - "com.centurylinklabs.watchtower.enable=true"

  watchtower:
    image: ghcr.io/mrckndt/watchtower
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
    command: --debug
    environment:
      - WATCHTOWER_HTTP_API_UPDATE=true
      - WATCHTOWER_HTTP_API_TOKEN=mytoken
    labels:
      - "com.centurylinklabs.watchtower.enable=false"
    ports:
      - 8080:8080
```

!!! note "Built-in health check"
    The image's built-in `HEALTHCHECK` runs `/watchtower --health-check` without the main container's command-line flags, so it does not see `--http-api-update` or `--http-api-metrics`. Enabling the API through `WATCHTOWER_HTTP_API_UPDATE=true` or `WATCHTOWER_HTTP_API_METRICS=true` (with `WATCHTOWER_HTTP_API_TOKEN` set) is therefore preferred when the built-in health check should probe the API listener; otherwise it checks only the Docker daemon.

By default, enabling this mode prevents periodic polls (i.e. what is specified using `--interval` or `--schedule`). To run periodic updates regardless, pass `--http-api-periodic-polls`.

Notice that there is an environment variable named WATCHTOWER_HTTP_API_TOKEN. To prevent external services from accidentally triggering image updates, all requests have to contain an `Authorization: Bearer <token>` header using the token defined in WATCHTOWER_HTTP_API_TOKEN. The API listens on `:8080`, with fixed server read-header (10s), read (30s), and idle (60s) timeouts and a 1 MiB request body limit (oversized bodies receive `413 Request Entity Too Large`). In this case, there is a port bind to the host machine, allowing to request localhost:8080 to reach Watchtower. The following `curl` command would trigger an image update:

```bash
curl -H "Authorization: Bearer mytoken" localhost:8080/v1/update
```

---

In order to update only certain images, the image names can be provided as URL query parameters. The following `curl` command would trigger an update for the images `foo/bar` and `foo/baz`:

```bash
curl -H "Authorization: Bearer mytoken" localhost:8080/v1/update?image=foo/bar,foo/baz
```

Empty `image` values are ignored; if no image names remain, the request behaves like an update without an `image` filter.

On `SIGINT` or `SIGTERM`, the API stops accepting new requests and waits for an active update request to finish before Watchtower exits cleanly.
