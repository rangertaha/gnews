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
    go build -trimpath -ldflags "-s -w -X github.com/rangertaha/gnews.version=${VERSION}" \
      -o /out/gnews ./cmd/gnews
# Directories the service writes to, owned by the distroless nonroot user.
RUN mkdir -p /out/var/lib/gnews /out/var/cache/gnews

FROM gcr.io/distroless/static-debian13:nonroot
ARG VERSION=dev
LABEL org.opencontainers.image.title="gnews" \
      org.opencontainers.image.description="Download news articles and extract their text, metadata and keywords; crawl on a schedule and serve the results over HTTP and MCP." \
      org.opencontainers.image.source="https://github.com/rangertaha/gnews" \
      org.opencontainers.image.documentation="https://rangertaha.github.io/gnews/" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /out/gnews /usr/bin/gnews
COPY --from=build --chown=nonroot:nonroot /out/var/lib/gnews /var/lib/gnews
COPY --from=build --chown=nonroot:nonroot /out/var/cache/gnews /var/cache/gnews
# Mount the configuration at /etc/gnews/service.yaml and keep the database
# on a volume at /var/lib/gnews.
ENV GNEWS_CONFIG=/etc/gnews/service.yaml \
    GNEWS_DB=/var/lib/gnews/news.db \
    XDG_CACHE_HOME=/var/cache
VOLUME ["/var/lib/gnews"]
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/bin/gnews"]
# The public HTTP/JSON API on 8080. The local gRPC socket is in the volume,
# for clients in other containers that mount it.
CMD ["serve", "--listen", "0.0.0.0:8080", "--socket", "/var/lib/gnews/gnews.sock", "--log-format", "json"]
