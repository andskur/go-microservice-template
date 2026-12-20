# syntax=docker/dockerfile:1.7

# Builder: Go toolchain pinned by digest (golang:1.26.12).
FROM golang:1.26.12@sha256:805f66418d40714e1e2d270cf9f67d6e5e058bb059f0a39d3e51e924b27e33a8 AS builder

WORKDIR /app

# Install the pinned code generation tools (swagger, buf, protoc plugins).
# This layer is cached until the Makefile changes.
COPY Makefile go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    make tools

# Download Go dependencies (cached until go.mod/go.sum change).
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Copy the sources. Generated code is not committed, so it is generated here;
# `git clone && docker build .` therefore works without any local tooling.
# .git is copied (when present) so `make build` can embed version information.
# VERSION (e.g. v1.2.3) overrides the tag taken from `git describe`
# (`make build TAG=...`); the release workflow passes the release tag so
# `--version` and the Sentry release match the image tag.
ARG VERSION=
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    RUN make generate && make build ${VERSION:+TAG="$VERSION"}

# Minimal runtime image.
FROM scratch

# CA certificates for outbound TLS.
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

COPY --from=builder /app/microservice-template /microservice-template

# Run as an unprivileged user.
USER 65534:65534

ENTRYPOINT ["/microservice-template"]
CMD ["serve"]
