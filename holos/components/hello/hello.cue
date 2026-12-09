package holos

// hello is a small echo service in an ambient namespace, routed from the
// ingress Gateway at hello.<ingressDomain>, to show the path from the laptop
// through the gateway to a mesh workload: the gateway terminates TLS with the
// private CA's wildcard and reaches the pod over HBONE through its node's
// ztunnel. Traefik's whoami (Cluster.pins.hello) answers with the request it
// received.

let Pins = Cluster.pins.hello
let Name = "hello"
let Port = 8080
let Labels = {"app.kubernetes.io/name": Name}

holos: spec: artifacts: [(#ResourcesArtifact & {
	resources: {
		// Its route is on the ingress Gateway's shared listener, which
		// admits the platform's namespaces alone (IngressGateway.routes).
		Namespace: (Name): metadata: labels: Istio.ambient & IngressGateway.routes

		// Its own ServiceAccount, so its mesh identity is its own.
		ServiceAccount: (Name): metadata: namespace: Name

		Deployment: (Name): {
			metadata: namespace: Name
			spec: {
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName: Name
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  "whoami"
							image: "docker.io/traefik/whoami:\(Pins.version)@\(Pins.digest)"
							args: ["--port", "\(Port)", "--name", Name]
							ports: [{name: "http", containerPort: Port}]
							// The kubelet's probe reaches an ambient pod from
							// 169.254.7.127, which cilium-resources' policy
							// admits.
							readinessProbe: httpGet: {
								path: "/health"
								port: "http"
							}
							resources: {
								requests: {cpu: "10m", memory: "16Mi"}
								limits: memory: "32Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
						}]
					}
				}
			}
		}

		Service: (Name): {
			metadata: namespace: Name
			// A harmless, visible change that the Attested_Promotion
			// hand-test promoted to marina by a push to main: the worker
			// rendered, attested and promoted it, and Kargo synced it.
			metadata: labels: "promotion.holos.run/hand-test": "push"
			// The same, for a change promoted to marina by break-glass, with
			// the worker stopped.
			metadata: annotations: "promotion.holos.run/hand-test": "break-glass"
			// The same, for one change promoted to the two clusters that
			// promote at once, each by its own render, gates and Stage.
			if Cluster.name == "marina" || Cluster.name == "shipyard" {
				metadata: labels: "promotion.holos.run/hand-test-clusters": "each-its-own"
			}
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
}).artifact]
