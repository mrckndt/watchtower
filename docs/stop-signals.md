When watchtower detects that a running container needs to be updated it stops the container with a signal.
Watchtower chooses the signal in this order of precedence:

1. The container label `com.centurylinklabs.watchtower.stop-signal`.
2. The container `STOPSIGNAL` configuration (set with `docker run --stop-signal` or the image's `STOPSIGNAL` instruction).
3. The image `STOPSIGNAL` configuration reported by Docker.
4. `SIGTERM` when none of the above is set.

If your container should be shutdown with a different signal you can communicate this to watchtower by setting a label named _com.centurylinklabs.watchtower.stop-signal_ with the value of the desired signal. This overrides Docker's `--stop-signal` and `STOPSIGNAL` values.

This label can be coded directly into your image by using the `LABEL` instruction in your Dockerfile:

```docker
LABEL com.centurylinklabs.watchtower.stop-signal="SIGHUP"
```

Or, it can be specified as part of the `docker run` command line:

```bash
docker run -d --label=com.centurylinklabs.watchtower.stop-signal=SIGHUP someimage
```

You can also use Docker's standard stop signal configuration without a watchtower label:

```dockerfile
STOPSIGNAL SIGQUIT
```

or:

```bash
docker run -d --stop-signal=SIGQUIT someimage
```
