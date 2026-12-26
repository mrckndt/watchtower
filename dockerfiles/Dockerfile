# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.25 AS build

ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
ARG WATCHTOWER_VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN set -eu; \
    if [ "${TARGETARCH}" = "arm" ]; then \
        export GOARM="${TARGETVARIANT#v}"; \
    fi; \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
        go build -trimpath \
        -ldflags "-s -w -X github.com/mrckndt/watchtower/internal/meta.Version=${WATCHTOWER_VERSION}" \
        -o /out/watchtower .

FROM --platform=$BUILDPLATFORM alpine:3.25.1 AS certs

RUN apk add --no-cache \
    ca-certificates \
    tzdata

FROM scratch

LABEL "com.centurylinklabs.watchtower"="true"

COPY --from=certs \
    /etc/ssl/certs/ca-certificates.crt \
    /etc/ssl/certs/ca-certificates.crt
COPY --from=certs \
    /usr/share/zoneinfo \
    /usr/share/zoneinfo
COPY --from=build /out/watchtower /watchtower

EXPOSE 8080

HEALTHCHECK CMD [ "/watchtower", "--health-check"]

ENTRYPOINT ["/watchtower"]
