FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY assets ./assets
COPY web ./web
RUN mkdir -p /out/data && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/trendio .

FROM alpine:3.24
LABEL org.opencontainers.image.source="https://github.com/puttyman/trendio"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/trendio /trendio
COPY --from=build --chown=65532:65532 /out/data /data
ENV HOST=0.0.0.0 PORT=7000 TRENDIO_DATA_DIR=/data
USER 65532:65532
EXPOSE 7000
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s \
    CMD wget -q -O /dev/null "http://127.0.0.1:${PORT}/healthz" || exit 1
ENTRYPOINT ["/trendio"]
