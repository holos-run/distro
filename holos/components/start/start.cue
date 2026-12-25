package holos

import (
	"encoding/yaml"
	"list"
	"strings"
)

// start is the cluster's start page, at start.<ingressDomain>: one page of
// links to what runs on the cluster, the platform's own services, served by
// ghcr.io/holos-run/start (Cluster.pins.start) from
// holos-run/container-builder. It is laid out as hello is: an ambient
// namespace, its own ServiceAccount, a Deployment and a Service, and a route
// on the ingress Gateway's https listener.
//
// The page's data file is the ConfigMap start, rendered here from the
// platform's own fact, the ingress Gateway's hosts (IngressGateway.hosts), so
// the page never names a service the cluster does not route. The server reads
// the file again every few seconds, so a change to the ConfigMap needs no
// restart of the pod. The page is behind no sign-in, as the hostnames
// themselves are not: it lists nothing a person on the network could not find
// from DNS, and no address and no credential. Its certificate is the
// cluster's public root, which is no secret either.
//
// Its commands are how a site owner gets the password they sign in to the
// realm with: the rsync of the site's cluster state from its credentialHost,
// where the site sets one, then for each owner the kubectl that reads their
// Secret <slug>-user-<username> in keycloak with the cluster's admin
// kubeconfig, and the one that reads the master realm's admin password.
// They name a Secret and a path, and no credential: only the
// holder of the cluster's admin kubeconfig can run them.

let Pins = Cluster.pins.start
let Name = "start"
let Port = 8080
let Labels = {"app.kubernetes.io/name": Name}
let ConfigDir = "/etc/start"
let ConfigFile = "start.yaml"

// CADir is where trust-manager's copy of the private root (PrivateCA.bundle),
// which every namespace has, is mounted, for the page's certificate
// downloads.
let CADir = "/etc/private-ca"

// StartPage is the page's data, start.yaml, in the image's schema
// (container-builder's start/README.md, Data file).
StartPage: {
	// groups are the page's sections, in order.
	groups: {
		apps:     "Apps"
		platform: "Platform"
	}

	// hosts is a title and a one-line description for each host of the
	// ingress Gateway's (IngressGateway.hosts), and component, the registry
	// entry that serves it, which the cluster must take for the page to
	// link it: a host is reserved on every cluster, but only routed where
	// its component renders. listed false marks a host that is no page a
	// person opens. A host with no entry here still gets a link, under its
	// own name and with no description, so a new service shows up at once;
	// holos/rendertest's TestStartPage fails until it has an entry.
	//
	// pages, if set, are the host's links in place of the one to its root:
	// each a title, a description and a path on the host, for a host that
	// serves more than one page a person opens, such as Keycloak's two
	// realms.
	hosts: [HOST=string]: {
		title:       string
		description: string
		component:   string | *HOST
		listed:      bool | *true
		pages?: [...{
			title:       string
			description: string
			path:        =~"^/"
		}]
	}
	hosts: {
		argocd: {
			title:       "Argo CD"
			description: "The platform's Applications and their sync status"
		}
		coder: {
			title:       "Coder"
			description: "Development workspaces, upstream Coder's Community edition, which Coder supports: sign in as yourself"
		}
		headlamp: {
			title:       "Headlamp"
			description: "The cluster's workloads and resources, as the RBAC of the person signed in allows"
		}
		hello: {
			title:       "Hello"
			description: "An echo service, to check the path through the ingress gateway"
		}
		kagent: {
			title:       "kagent"
			description: "Agents that run on Agent Substrate"
		}
		kargo: {
			title:       "Kargo"
			description: "What has been promoted to the cluster, and what is waiting: approve and promote as a platform owner"
		}
		keycloak: {
			title:       "Keycloak"
			description: "Sign-in: the realm's people, groups and clients"
			// The realm people sign in to, and the master realm Keycloak
			// itself is administered in, each with its own sign-in.
			pages: [{
				title:       "Keycloak: \(Brand.name)"
				description: "Your own account in the platform's realm, which Argo CD, the apps and kubectl sign in to: sign in as yourself"
				path:        "/realms/\(Keycloak.realm)/account/"
			}, {
				title:       "Keycloak: master realm"
				description: "Keycloak's own administration, every realm, client and user: sign in as admin with the Keycloak admin password below"
				path:        "/admin/master/console/"
			}]
		}
		// The Holos API answers clients, holos api and MCP, not a browser.
		"holos-api": {
			title:       "Holos API"
			description: "The Holos API's ConnectRPC and MCP endpoint, for holos api and MCP clients"
			listed:      false
		}
		perses: {
			title:       "Perses"
			description: "Dashboards of what each project runs, for the project's people: its requests, CPU, memory, model cost and logs"
		}
		quay: {
			title:       "Quay"
			description: "The cluster's container registry"
		}
		secrets: {
			title:       "Secrets Manager"
			description: "The platform's secrets and who may read them"
			component:   "secrets-manager"
		}
		temporal: {
			title:       "Temporal"
			description: "Workflows and their history"
		}
		"temporal-system": {
			title:       "Temporal (system)"
			description: "The platform's own workflows, for the platform's owners"
			component:   "temporal"
		}
		"temporal-test": {
			title:       "Temporal (test)"
			description: "The workflows of the projects that are not marked as production"
		}
		"temporal-production": {
			title:       "Temporal (production)"
			description: "The workflows of the projects that are marked as production"
		}
		toolhive: {
			title:       "ToolHive"
			description: "The MCP servers for agents, and the commands that connect a client to one"
		}
		// Not pages: Temporal's frontend gRPC, the render worker's push
		// webhook, and this page itself.
		"temporal-grpc": {
			title:       "Temporal gRPC"
			description: "Temporal's frontend, for SDKs and the CLI"
			component:   "temporal"
			listed:      false
		}
		"temporal-system-grpc": {
			title:       "Temporal (system) gRPC"
			description: "The system instance's frontend, for the platform's workers"
			component:   "temporal"
			listed:      false
		}
		"temporal-test-grpc": {
			title:       "Temporal (test) gRPC"
			description: "The test instance's frontend, for SDKs and the CLI"
			component:   "temporal-test"
			listed:      false
		}
		"temporal-production-grpc": {
			title:       "Temporal (production) gRPC"
			description: "The production instance's frontend, for SDKs and the CLI"
			component:   "temporal-production"
			listed:      false
		}
		"render-worker": {
			title:       "Render worker"
			description: "The render worker's push webhook"
			listed:      false
		}
		// A person opens this page from a link to their own request.
		repositories: {
			title:       "Repositories"
			description: "Where the owner of a project signs in to GitHub to connect a repository"
			component:   "capabilities"
			listed:      false
		}
		start: {
			title:       "Start"
			description: "This page"
			listed:      false
		}
	}

	// taken are the registry entries this cluster takes, and tabled the
	// hosts with an entry in hosts.
	let Taken = [for C in clusterRegistry[Cluster.name] {C.name}]

	// URLOf is the base of a host's links: its public name's where the
	// cluster has moved to it (IngressGateway.urls), since Keycloak's
	// consoles sign in at the one URL Keycloak has.
	let URLOf = {
		for HOST, NAME in IngressGateway.hosts {
			(HOST): [if IngressGateway.urls[HOST] != _|_ {IngressGateway.urls[HOST]}, "https://\(NAME)"][0]
		}
	}
	let Tabled = [for HOST, _ in hosts {HOST}]

	// platform are the links to the platform's services: each host with an
	// entry that is listed and whose component the cluster takes, and each
	// host with none, under its own name.
	let Platform = list.Concat([
		[for HOST, URL in URLOf if list.Contains(Tabled, HOST)
			let T = hosts[HOST] if T.listed && list.Contains(Taken, T.component) && T.pages == _|_ {
				title:       T.title
				description: T.description
				url:         "\(URL)/"
				group:       groups.platform
			}],
		[for HOST, URL in URLOf if list.Contains(Tabled, HOST)
			let T = hosts[HOST] if T.listed && list.Contains(Taken, T.component) && T.pages != _|_
			for P in T.pages {
				title:       P.title
				description: P.description
				url:         "\(URL)\(P.path)"
				group:       groups.platform
			}],
		[for HOST, URL in URLOf if !list.Contains(Tabled, HOST) {
			title: HOST
			url:   "\(URL)/"
			group: groups.platform
		}],
	])

	// commands get each owner's password on this cluster (Keycloak.users,
	// components/keycloak.cue), each in a code block of its own on the page.
	// decode is a site owner's helper that base64-decodes each value of a
	// Secret's data in the JSON it reads.
	let Kubeconfig = "~/.config/holos/talos/\(Cluster.name)/kubeconfig"
	let Commands = list.Concat([
		[if Cluster.site.credentialHost != _|_ {
			title:       "Copy the cluster credentials"
			description: "From \(Cluster.site.credentialHost), before the commands below"
			command:     "rsync -avxHP \(Cluster.site.credentialHost):.config/holos/ ~/.config/holos/ --delete\n"
		}],
		[for U in list.Sort([for _, V in Keycloak.users {V}], {x: _, y: _, less: x.username < y.username}) {
			title:       "Get \(U.username)'s password"
			description: "The password \(U.username) signs in to Keycloak with on \(Cluster.name)"
			command:     """
				kubectl --kubeconfig \(Kubeconfig) \\
				  --namespace \(Keycloak.namespace) get secret \(Brand.slug)-user-\(U.username) -o json \\
				  | decode \\
				  | jq .password -r

				"""
		}],
		// The master realm's bootstrap admin, admin, whose password is the
		// Secret keycloak-admin that the keycloak component renders
		// (components/keycloak, bootstrapAdmin).
		[{
			title:       "Get the Keycloak admin password"
			description: "The password admin signs in to Keycloak: master realm with, linked above"
			command:     """
				kubectl --kubeconfig \(Kubeconfig) \\
				  --namespace \(Keycloak.namespace) get secret keycloak-admin -o json \\
				  | decode \\
				  | jq .password -r

				"""
		}],
	])

	data: {
		cluster: Cluster.name
		domain:  IngressGateway.domain
		"groups": [groups.apps, groups.platform]
		links: [for L in list.Sort(Platform, {
			x:    _
			y:    _
			less: strings.ToLower(x.title) < strings.ToLower(y.title)
		}) {
			// Each field in a conditional, as CUE puts the fields of a
			// conditional before the others, and the file reads best in
			// the schema's order.
			if L.description != _|_ {title: L.title, url: L.url, description: L.description, group: L.group}
			if L.description == _|_ {title: L.title, url: L.url, group: L.group}
		}]
		commands: Commands
		// The cluster's private root, which every site of the cluster
		// chains to, offered for download in PEM and as a profile Safari
		// on iPhone and iPad installs.
		certificate: {
			title:       "\(Cluster.name) root CA"
			description: "The root certificate the cluster's sites chain to. Trust it to open them without a warning."
			file:        "\(CADir)/\(PrivateCA.bundleKey)"
		}
	}
}

holos: spec: tasks: (#ResourcesTasks & {
	resources: {
		// Its route is on the ingress Gateway's shared listener, which
		// admits the platform's namespaces alone (IngressGateway.routes).
		Namespace: (Name): metadata: labels: Istio.ambient & IngressGateway.routes

		// Its own ServiceAccount, so its mesh identity is its own.
		ServiceAccount: (Name): metadata: namespace: Name

		ConfigMap: (Name): {
			metadata: namespace: Name
			data: (ConfigFile):  yaml.Marshal(StartPage.data)
		}

		Deployment: (Name): {
			metadata: namespace: Name
			spec: {
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName:           Name
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  Name
							image: "ghcr.io/holos-run/start:\(Pins.version)@\(Pins.digest)"
							args: ["-listen", ":\(Port)", "-config", "\(ConfigDir)/\(ConfigFile)"]
							ports: [{name: "http", containerPort: Port}]
							// The kubelet's probe reaches an ambient pod from
							// 169.254.7.127, which cilium-resources' policy
							// admits.
							livenessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							readinessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							resources: {
								requests: {cpu: "10m", memory: "16Mi"}
								limits: memory: "64Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							// The ConfigMap as a directory, not a subPath, so
							// the kubelet updates the file when the ConfigMap
							// changes and the server reads it again.
							volumeMounts: [{
								name:      "config"
								mountPath: ConfigDir
								readOnly:  true
							}, {
								name:      "private-ca"
								mountPath: CADir
								readOnly:  true
							}]
						}]
						volumes: [{
							name: "config"
							configMap: name: Name
						}, {
							name: "private-ca"
							configMap: name: PrivateCA.bundle
						}]
					}
				}
			}
		}

		Service: (Name): {
			metadata: namespace: Name
			spec: {
				selector: Labels
				ports: [{name: "http", port: 80, targetPort: "http"}]
			}
		}

		HTTPRoute: (Name): {
			metadata: namespace: Name
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [IngressGateway.hosts[Name]]
				rules: [{backendRefs: [{name: Name, port: 80}]}]
			}
		}
	}
}).tasks
