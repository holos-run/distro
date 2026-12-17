# ghcr.io/holos-run/render-worker: the render worker on shipyard
# (docs/render-worker.md). One image runs both of its parts:
#
#   render-worker worker promote   runs the workflow and promote, built here
#                                  from this commit, so the gates are the
#                                  image's, not the candidate's, and starts
#                                  a Kubernetes Job for each render
#   render-worker render           a render Job's pod: clones the distro in a
#                                  new workspace, checks out the commit and
#                                  runs its own cmd/render with go run
#
# The build context is the repository's root: the image carries the root
# module's cmd/promote and the tools holos/tools.sh pins, installed by
# tools.sh itself, so they are exactly the versions and checksums a render
# checks (cmd/render runs tools.sh check). A commit that bumps a tool fails
# that check here until the image is published again with it. The Publish
# images workflow builds it with cmd/publish-images (docs/forks.md, Images).
#
# The final stage is golang at the version go.mod's toolchain allows, since
# the render worker runs go run ./cmd/render; it has git and gpg, which
# promote needs, and curl, tar and gzip, which tools.sh needs. gh, which the
# pins gate runs, is pinned below.

ARG GO_IMAGE=docker.io/library/golang:1.26.10@sha256:cfa27959837144bf4649802ba38e59daffd0dd2a7994aa83daaf113285b0f551

# tools runs tools.sh on the target platform, which it reads from uname, and
# gh, checked against its release's checksums.
FROM ${GO_IMAGE} AS tools
ARG TARGETARCH
ARG GH_VERSION=2.106.0
ARG GH_SHA256_amd64=a476449fa9625413c54a3734eded62e9e480e49f421ff08e7f3b3879c059a033
ARG GH_SHA256_arm64=5e8a0c51e1a8345f36bd0b8bb88604b6a5388df16f3ab3e3b9b6d794fa223a67
WORKDIR /src
COPY holos/tools.sh holos/tools.sh
RUN holos/tools.sh && holos/tools.sh check && mkdir -p /out && cp .tools/bin/* /out/
RUN set -eu; \
    case "$TARGETARCH" in amd64) sum=$GH_SHA256_amd64 ;; arm64) sum=$GH_SHA256_arm64 ;; *) exit 1 ;; esac; \
    f=gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz; \
    curl -fsSLo /tmp/$f https://github.com/cli/cli/releases/download/v${GH_VERSION}/$f; \
    echo "$sum  /tmp/$f" | sha256sum -c -; \
    tar -xzf /tmp/$f -C /tmp; \
    cp /tmp/gh_${GH_VERSION}_linux_${TARGETARCH}/bin/gh /out/gh

# build compiles promote and the worker on the build platform for the
# target's.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod GOTOOLCHAIN=local go mod download
COPY internal/ internal/
COPY cmd/promote/ cmd/promote/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOTOOLCHAIN=local \
    go build -trimpath -ldflags "-s -w" -o /out/promote ./cmd/promote
WORKDIR /src/images/render-worker
COPY images/render-worker/go.mod images/render-worker/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod GOTOOLCHAIN=local go mod download
COPY images/render-worker/*.go ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOTOOLCHAIN=local \
    go build -trimpath -ldflags "-s -w" -o /out/render-worker .

FROM ${GO_IMAGE}
COPY --from=tools /out/ /usr/local/bin/
COPY --from=build /out/ /usr/local/bin/
# The worker runs as 65532, with its home and its clone on volumes the
# Deployment mounts; the root file system is read-only. A render Job puts its
# clone and Go's caches in its own new workspace. Go downloads modules for
# go run with the module proxy, and never a toolchain.
ENV HOME=/home/worker \
    GOPATH=/var/cache/render-worker/go \
    GOCACHE=/var/cache/render-worker/go-build \
    GOFLAGS=-modcacherw \
    GOTOOLCHAIN=local \
    RENDER_WORKER_CLONE=/var/cache/render-worker/distro
# OpenSSH, which clones the site with its deploy key, refuses to run for a
# uid with no passwd entry, so the worker's uid gets one, with the home the
# Deployment mounts.
RUN echo 'worker:x:65532:65532:render worker:/home/worker:/usr/sbin/nologin' >> /etc/passwd && \
    echo 'worker:x:65532:' >> /etc/group
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/render-worker"]
ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="render-worker" \
      org.opencontainers.image.description="The Holos distro's render worker: renders and promotes a cluster's attested artifacts" \
      org.opencontainers.image.source="https://github.com/holos-run/distro" \
      org.opencontainers.image.url="https://github.com/holos-run/distro/tree/main/images/render-worker" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"
