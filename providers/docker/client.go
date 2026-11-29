package docker

import (
	"strings"

	"go.holos.run/distro/providers/internal/dockerapi"
)

// APIVersion is the Docker Engine API version every call names
// (dockerapi.APIVersion).
const APIVersion = dockerapi.APIVersion

// DefaultSocket is the rootful Docker daemon's socket.
const DefaultSocket = dockerapi.DefaultSocket

// SocketHost returns the socket path of a DOCKER_HOST value
// (dockerapi.SocketHost): the default socket for an empty one, the path of a
// unix:// one, and an error for any other.
func SocketHost(dockerHost string) (string, error) {
	return dockerapi.SocketHost(dockerHost)
}

// notFound reports whether err is the daemon's 404.
func notFound(err error) bool { return dockerapi.NotFound(err) }

// The parts of the Engine API's types the provider reads and writes.

type info struct {
	Name            string   `json:"Name"`
	OSType          string   `json:"OSType"`
	KernelVersion   string   `json:"KernelVersion"`
	MemTotal        int64    `json:"MemTotal"`
	NCPU            int      `json:"NCPU"`
	CgroupVersion   string   `json:"CgroupVersion"`
	SecurityOptions []string `json:"SecurityOptions"`
	ServerVersion   string   `json:"ServerVersion"`
	OperatingSystem string   `json:"OperatingSystem"`
}

// securityOption reports whether the daemon lists the named security
// option, such as rootless or userns, which docker info prints as
// name=<name> followed by its settings.
func (in info) securityOption(name string) bool {
	for _, o := range in.SecurityOptions {
		if first, _, _ := strings.Cut(o, ","); first == "name="+name {
			return true
		}
	}
	return false
}

type containerSummary struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Labels map[string]string `json:"Labels"`
	State  string            `json:"State"`
	Ports  []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

// name is the container's name without Docker's leading slash.
func (s containerSummary) name() string {
	if len(s.Names) == 0 {
		return ""
	}
	return strings.TrimPrefix(s.Names[0], "/")
}

type containerInspect struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	State struct {
		Status string `json:"Status"`
	} `json:"State"`
	HostConfig struct {
		NanoCpus     int64                    `json:"NanoCpus"`
		Memory       int64                    `json:"Memory"`
		PortBindings map[string][]portBinding `json:"PortBindings"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress  string `json:"IPAddress"`
			IPAMConfig *struct {
				IPv4Address string `json:"IPv4Address"`
			} `json:"IPAMConfig"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

type networkResource struct {
	Name   string            `json:"Name"`
	ID     string            `json:"Id"`
	Driver string            `json:"Driver"`
	Labels map[string]string `json:"Labels"`
	IPAM   struct {
		Config []ipamConfig `json:"Config"`
	} `json:"IPAM"`
	Containers map[string]struct {
		Name        string `json:"Name"`
		IPv4Address string `json:"IPv4Address"`
	} `json:"Containers"`
}

type ipamConfig struct {
	Subnet  string `json:"Subnet"`
	Gateway string `json:"Gateway,omitempty"`
}

type volume struct {
	Name   string            `json:"Name"`
	Labels map[string]string `json:"Labels"`
}

type portBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

type mount struct {
	Type   string `json:"Type"`
	Source string `json:"Source,omitempty"`
	Target string `json:"Target"`
}

// containerCreate is the body of POST /containers/create.
type containerCreate struct {
	Hostname         string              `json:"Hostname"`
	Image            string              `json:"Image"`
	Env              []string            `json:"Env"`
	Labels           map[string]string   `json:"Labels"`
	ExposedPorts     map[string]struct{} `json:"ExposedPorts,omitempty"`
	StopTimeout      int                 `json:"StopTimeout"`
	HostConfig       hostConfig          `json:"HostConfig"`
	NetworkingConfig networkingConfig    `json:"NetworkingConfig"`
}

type hostConfig struct {
	Privileged     bool                     `json:"Privileged"`
	SecurityOpt    []string                 `json:"SecurityOpt"`
	NanoCpus       int64                    `json:"NanoCpus"`
	Memory         int64                    `json:"Memory"`
	MemorySwap     int64                    `json:"MemorySwap"`
	ReadonlyRootfs bool                     `json:"ReadonlyRootfs"`
	CgroupnsMode   string                   `json:"CgroupnsMode"`
	Mounts         []mount                  `json:"Mounts"`
	PortBindings   map[string][]portBinding `json:"PortBindings,omitempty"`
	Sysctls        map[string]string        `json:"Sysctls,omitempty"`
	UsernsMode     string                   `json:"UsernsMode,omitempty"`
}

type networkingConfig struct {
	EndpointsConfig map[string]endpointSettings `json:"EndpointsConfig"`
}

type endpointSettings struct {
	IPAMConfig struct {
		IPv4Address string `json:"IPv4Address"`
	} `json:"IPAMConfig"`
}

// networkCreate is the body of POST /networks/create.
type networkCreate struct {
	Name   string            `json:"Name"`
	Driver string            `json:"Driver"`
	Labels map[string]string `json:"Labels"`
	IPAM   struct {
		Config []ipamConfig `json:"Config"`
	} `json:"IPAM"`
}

// volumeCreate is the body of POST /volumes/create.
type volumeCreate struct {
	Name   string            `json:"Name"`
	Labels map[string]string `json:"Labels"`
}
