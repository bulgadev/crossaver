# crossaver-server. Pure Go, so the final image is just the binary.
#
#   docker build -t crossaver-server .
#   docker run -d -p 8420:8420 -v crossaver-data:/data crossaver-server
#
# On first start the log has a link that creates the owner account:
#   docker logs <container>
# Settings (email, the public address, registration) are environment
# variables; see docs/server.md.

# The build runs on the builder's own architecture and cross-compiles, so
# an arm64 image builds without emulation.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/crossaver-server ./cmd/crossaver-server
# An empty data folder owned by the nonroot user (65532). Docker copies its
# ownership into a new named volume, so the server can write to it.
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/crossaver-server /crossaver-server
COPY --from=build --chown=65532:65532 /out/data /data
ENV CROSSAVER_DATA=/data CROSSAVER_ADDR=:8420
VOLUME /data
EXPOSE 8420
ENTRYPOINT ["/crossaver-server"]
