#!/usr/bin/env bash
# tools.sh gets a clone ready to render: the four tools a render runs, at the
# versions deploy/ is rendered with.
#
#   tools.sh          install the tools
#   tools.sh check    say what a render lacks, and exit 1 if it lacks anything
#   tools.sh bin      print the directory the tools are installed in
#   tools.sh cue      install cue alone, for a job that evaluates the CUE but
#                     does not render, such as CI's Verify pins workflow
#   tools.sh talosctl install talosctl, as talosctl-<version>, for a cluster
#                     on this machine: tidepool.sh up needs it, a render does
#                     not
#
# The tools are holos, which runs helm for the charts and kubectl's kustomize
# for the patches, and cue for `cue vet`. Each is downloaded from its
# project's release, checked against the SHA-256 below and installed in
# .tools/bin at the repository's root, which git ignores. Nothing outside the
# clone is written, and nothing needs root. A tool already there at its
# pinned version is left alone, so a second run downloads nothing.
#
# The pins are here and nowhere else: render.sh checks the tools with
# `tools.sh check` before it removes anything, and CI's Render job
# (.github/workflows/ci.yaml) installs them with this script. To bump a tool,
# change its version and its three checksums, from the release's own
# checksum file, and render.
#
# The Substrate files a render reads are committed in
# vendor/substrate/<commit>, one tree per commit a cluster pins
# (go generate ./..., cmd/vendor-substrate), so a clone needs nothing more.
#
# check looks for the tools in .tools/bin and then on PATH, so tools
# installed some other way pass when they are the pinned versions.
#
# It needs bash, curl, tar, gzip and sha256sum or shasum, and runs on
# Linux x86_64 and arm64 and on macOS arm64.
set -euo pipefail

# The checksums are read by name, as ${!sum}.
HOLOS_VERSION=0.108.1
HOLOS_SHA256_linux_amd64=35cb1ec5e95e3c3dd1c9e13d92d05dffdd8cad2b95107174e88202fe800e2369
HOLOS_SHA256_linux_arm64=bba6f11689b60473cd29f2ecebc1e11caf178aacf94d6e4629dc74550cb96a9c
HOLOS_SHA256_darwin_arm64=2336370225d8ccd1d0acec3cf187ab11138cab4e993e66b035c0b6c038bc9262

CUE_VERSION=v0.17.1
CUE_SHA256_linux_amd64=a39b0c97695069d95d276d99be0f5dbabb081d801bfdc9ba49b76efaf94e2369
CUE_SHA256_linux_arm64=0d729be30d52c952ca38fc9dcb692caa09d8463fa0b64df5781312779183fbcd
CUE_SHA256_darwin_arm64=64921403f012a97f89494c03605db2fbf7d9daa77dc2631819ac4406cb2e8074

HELM_VERSION=v3.17.3
HELM_SHA256_linux_amd64=ee88b3c851ae6466a3de507f7be73fe94d54cbf2987cbaa3d1a3832ea331f2cd
HELM_SHA256_linux_arm64=7944e3defd386c76fd92d9e6fec5c2d65a323f6fadc19bfb5e704e3eee10348e
HELM_SHA256_darwin_arm64=89aec43ce07b06239f1bba4a6507236bb48ae487bc5065a8e254d3ce58a16997

KUBECTL_VERSION=v1.37.1
KUBECTL_SHA256_linux_amd64=65691ff77eb6fa44c908b77a1082c9f092c3b9733b5cefabec0d1104890e21a8
KUBECTL_SHA256_linux_arm64=ff749f4b78d9c4f1ec87307df9b50119ed819e2094aa9810cb9acffc3286c8c7
KUBECTL_SHA256_darwin_arm64=fd65982c97ddad3106754b69ffa196d0e543aa591930ae52aed1adfb92f8c77f

# talosctl is not a render's: tidepool.sh up drives it to build tidepool, and
# takes it as talosctl-<version>, the name talosvm looks for first. Its version
# is tidepool's talosVersion (providers/talos/clusters/tidepool/talosvm.json),
# which cmd/tidepool's TestTalosctlPin holds it to.
TALOSCTL_VERSION=v1.14.7
TALOSCTL_SHA256_linux_amd64=823deb86e20d79f08d000b266e63e4bffc772ee80364ce405bad5659bcacfb18
TALOSCTL_SHA256_linux_arm64=b5537c9e59ab60c763bee9ab476bf936ecd400799ff670e1f1e8e19182f8233a
TALOSCTL_SHA256_darwin_arm64=7eb6696ead7f6b1a2451fc50f022f4634cdaf7298af963e13c290c5583e185b9

TOOLS="holos cue helm kubectl"

die() { echo "tools.sh: $*" >&2; exit 1; }
log() { echo "tools.sh: $*" >&2; }

# Physical paths, so a clone reached through a symlink installs in one place.
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
repo=$(cd "$here/.." && pwd -P)
bin=$repo/.tools/bin

# want <tool> is the tool's pinned version, as have prints it.
want() {
  case $1 in
    holos) echo "$HOLOS_VERSION" ;;
    cue) echo "$CUE_VERSION" ;;
    helm) echo "$HELM_VERSION" ;;
    kubectl) echo "$KUBECTL_VERSION" ;;
    talosctl) echo "$TALOSCTL_VERSION" ;;
  esac
}

# have <tool> [<path>] is the version of the tool at path, or of the first
# one on PATH, and empty when there is none or it does not run.
have() {
  local exe=${2:-$1}
  command -v "$exe" >/dev/null || return 0
  case $1 in
    holos) "$exe" --version 2>/dev/null | head -n 1 ;;
    cue) "$exe" version 2>/dev/null | sed -n '1s/^cue version //p' ;;
    helm) "$exe" version --template '{{.Version}}' 2>/dev/null ;;
    kubectl) "$exe" version --client 2>/dev/null | sed -n 's/^Client Version: //p' ;;
    talosctl) "$exe" version --client --short 2>/dev/null | sed -n 's/.*Talos \(v[^ ]*\).*/\1/p' | head -n 1 ;;
  esac || true
}

check() {
  local tool got failed=0
  PATH=$bin:$PATH
  for tool in $TOOLS; do
    got=$(have "$tool")
    if [[ -z $got ]]; then
      log "$tool is not installed; a render needs $tool $(want "$tool")"
      failed=1
    elif [[ $got != "$(want "$tool")" ]]; then
      log "$(command -v "$tool") is $tool $got; a render needs $tool $(want "$tool")"
      failed=1
    fi
  done
  if [[ $failed -ne 0 ]]; then
    log "run $here/tools.sh to install the tools"
    return 1
  fi
}

sha256() {
  if command -v sha256sum >/dev/null; then
    sha256sum "$1" | cut -d ' ' -f 1
  else
    shasum -a 256 "$1" | cut -d ' ' -f 1
  fi
}

# fetch <url> <sha256> <file> downloads url to file in $dl and checks it.
fetch() {
  local got
  curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 -o "$dl/$3" "$1" || die "could not download $1"
  got=$(sha256 "$dl/$3")
  [[ $got == "$2" ]] || die "$1 has sha256 $got, want $2"
}

install_tool() {
  local tool=$1 sum file=$1
  # talosctl is installed under its versioned name, beside any other.
  [[ $tool != talosctl ]] || file=talosctl-$TALOSCTL_VERSION
  if [[ $(have "$tool" "$bin/$file") == "$(want "$tool")" ]]; then
    log "$tool $(want "$tool") is installed"
    return
  fi
  log "installing $tool $(want "$tool")"
  case $tool in
    holos)
      sum=HOLOS_SHA256_${os}_${arch}
      # holos names its archives as uname does.
      local hos=Linux harch=$arch
      [[ $os == linux ]] || hos=Darwin
      [[ $arch == arm64 ]] || harch=x86_64
      fetch "https://github.com/holos-run/holos/releases/download/v${HOLOS_VERSION}/holos_${hos}_${harch}.tar.gz" "${!sum}" holos.tar.gz
      tar -xzf "$dl/holos.tar.gz" -C "$dl" holos
      ;;
    cue)
      sum=CUE_SHA256_${os}_${arch}
      fetch "https://github.com/cue-lang/cue/releases/download/${CUE_VERSION}/cue_${CUE_VERSION}_${os}_${arch}.tar.gz" "${!sum}" cue.tar.gz
      tar -xzf "$dl/cue.tar.gz" -C "$dl" cue
      ;;
    helm)
      sum=HELM_SHA256_${os}_${arch}
      fetch "https://get.helm.sh/helm-${HELM_VERSION}-${os}-${arch}.tar.gz" "${!sum}" helm.tar.gz
      tar -xzf "$dl/helm.tar.gz" -C "$dl" "${os}-${arch}/helm"
      mv "$dl/${os}-${arch}/helm" "$dl/helm"
      ;;
    kubectl)
      sum=KUBECTL_SHA256_${os}_${arch}
      fetch "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/${os}/${arch}/kubectl" "${!sum}" kubectl
      ;;
    talosctl)
      sum=TALOSCTL_SHA256_${os}_${arch}
      fetch "https://github.com/siderolabs/talos/releases/download/${TALOSCTL_VERSION}/talosctl-${os}-${arch}" "${!sum}" talosctl
      ;;
  esac
  chmod 0755 "$dl/$tool"
  mv "$dl/$tool" "$bin/$file"
  [[ $(have "$tool" "$bin/$file") == "$(want "$tool")" ]] ||
    die "$bin/$file reports version '$(have "$tool" "$bin/$file")', want $(want "$tool")"
}

platform() {
  case $(uname -s)/$(uname -m) in
    Linux/x86_64) os=linux arch=amd64 ;;
    Linux/aarch64 | Linux/arm64) os=linux arch=arm64 ;;
    Darwin/arm64) os=darwin arch=arm64 ;;
    *) die "no pinned tools for $(uname -s)/$(uname -m): Linux x86_64, Linux arm64 and macOS arm64 only" ;;
  esac
}

# prepare checks the download tools and makes the directories install_tool
# writes to.
prepare() {
  local tool
  for tool in curl tar gzip; do
    command -v "$tool" >/dev/null || die "$tool is not on PATH"
  done
  command -v sha256sum >/dev/null || command -v shasum >/dev/null ||
    die "neither sha256sum nor shasum is on PATH"
  mkdir -p "$bin"
  dl=$(mktemp -d "$repo/.tools/dl.XXXXXX")
  trap 'rm -rf "$dl"' EXIT
}

install() {
  local tool
  platform
  prepare
  for tool in $TOOLS; do
    install_tool "$tool"
  done

  check
  log "ready: $here/render.sh renders the platform"
}

usage="usage: tools.sh [check|bin|cue|talosctl]"
case ${1:-install} in
  install) [[ $# -le 1 ]] || die "$usage"; install ;;
  check) [[ $# -eq 1 ]] || die "$usage"; check ;;
  bin) [[ $# -eq 1 ]] || die "$usage"; echo "$bin" ;;
  cue) [[ $# -eq 1 ]] || die "$usage"; platform; prepare; install_tool cue ;;
  talosctl) [[ $# -eq 1 ]] || die "$usage"; platform; prepare; install_tool talosctl ;;
  *) die "$usage" ;;
esac
