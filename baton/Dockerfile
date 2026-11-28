# Builds sbx from this repository's source, then runs sbx serve. Nothing
# is installed with apk: the source comes as GitHub's tarball, and sbx
# reads the app's options itself.
FROM golang:1.27-alpine AS build
ENV GOTOOLCHAIN=auto CGO_ENABLED=0
ARG BUILD_VERSION=dev
# Fetched on every build, so a rebuild picks up the branch's latest.
ADD https://github.com/justinhardman303-png/sofabaton/archive/refs/heads/claude/keen-cori-1vtprz.tar.gz /src.tar.gz
RUN mkdir /src && tar -xzf /src.tar.gz -C /src --strip-components=1
WORKDIR /src
RUN go build -trimpath -ldflags "-s -w -X main.version=ha-${BUILD_VERSION}" -o /sbx ./cmd/sbx

FROM alpine:3.22
COPY --from=build /sbx /usr/local/bin/sbx
# The hub's address the app picks is kept in /data, which survives updates.
CMD ["/usr/local/bin/sbx", "serve", "-listen", ":8767", "-config", "/data/serve.json", "-ha-options", "/data/options.json", "-v"]
