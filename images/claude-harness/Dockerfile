# The Claude harness with gh: kagent's Claude harness, which the claude-workspace
# kind runs by default, and the GitHub CLI, so the Claude agent opens its pull
# request itself (docs/claude-agent-stack.md, The harness image). Without gh the
# agent pushes its branch and gives the developer the link to open one.
#
# It takes no build context: build it with an empty one, for linux/amd64, and
# push it where the project's workers can pull it, then name it by digest in the
# workspace's image parameter:
#
#	docker buildx build --platform linux/amd64 -t <registry>/claude-harness:gh-2.107.0 \
#	  --push - < images/claude-harness/Dockerfile
#
# Every base is pinned by digest and gh's release by its checksum. The harness
# digest is the one the cluster pins as kagent.upstream.harnesses.claude
# (holos/pins/<cluster>.cue), and has to move with it, since an older harness
# cannot start under the controller.
#
# No credential and no placeholder is in the image: git's placeholder
# Authorization and gh's GH_TOKEN are in the Harness's environment, which the
# claude-workspace kind's graph writes, and Substrate's egress gateway replaces
# them with the project's token.

# gh is the GitHub CLI's release for linux/amd64, checked against the checksum
# its release publishes (gh_2.107.0_checksums.txt).
FROM quay.io/lib/alpine:3.22.1@sha256:4bcff63911fcb4448bd4fdacec207030997caf25e9bea4045fa6c8c44de311d1 AS gh
ADD --checksum=sha256:3ff57ee1d323cf8ccb836f8fa4e59b9490aec0ebf596478e90f2ddd796bbb270 \
    https://github.com/cli/cli/releases/download/v2.107.0/gh_2.107.0_linux_amd64.tar.gz /gh.tar.gz
RUN mkdir /out && tar -xzf /gh.tar.gz -C /out --strip-components=2 gh_2.107.0_linux_amd64/bin/gh

# The harness with gh, as one layer, and nothing else changed. The harness
# already has git and USER 65532.
FROM ghcr.io/kagent-dev/kagent/claude-harness:1.0.1@sha256:111d28bc8552469b028d91ecd2352c9d44811aba07be12b1e6868db7948f904e
COPY --from=gh /out/gh /usr/local/bin/gh
