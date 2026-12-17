# The Meadowboard server as a container image. Build from the repository
# root:
#
#   docker build --build-arg VERSION=v0.1.0 --build-arg SPECS_VERSION=0.3.0 -t meadowboard .
#
# SPECS_VERSION is the specs release the commit contains
# (scripts/release/specs-version.sh); the build context has no git history.
#
# The image runs `meadowboard serve` as an unprivileged user; settings come
# from the environment (specs/operations.md).

# The build stage runs on the builder's own platform and cross-compiles, so
# multi-platform images build without emulation.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Embed the web client release pinned in WEB_CLIENT_VERSION.
RUN scripts/fetch-web-client.sh
ARG VERSION=dev
ARG SPECS_VERSION=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X github.com/meadowboard/server.SpecsVersion=${SPECS_VERSION}" -o /out/meadowboard ./cmd/meadowboard

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/meadowboard /usr/local/bin/meadowboard
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/meadowboard"]
CMD ["serve"]
