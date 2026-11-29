package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// APIVersion is the Docker Engine API version every call names. 1.44 is
// Docker 25, and the oldest version Docker 29 still serves, so the provider
// runs against every Docker from 25 on and its calls mean the same on each.
const APIVersion = "v1.44"

// DefaultSocket is the rootful Docker daemon's socket.
const DefaultSocket = "/var/run/docker.sock"

// client is a Docker Engine API client over HTTP, which is all the API is:
// the provider needs a dozen calls, and the module takes no dependency for
// them (docs/go-module.md).
type client struct {
	base string
	hc   *http.Client
}

// SocketHost returns the socket path of a DOCKER_HOST value: the default
// socket for an empty one, the path of a unix:// one. Any other, such as
// tcp:// or ssh://, is refused: the provider checks the host's routes, ports
// and memory as the machine it runs on sees them, so its Docker must be that
// machine's.
func SocketHost(dockerHost string) (string, error) {
	if dockerHost == "" {
		return DefaultSocket, nil
	}
	path, ok := strings.CutPrefix(dockerHost, "unix://")
	if !ok || path == "" {
		return "", fmt.Errorf("DOCKER_HOST %q: want unix:///path/to/docker.sock, the Docker of the machine talosvm runs on", dockerHost)
	}
	return path, nil
}

// unixClient is an HTTP client that reaches the daemon over its socket.
func unixClient(socket string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		DisableCompression: true,
	}}
}

// apiError is an answer of the daemon other than success.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("docker: %d %s: %s", e.Status, http.StatusText(e.Status), e.Message)
}

// notFound reports whether err is the daemon's 404.
func notFound(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// do sends one call and decodes a JSON answer into out, when out is not nil.
func (c *client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	resp, err := c.send(ctx, method, path, query, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("docker: %s %s: %w", method, path, err)
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("docker: %s %s: %w", method, path, err)
	}
	return nil
}

// stream sends one call whose answer is a stream of JSON messages, as an
// image pull's is, reads it to its end, and fails on a message that carries
// an error, which the daemon sends after its 200.
func (c *client) stream(ctx context.Context, method, path string, query url.Values) error {
	resp, err := c.send(ctx, method, path, query, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(bufio.NewReader(resp.Body))
	for {
		var msg struct {
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if err := dec.Decode(&msg); err == io.EOF {
			return nil
		} else if err != nil {
			return fmt.Errorf("docker: %s %s: %w", method, path, err)
		}
		if msg.Error != "" {
			return fmt.Errorf("docker: %s %s: %s", method, path, msg.Error)
		}
	}
}

func (c *client) send(ctx context.Context, method, path string, query url.Values, body any) (*http.Response, error) {
	u := c.base + "/" + APIVersion + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker: %s %s: %w", method, path, err)
	}
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var m struct {
			Message string `json:"message"`
		}
		msg := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &m) == nil && m.Message != "" {
			msg = m.Message
		}
		return nil, &apiError{Status: resp.StatusCode, Message: msg}
	}
	return resp, nil
}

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
