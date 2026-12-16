# ghcr.io/holos-run/pr-previews: the controller that previews the pull
# requests of the Onyx fork through the Holos API (docs/pr-previews.md).
#
# The build context is this directory: the controller is its own module and
# needs nothing else of the repository. It never builds or runs a pull
# request's code, so the image is the binary alone, on distroless static,
# as 65532.

FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.26.10@sha256:cfa27959837144bf4649802ba38e59daffd0dd2a7994aa83daaf113285b0f551 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod GOTOOLCHAIN=local go mod download
COPY *.go ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOTOOLCHAIN=local \
    go build -trimpath -ldflags "-s -w" -o /out/pr-previews .

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/pr-previews /usr/local/bin/pr-previews
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/pr-previews"]
ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="pr-previews" \
      org.opencontainers.image.description="Previews the pull requests of the Onyx fork through the Holos API" \
      org.opencontainers.image.source="https://github.com/holos-run/distro" \
      org.opencontainers.image.url="https://github.com/holos-run/distro/tree/main/images/pr-previews" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"
