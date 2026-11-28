# Builds sbx from this repository's source, then runs sbx serve.
FROM golang:1.27-alpine AS build
RUN apk add --no-cache git
ENV GOTOOLCHAIN=auto CGO_ENABLED=0
# BUILD_VERSION (the app's version, passed by the Supervisor) makes each
# new version fetch the source again.
ARG BUILD_VERSION
ARG BATON_REPO=https://github.com/justinhardman303-png/sofabaton
ARG BATON_REF=claude/keen-cori-1vtprz
RUN echo "app ${BUILD_VERSION}" \
 && git clone --depth 1 --branch "${BATON_REF}" "${BATON_REPO}" /src
WORKDIR /src
RUN go build -trimpath -ldflags "-s -w -X main.version=ha-${BUILD_VERSION}" -o /sbx ./cmd/sbx

FROM alpine:3.22
RUN apk add --no-cache jq tzdata ca-certificates
COPY --from=build /sbx /usr/local/bin/sbx
COPY run.sh /run.sh
RUN chmod a+x /run.sh
CMD ["/run.sh"]
