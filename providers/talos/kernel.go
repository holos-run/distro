package talos

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// KernelRelease is a Linux kernel release as uname -r and docker info report
// it, reduced to its numbers. Only the numbers decide whether a kernel can run
// Talos as a container, so the distribution's suffix is not kept.
type KernelRelease struct {
	Major, Minor, Patch int
}

func (k KernelRelease) String() string {
	return fmt.Sprintf("%d.%d.%d", k.Major, k.Minor, k.Patch)
}

// less reports whether k is an older release than o.
func (k KernelRelease) less(o KernelRelease) bool {
	if k.Major != o.Major {
		return k.Major < o.Major
	}
	if k.Minor != o.Minor {
		return k.Minor < o.Minor
	}
	return k.Patch < o.Patch
}

// kernelRelease is the numeric start of a kernel release: major and minor,
// then an optional patch. WSL2 kernels carry a fourth number, as in
// 6.6.87.2-microsoft-standard-WSL2, which falls into the ignored suffix with
// the rest of what a distribution appends.
var kernelRelease = regexp.MustCompile(`\A([0-9]+)\.([0-9]+)(?:\.([0-9]+))?`)

// ParseKernelRelease parses a kernel release such as 6.12.113+deb13-amd64 or
// 7.0.0-43-generic. Major and minor are required and patch is 0 when it is
// missing, as in 6.15. Anything after the numbers is ignored.
func ParseKernelRelease(s string) (KernelRelease, error) {
	m := kernelRelease.FindStringSubmatch(s)
	if m == nil {
		return KernelRelease{}, fmt.Errorf("kernel release %q: want a release such as 6.15.0 or 7.0.0-43-generic, as uname -r prints it", s)
	}
	var k KernelRelease
	var err error
	if k.Major, err = strconv.Atoi(m[1]); err != nil {
		return KernelRelease{}, fmt.Errorf("kernel release %q: %w", s, err)
	}
	if k.Minor, err = strconv.Atoi(m[2]); err != nil {
		return KernelRelease{}, fmt.Errorf("kernel release %q: %w", s, err)
	}
	if m[3] != "" {
		if k.Patch, err = strconv.Atoi(m[3]); err != nil {
			return KernelRelease{}, fmt.Errorf("kernel release %q: %w", s, err)
		}
	}
	return k, nil
}

// containerKernelTalos is the first Talos release, as major and minor, that
// needs containerKernelFloor to run as a container. Talos v1.14 passes each
// overlayfs layer as an open_tree(OPEN_TREE_CLONE) file descriptor to
// fsconfig(FSCONFIG_SET_FD, "lowerdir+"); earlier releases pass paths.
var containerKernelTalos = [2]int{1, 14}

// containerKernelFloor is the oldest kernel on each line that takes overlayfs
// layers as O_PATH file descriptors, which Talos v1.14 needs to run as a
// container. It takes two kernel commits: "ovl: specify layers via file
// descriptors", in 6.13, and "fs: support O_PATH fds with FSCONFIG_SET_FD"
// (0ff053b98a0f), in 6.15 and backported to 6.14.2 and 6.13.11. The last entry
// is the floor of every later line, 7.x included. Below it a node fails with
// FSCONFIG_SET_FD failed: bad file descriptor: key="lowerdir+".
var containerKernelFloor = []KernelRelease{
	{Major: 6, Minor: 13, Patch: 11},
	{Major: 6, Minor: 14, Patch: 2},
	{Major: 6, Minor: 15, Patch: 0},
}

// containerKernelFloorText is containerKernelFloor in words, for the error.
const containerKernelFloorText = "6.15 or later, 6.14.2 or later on the 6.14 line, or 6.13.11 or later on the 6.13 line"

// containerKernelRemedy names distributions whose kernels meet the floor.
const containerKernelRemedy = "Use a host whose kernel qualifies, such as Debian 13 with the trixie-backports kernel, Ubuntu 24.04 with its current HWE kernel (7.0, linux-generic-hwe-24.04), Ubuntu 26.04 or a current Fedora; Debian 13's stable 6.12 kernel and Ubuntu 24.04's first 6.8 kernel are too old."

// meetsContainerFloor reports whether k is at or above containerKernelFloor.
func meetsContainerFloor(k KernelRelease) bool {
	last := containerKernelFloor[len(containerKernelFloor)-1]
	if !k.less(last) {
		return true
	}
	for _, f := range containerKernelFloor {
		if k.Major == f.Major && k.Minor == f.Minor {
			return k.Patch >= f.Patch
		}
	}
	return false
}

// KernelTooOldError is what CheckContainerKernel returns for a Talos release
// that cannot run as a container on the host's kernel, so a caller can tell
// it from a malformed input with errors.As.
type KernelTooOldError struct {
	// TalosVersion is as it was given, and KernelRelease as it was given
	// with surrounding space trimmed.
	TalosVersion  string
	KernelRelease string
}

func (e *KernelTooOldError) Error() string {
	return fmt.Sprintf("Talos %s cannot run as a container on host kernel %s: it needs a kernel of %s, because it passes overlayfs layers to the kernel as file descriptors. %s",
		e.TalosVersion, e.KernelRelease, containerKernelFloorText, containerKernelRemedy)
}

// talosMinor is the start of a Talos release, with or without its leading v,
// such as v1.14.4, 1.14.4 or v1.14.0-beta.1. A prerelease counts as its
// release.
var talosMinor = regexp.MustCompile(`\Av?([0-9]+)\.([0-9]+)\.[0-9]+(?:-[0-9A-Za-z.-]+)?\z`)

// CheckContainerKernel checks that a Talos release can run as a container,
// infra.ImageContainer, on a host whose kernel is kernelRelease, as docker info
// --format '{{.KernelVersion}}' reports it for the Docker daemon. It returns
// nil for a release older than v1.14, which has no floor, and for a kernel at
// or above containerKernelFloor; a *KernelTooOldError otherwise, so the
// refusal names the cause rather than a node failing to boot. It refuses
// inputs it cannot parse with a plain error.
//
// It goes by the kernel's number alone. A distribution kernel numbered below
// the floor that carries the backport, such as one of Ubuntu's 6.14.0 HWE
// builds, is refused: a known limit. A probe that runs the syscalls is left to
// the Docker provider, which has the host to run it on.
func CheckContainerKernel(talosVersion, kernelRelease string) error {
	// A release read from a command's output ends in a newline, which the
	// refusal would otherwise carry into the middle of its sentence.
	kernelRelease = strings.TrimSpace(kernelRelease)
	m := talosMinor.FindStringSubmatch(talosVersion)
	if m == nil {
		return fmt.Errorf("talos version %q: want a release such as %s", talosVersion, DefaultTalosVersion)
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return fmt.Errorf("talos version %q: %w", talosVersion, err)
	}
	minor, err := strconv.Atoi(m[2])
	if err != nil {
		return fmt.Errorf("talos version %q: %w", talosVersion, err)
	}
	k, err := ParseKernelRelease(kernelRelease)
	if err != nil {
		return err
	}
	if major < containerKernelTalos[0] || (major == containerKernelTalos[0] && minor < containerKernelTalos[1]) {
		return nil
	}
	if meetsContainerFloor(k) {
		return nil
	}
	return &KernelTooOldError{TalosVersion: talosVersion, KernelRelease: kernelRelease}
}
