package rendertest

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// startPage is the start page's data file, start.yaml, in the schema of
// ghcr.io/holos-run/start (holos-run/container-builder, start/README.md, Data
// file). The server refuses a field it does not know, so the test decodes
// with KnownFields, as it does.
type startPage struct {
	Cluster     string            `yaml:"cluster"`
	Domain      string            `yaml:"domain"`
	Groups      []string          `yaml:"groups"`
	Links       []startLink       `yaml:"links"`
	Commands    []startCommand    `yaml:"commands"`
	Certificate *startCertificate `yaml:"certificate"`
}

type startCertificate struct {
	Title       string `yaml:"title"`
	Description string `yaml:"description"`
	File        string `yaml:"file"`
}

type startCommand struct {
	Title       string `yaml:"title"`
	Description string `yaml:"description"`
	Command     string `yaml:"command"`
}

type startLink struct {
	Title       string `yaml:"title"`
	URL         string `yaml:"url"`
	Description string `yaml:"description"`
	Group       string `yaml:"group"`
}

// startNotPages are the gateway's hosts that are no page a person opens,
// which the start page leaves out (StartPage.hosts, components/start):
// Temporal's frontend gRPC, the shared instance's and the system instance's,
// the render worker's push webhook, and the start page itself.
var startNotPages = []string{"start", "temporal-grpc", "temporal-system-grpc", "render-worker"}

// startHostComponents names the component that serves a host whose name is
// not its component's. Every other host is served by the component of its
// own name.
var startHostComponents = map[string]string{
	"secrets":         "secrets-manager",
	"temporal-system": "temporal",
}

// readStartPage decodes the start.yaml of the ConfigMap start that the start
// component renders for cluster, strictly.
func readStartPage(t *testing.T, clusters, cluster string) startPage {
	t.Helper()
	path := filepath.Join(clusters, cluster, "components", "start", "configmap-start.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: the start component renders no ConfigMap start: %v", cluster, err)
	}
	var cm struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"metadata"`
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal(data, &cm); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if cm.Kind != "ConfigMap" || cm.Metadata.Name != "start" || cm.Metadata.Namespace != "start" {
		t.Fatalf("%s: got %s %s/%s, want ConfigMap start/start", path, cm.Kind, cm.Metadata.Namespace, cm.Metadata.Name)
	}
	file, ok := cm.Data["start.yaml"]
	if !ok {
		t.Fatalf("%s: no key start.yaml", path)
	}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(file)))
	dec.KnownFields(true)
	var page startPage
	if err := dec.Decode(&page); err != nil {
		t.Fatalf("%s: start.yaml is not in the image's schema: %v", path, err)
	}
	return page
}

// TestStartPage checks the start page's data file on every cluster the
// render has:
//
//   - it is in the image's schema: no field the server does not know, a
//     cluster, the groups Apps and Platform in that order, and every link with
//     a title, a description, a group of the two, and an absolute https URL
//     with a host, no user information and no query;
//   - every Platform link is a host routed on the ingress Gateway's https
//     listener in the cluster's own render, so the page links no host the
//     cluster does not serve;
//   - a cluster that does not run the preview kinds, where the onyx-live
//     ResourceGraphDefinition does not render, has no Apps link; one that
//     does has at most one, Onyx (live), to <layer>-live in its apps' zone.
//
// A description is required here, though the schema does not require one:
// a host with no entry in the component's table renders with its own name as
// its title and no description, so this fails until it has a title.
//
// With RENDERTEST_TOOLS=1 it also evaluates, for each cluster:
//
//   - Cluster.liveLayer, and checks that a cluster that runs the preview
//     kinds and sets it (marina) links that layer's live app, and that one
//     that does not set it has no Apps link;
//   - IngressGateway.hosts, and checks that every host whose component the
//     cluster renders is on the page, but those that are no page
//     (startNotPages).
func TestStartPage(t *testing.T) {
	clusters := filepath.Join("..", "deploy", "clusters")
	dirs, err := filepath.Glob(filepath.Join(clusters, "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no rendered clusters: %v", err)
	}
	tools := os.Getenv(toolsVar) == "1"
	if tools {
		requireTools(t)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		t.Run(cluster, func(t *testing.T) {
			page := readStartPage(t, clusters, cluster)
			if page.Cluster != cluster {
				t.Errorf("cluster = %q, want %q", page.Cluster, cluster)
			}
			if page.Domain == "" {
				t.Errorf("no domain")
			}
			if !slices.Equal(page.Groups, []string{"Apps", "Platform"}) {
				t.Errorf("groups = %v, want [Apps Platform]", page.Groups)
			}

			routed := httpsListenerHosts(t, dir)
			keycloak := keycloakHost(t, dir)
			seen := map[string]bool{}
			platform := map[string]bool{}
			var apps []startLink
			for _, l := range page.Links {
				if l.Title == "" || l.Description == "" {
					t.Errorf("link %q to %s: a title and a description are required; give its host an entry in StartPage.hosts (components/start)", l.Title, l.URL)
				}
				u, err := url.Parse(l.URL)
				if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(u.Path, "/") {
					t.Errorf("link %q: url %q is not https://<host>/<path>", l.Title, l.URL)
					continue
				}
				if seen[l.URL] {
					t.Errorf("link %q: url %s is on the page twice", l.Title, l.URL)
				}
				seen[l.URL] = true
				switch l.Group {
				case "Platform":
					platform[u.Host] = true
					if !strings.HasSuffix(u.Host, "."+page.Domain) && u.Host != keycloak {
						t.Errorf("link %q: host %s is not under %s", l.Title, u.Host, page.Domain)
					}
					if !routed[u.Host] {
						t.Errorf("link %q: no route on the ingress Gateway's https listener serves %s in %s's render", l.Title, u.Host, cluster)
					}
				case "Apps":
					apps = append(apps, l)
				default:
					t.Errorf("link %q: group %q, want Apps or Platform", l.Title, l.Group)
				}
			}

			if c := page.Certificate; c == nil || c.Title == "" || c.File != "/etc/private-ca/ca.crt" {
				t.Errorf("certificate = %+v, want the private root at /etc/private-ca/ca.crt", c)
			}

			// Keycloak is two links, one for each realm a person signs in
			// to: the platform's, as themselves, and master, as admin.
			if platform[keycloak] {
				var paths []string
				for _, l := range page.Links {
					if u, err := url.Parse(l.URL); err == nil && u.Host == keycloak {
						paths = append(paths, u.Path)
					}
				}
				if !slices.Equal(paths, []string{"/realms/default/account/", "/admin/master/console/"}) {
					t.Errorf("Keycloak links to %v, want the default realm's account console, then the master realm's admin console", paths)
				}
			}

			// The last command gets an owner's password with the cluster's
			// own kubeconfig, from the Secret keycloak-realm renders for
			// them, each in a block of its own.
			if len(page.Commands) == 0 {
				t.Errorf("no commands: want one that gets each owner's password")
			}
			kubeconfig := "--kubeconfig ~/.config/holos/talos/" + cluster + "/kubeconfig "
			for _, c := range page.Commands {
				if c.Title == "" || c.Description == "" || strings.TrimSpace(c.Command) == "" {
					t.Errorf("command %+v: a title, a description and a command are required", c)
				}
				if !strings.HasPrefix(c.Command, "kubectl ") {
					continue
				}
				if !strings.Contains(c.Command, kubeconfig) {
					t.Errorf("command %q: does not use %s's kubeconfig", c.Title, cluster)
				}
				m := regexp.MustCompile(`--namespace keycloak get secret (\S+) `).FindStringSubmatch(c.Command)
				if m == nil {
					t.Errorf("command %q: reads no Secret in keycloak:\n%s", c.Title, c.Command)
					continue
				}
				if m[1] == "keycloak-admin" {
					if !fileExists(filepath.Join(dir, "components", "keycloak", "externalsecret-keycloak-admin.yaml")) {
						t.Errorf("command %q: keycloak renders no Secret keycloak-admin in %s's render", c.Title, cluster)
					}
					continue
				}
				if !fileExists(filepath.Join(dir, "components", "keycloak-realm", "password-"+m[1]+".yaml")) {
					t.Errorf("command %q: keycloak-realm renders no password %s in %s's render", c.Title, m[1], cluster)
				}
			}

			preview := fileExists(filepath.Join(dir, "components", "app-definition", "resourcegraphdefinition-onyx-live.yaml"))
			if cluster == "marina" && !preview {
				t.Errorf("marina renders no onyx-live ResourceGraphDefinition: the test's check of the live app tests nothing")
			}
			live := regexp.MustCompile(`^https://[a-z]([-a-z0-9]*[a-z0-9])?-live\.app\.` + regexp.QuoteMeta(page.Domain) + `/$`)
			switch {
			case !preview && len(apps) > 0:
				t.Errorf("runs no preview kinds, so want no Apps link; got %+v", apps)
			case len(apps) > 1 || len(apps) == 1 && (apps[0].Title != "Onyx (live)" || !live.MatchString(apps[0].URL)):
				t.Errorf("want at most one Apps link, Onyx (live), to https://<layer>-live.app.%s/; got %+v", page.Domain, apps)
			}

			if !tools {
				return
			}
			out, err := run("..", "cue", "export", "-t", "clusterName="+cluster, "-e", "[if Cluster.liveLayer != _|_ {Cluster.liveLayer}]", "./components", "--out", "json")
			if err != nil {
				t.Fatalf("cue export Cluster.liveLayer: %v\n%s", err, out)
			}
			var layers []string
			if err := json.Unmarshal([]byte(out), &layers); err != nil {
				t.Fatalf("Cluster.liveLayer: %v", err)
			}
			switch {
			case len(layers) == 1 && preview:
				want := "https://" + layers[0] + "-live.app." + page.Domain + "/"
				if len(apps) != 1 || apps[0].URL != want {
					t.Errorf("sets liveLayer %s and runs the preview kinds, so want one Apps link, Onyx (live), to %s; got %+v", layers[0], want, apps)
				}
			case len(layers) == 0 && len(apps) > 0:
				t.Errorf("sets no liveLayer, so want no Apps link; got %+v", apps)
			}

			out, err = run("..", "cue", "export", "-t", "clusterName="+cluster, "-e", "IngressGateway.hosts", "./components", "--out", "json")
			if err != nil {
				t.Fatalf("cue export IngressGateway.hosts: %v\n%s", err, out)
			}
			var hosts map[string]string
			if err := json.Unmarshal([]byte(out), &hosts); err != nil {
				t.Fatalf("IngressGateway.hosts: %v", err)
			}
			if _, ok := hosts["start"]; !ok {
				t.Errorf("start is not among IngressGateway.hosts")
			}
			for name, host := range hosts {
				if slices.Contains(startNotPages, name) {
					if platform[host] {
						t.Errorf("%s (%s) is no page, but the start page links it", name, host)
					}
					continue
				}
				component := name
				if c, ok := startHostComponents[name]; ok {
					component = c
				}
				rendered := fileExists(filepath.Join(dir, "components", component))
				switch {
				case rendered && !platform[host]:
					t.Errorf("%s (%s): the cluster renders %s, but the start page does not link it", name, host, component)
				case !rendered && platform[host]:
					t.Errorf("%s (%s): the cluster does not render %s, but the start page links it", name, host, component)
				}
			}
		})
	}
}

// httpsListenerHosts are the hostnames of the routes on the ingress Gateway's
// https listener in a cluster's render.
func httpsListenerHosts(t *testing.T, dir string) map[string]bool {
	t.Helper()
	hosts := map[string]bool{}
	for _, o := range decodeAll(t, dir) {
		kind, _ := o["kind"].(string)
		if !slices.Contains(routeKinds, kind) {
			continue
		}
		spec, _ := o["spec"].(map[string]any)
		var onHTTPS bool
		refs, _ := spec["parentRefs"].([]any)
		for _, r := range refs {
			ref, _ := r.(map[string]any)
			name, _ := ref["name"].(string)
			namespace, _ := ref["namespace"].(string)
			section, _ := ref["sectionName"].(string)
			if name == gatewayName && namespace == gatewayNamespace && section == sharedListener {
				onHTTPS = true
			}
		}
		if !onHTTPS {
			continue
		}
		names, _ := spec["hostnames"].([]any)
		for _, h := range names {
			if host, ok := h.(string); ok {
				hosts[host] = true
			}
		}
	}
	return hosts
}
