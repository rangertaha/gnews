# syntax=docker/dockerfile:1

# Multi-stage build: compile a static binary for the target platform on the
# build platform (no emulation), then copy it into a distroless image that
# runs as an unprivileged user.

FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X github.com/rangertaha/newspaper.version=${VERSION}" \
      -o /out/newspaper ./cmd/newspaper
# Directories the service writes to, owned by the distroless nonroot user.
RUN mkdir -p /out/var/lib/newspaper /out/var/cache/newspaper

FROM gcr.io/distroless/static-debian13:nonroot
ARG VERSION=dev
LABEL org.opencontainers.image.title="newspaper" \
      org.opencontainers.image.description="Download news articles and extract their text, metadata and keywords; crawl on a schedule and serve the results over HTTP and MCP." \
      org.opencontainers.image.source="https://github.com/rangertaha/newspaper" \
      org.opencontainers.image.documentation="https://rangertaha.github.io/newspaper/" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /out/newspaper /usr/bin/newspaper
COPY --from=build --chown=nonroot:nonroot /out/var/lib/newspaper /var/lib/newspaper
COPY --from=build --chown=nonroot:nonroot /out/var/cache/newspaper /var/cache/newspaper
# Mount the configuration at /etc/newspaper/service.yaml and keep the database
# on a volume at /var/lib/newspaper.
ENV NEWSPAPER_CONFIG=/etc/newspaper/service.yaml \
    NEWSPAPER_DB=/var/lib/newspaper/news.db \
    XDG_CACHE_HOME=/var/cache
VOLUME ["/var/lib/newspaper"]
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/bin/newspaper"]
# The public HTTP/JSON API on 8080. The local gRPC socket is in the volume,
# for clients in other containers that mount it.
CMD ["serve", "--listen", "0.0.0.0:8080", "--socket", "/var/lib/newspaper/newspaper.sock", "--log-format", "json"]
