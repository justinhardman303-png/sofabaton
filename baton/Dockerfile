# The Baton app's image: sbx, cross-compiled for the target, on Alpine.
# Built by .github/workflows/baton.yml from the repository root:
#   docker buildx build -f baton/Dockerfile --platform linux/arm64 .
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ENV GOTOOLCHAIN=auto CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH BUILD_VERSION=dev
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X main.version=ha-${BUILD_VERSION}" -o /sbx ./cmd/sbx

FROM alpine:3.22
ARG BUILD_VERSION=dev
LABEL io.hass.type="addon" io.hass.version="${BUILD_VERSION}" \
      org.opencontainers.image.source="https://github.com/justinhardman303-png/sofabaton" \
      org.opencontainers.image.description="Baton for Sofabaton, a Home Assistant app" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /sbx /usr/local/bin/sbx
# Home Assistant restarts the app when this fails (busybox's wget; the
# app always serves 127.0.0.1).
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8767/api/meta || exit 1
# The hub the app picks is kept in /data, which survives updates.
CMD ["/usr/local/bin/sbx", "serve", "-listen", ":8767", "-config", "/data/serve.json", "-ha-options", "/data/options.json", "-v"]
