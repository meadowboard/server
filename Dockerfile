# The Meadowboard server as a container image. Build from the repository
# root:
#
#   docker build --build-arg VERSION=v0.1.0 -t meadowboard .
#
# The image runs `meadowboard serve` as an unprivileged user; settings come
# from the environment (specs/operations.md).

FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Embed the web client release pinned in WEB_CLIENT_VERSION.
RUN scripts/fetch-web-client.sh
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/meadowboard ./cmd/meadowboard

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/meadowboard /usr/local/bin/meadowboard
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/meadowboard"]
CMD ["serve"]
