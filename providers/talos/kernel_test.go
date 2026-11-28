package talos

import (
	"errors"
	"strings"
	"testing"
)

func TestParseKernelRelease(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want KernelRelease
	}{
		{"6.12.113+deb13-amd64", KernelRelease{6, 12, 113}},
		{"7.0.0-43-generic", KernelRelease{7, 0, 0}},
		{"6.14.2-arch1-1", KernelRelease{6, 14, 2}},
		{"6.15", KernelRelease{6, 15, 0}},
		{"7.3.4+bpo-amd64", KernelRelease{7, 3, 4}},
		{"6.17.7-300.fc43.x86_64", KernelRelease{6, 17, 7}},
		{"5.14.0-503.el9.x86_64", KernelRelease{5, 14, 0}},
		{"6.12.113+deb13-amd64\n", KernelRelease{6, 12, 113}},
		{"6.6.87.2-microsoft-standard-WSL2", KernelRelease{6, 6, 87}},
		{"5.15.0-1025-gke", KernelRelease{5, 15, 0}},
	} {
		got, err := ParseKernelRelease(tc.in)
		if err != nil {
			t.Errorf("ParseKernelRelease(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseKernelRelease(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	for _, in := range []string{"", "six.twelve", "6", "6.", "-6.12", "v6.12.0", " 6.12"} {
		_, err := ParseKernelRelease(in)
		if err == nil {
			t.Errorf("ParseKernelRelease(%q): want an error", in)
			continue
		}
		if !strings.Contains(err.Error(), `"`+in+`"`) {
			t.Errorf("ParseKernelRelease(%q): error %q does not name the input", in, err)
		}
	}
}

func TestCheckContainerKernel(t *testing.T) {
	for _, tc := range []struct {
		talos, kernel string
		ok            bool
	}{
		// Every example release, with the default Talos.
		{DefaultTalosVersion, "6.12.113+deb13-amd64", false},
		{DefaultTalosVersion, "7.0.0-43-generic", true},
		{DefaultTalosVersion, "6.14.2-arch1-1", true},
		{DefaultTalosVersion, "6.15", true},
		{DefaultTalosVersion, "7.3.4+bpo-amd64", true},
		{DefaultTalosVersion, "6.17.7-300.fc43.x86_64", true},
		{DefaultTalosVersion, "5.14.0-503.el9.x86_64", false},
		// The known limit: an Ubuntu 6.14.0 HWE kernel carries the backport
		// but is refused by its number.
		{DefaultTalosVersion, "6.14.0-37-generic", false},
		{DefaultTalosVersion, "6.6.87.2-microsoft-standard-WSL2", false},
		{DefaultTalosVersion, "5.15.0-1025-gke", false},
		// The edges of the floor.
		{"v1.14.4", "6.12", false},
		{"v1.14.4", "6.13.0", false},
		{"v1.14.4", "6.13.10", false},
		{"v1.14.4", "6.13.11", true},
		{"v1.14.4", "6.14.0", false},
		{"v1.14.4", "6.14.1", false},
		{"v1.14.4", "6.14.2", true},
		{"v1.14.4", "6.15.0", true},
		{"v1.14.4", "6.16.3", true},
		{"v1.14.4", "7.0.0", true},
		{"v1.14.4", "5.15", false},
		{"v1.14.4", "5.20.0", false},
		// Talos releases with and without the floor.
		{"1.14.4", "6.12", false},
		{"v1.13.13", "6.12", true},
		{"1.13.13", "5.15", true},
		{"v1.14.0-beta.1", "6.12", false},
		{"v1.14.0-beta.1", "6.15", true},
		{"v1.15.0", "6.12", false},
		{"v2.0.0", "6.12", false},
		{"v0.99.0", "6.12", true},
	} {
		err := CheckContainerKernel(tc.talos, tc.kernel)
		if tc.ok {
			if err != nil {
				t.Errorf("CheckContainerKernel(%q, %q): %v", tc.talos, tc.kernel, err)
			}
			continue
		}
		var tooOld *KernelTooOldError
		if !errors.As(err, &tooOld) {
			t.Errorf("CheckContainerKernel(%q, %q) = %v, want a *KernelTooOldError", tc.talos, tc.kernel, err)
			continue
		}
		if tooOld.TalosVersion != tc.talos || tooOld.KernelRelease != tc.kernel {
			t.Errorf("CheckContainerKernel(%q, %q): error carries %q, %q", tc.talos, tc.kernel, tooOld.TalosVersion, tooOld.KernelRelease)
		}
		msg := err.Error()
		for _, want := range []string{tc.talos, tc.kernel, "6.15", "6.14.2", "6.13.11", "file descriptors", "Debian 13", "Ubuntu 24.04", "Fedora"} {
			if !strings.Contains(msg, want) {
				t.Errorf("CheckContainerKernel(%q, %q): message %q lacks %q", tc.talos, tc.kernel, msg, want)
			}
		}
	}
}

func TestCheckContainerKernelBadInput(t *testing.T) {
	for _, tc := range []struct {
		talos, kernel, names string
	}{
		{"", "6.15", `""`},
		{"latest", "6.15", `"latest"`},
		{"v1.14", "6.15", `"v1.14"`},
		{"v1.14.4", "", `""`},
		{"v1.14.4", "unknown", `"unknown"`},
		// A bad kernel is refused even for a release without the floor.
		{"v1.13.13", "unknown", `"unknown"`},
	} {
		err := CheckContainerKernel(tc.talos, tc.kernel)
		if err == nil {
			t.Errorf("CheckContainerKernel(%q, %q): want an error", tc.talos, tc.kernel)
			continue
		}
		var tooOld *KernelTooOldError
		if errors.As(err, &tooOld) {
			t.Errorf("CheckContainerKernel(%q, %q): want a plain error, got %v", tc.talos, tc.kernel, err)
		}
		if !strings.Contains(err.Error(), tc.names) {
			t.Errorf("CheckContainerKernel(%q, %q): error %q does not name %s", tc.talos, tc.kernel, err, tc.names)
		}
	}
}
