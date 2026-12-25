# ghcr.io/holos-run/temporal-server: upstream's temporalio/server image with
# its temporal-server binary replaced by this module's build, which is
# upstream's at the same version with the member authorizer (authorizer.go),
# the token issuers (issuers.go) and the audit log (audit.go).
# Everything else is the upstream image's, pinned by index digest: alpine with
# ca-certificates and tzdata, the user temporal (1000), /etc/temporal as the
# working directory and /etc/temporal/entrypoint.sh as the command, which runs
# `temporal-server start`. So it is a drop-in for temporalio/server as the
# temporal chart runs it. The build context is this directory; the Publish
# images workflow builds it with cmd/publish-images (docs/forks.md, Images).
#
# The upstream tag here, go.temporal.io/server in go.mod and VERSION's upstream
# part are one version; cmd/publish-images refuses a build where they differ.

# build compiles the binary on the build platform for the target's, as
# upstream's goreleaser build does: go1.27.5, CGO_ENABLED=0, -s -w and the
# tag disable_grpc_modules, the go version, CGO setting, ldflags and tag
# `go version -m` reads from the binary in temporalio/server:1.33.0, with the
# same module versions.
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod GOTOOLCHAIN=local go mod download
COPY *.go ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOTOOLCHAIN=local \
    go build -tags disable_grpc_modules -trimpath -buildvcs=false -ldflags "-s -w" -o /out/temporal-server .

# The final stage runs nothing, so a foreign platform needs no emulation.
FROM docker.io/temporalio/server:1.33.0@sha256:186e82429c2c22489a82cd1ef38f22b101d3b9e06a4e1d88b662061587182518
COPY --from=build --chmod=755 /out/temporal-server /usr/local/bin/temporal-server
# The base's labels name temporalio/temporal's commit; these name this
# image's source. cmd/publish-images sets VERSION and REVISION.
ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="temporal-server" \
      org.opencontainers.image.description="Temporal Server with the Holos member authorizer" \
      org.opencontainers.image.source="https://github.com/holos-run/distro" \
      org.opencontainers.image.url="https://github.com/holos-run/distro/tree/main/images/temporal-server" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"
