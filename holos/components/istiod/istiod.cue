package holos

// istiod is Istio's control plane in ambient mode: it configures ztunnel and
// the gateways, issues the mesh's workload certificates from its own
// self-signed CA, and deploys a gateway for every Gateway of class istio
// (ingress-gateway). Istio's names are in Istio (istio.cue).

let Waypoint = Capabilities.access.waypoint

holos: spec: tasks: (#HelmTasks & {
	namespace: Istio.namespace
	chart: {
		name:    "\(Istio.charts)/istiod"
		version: Istio.version
		release: "istiod"
	}
	values: {
		profile: "ambient"
		image:   Istio.images.pilot
		// The image istiod renders into every gateway and waypoint Deployment
		// it creates. An image with a / is used as it is, digest included.
		global: proxy: image: Istio.images.proxyv2

		meshConfig: {
			trustDomain: Istio.trustDomain
			// The providers a policy or a Telemetry may name. First the
			// external authorization servers a CUSTOM
			// AuthorizationPolicy may name. holos-authenticator, over gRPC
			// (PlatformAuthenticator.provider): it answers with the headers
			// that make a request to the API server an impersonation. It
			// has two seconds to answer. failOpen stays false, so a request
			// the server cannot answer gets 403.
			extensionProviders: [{
				name: PlatformAuthenticator.provider.name
				envoyExtAuthzGrpc: {
					service: PlatformAuthenticator.provider.service
					port:    PlatformAuthenticator.provider.port
					timeout: "2s"
				}
			}, {
				// The request log of the gateways and the waypoints: a provider
				// logs nothing until a Telemetry names it.
				name: RequestLog.name
				envoyFileAccessLog: {
					path: "/dev/stdout"
					logFormat: labels: RequestLog.fields
				}
			},
				// The same for what calls a waypoint from inside the cluster.
				if Waypoint.enabled {
					name: RequestLog.direct
					envoyFileAccessLog: {
						path: "/dev/stdout"
						logFormat: labels: RequestLog.directFields
					}
				},
			]
		}

		// One replica, as the chart's default, without the chart's
		// HorizontalPodAutoscaler: the cluster has no metrics server, and an
		// autoscaler that cannot read metrics reports Degraded in Argo CD.
		autoscaleEnabled: false

		// The memory istiod asks for, where the cluster sets less than the
		// chart's 2048Mi (#Cluster.sizing). Its CPU request stays the
		// chart's, which Istio merges beneath.
		if Cluster.sizing.memoryRequests.istiod != _|_ {
			resources: requests: memory: Cluster.sizing.memoryRequests.istiod
		}

		// The validator fails closed from the start. helm template renders
		// Ignore, istiod switches it to Fail once the webhook answers, and
		// Argo CD's self-heal would switch it back, the two taking turns
		// (README.md, "Istio"). The chart offers this for exactly that case.
		// istio-base sets the same for the default revision's validator.
		base: validationFailurePolicy: "Fail"

		env: {
			// A Gateway sends a request for a Service labeled
			// istio.io/ingress-use-waypoint through the Service's waypoint.
			// On by default in 1.31; stated, so that a Service given a
			// waypoint behind the ingress Gateway gets its policy. The
			// projects' waypoints rely on it (Capabilities.access).
			ENABLE_INGRESS_WAYPOINT_ROUTING: "true"
		}

		// The waypoint of a project (Capabilities.access.waypoint). These are for the
		// class, and not in the project, where an owner could change them. A rollout
		// takes one pod away before it makes the next, so that it needs no more of the
		// project's quota than the pods that run, and with one pod it needs two.
		if Waypoint.enabled {
			gatewayClasses: "istio-waypoint": {
				deployment: spec: {
					replicas: Waypoint.replicas
					strategy: rollingUpdate: {
						maxSurge: [if Waypoint.replicas > 1 {0}, 1][0]
						maxUnavailable: [if Waypoint.replicas > 1 {1}, 0][0]
					}
					template: spec: {
						topologySpreadConstraints: [{
							maxSkew:           1
							topologyKey:       "kubernetes.io/hostname"
							whenUnsatisfiable: "ScheduleAnyway"
							labelSelector: matchLabels: "gateway.networking.k8s.io/gateway-class-name": "istio-waypoint"
							matchLabelKeys: ["pod-template-hash"]
						}]
						containers: [{name: "istio-proxy", resources: Waypoint.resources}]
					}
				}
				podDisruptionBudget: spec: maxUnavailable: 1
			}
		}

		// istiod trusts the private CA's root, besides the system pool, when
		// it fetches the JWKS for a RequestAuthentication: it reads
		// /cacerts/extra.pem, mounted here from trust-manager's ConfigMap.
		// The chart's jwksResolverExtraRootCA stays empty, since it mounts its
		// own ConfigMap at the same path. No cacerts Secret is created: any of
		// its keys would switch istiod to a plugged-in CA. istiod reads the
		// file at start, so a new root needs an istiod restart.
		volumes: [{
			name: "jwks-extra-cacerts"
			configMap: {
				name: PrivateCA.bundle
				items: [{key: PrivateCA.bundleKey, path: "extra.pem"}]
			}
		}]
		volumeMounts: [{
			name:      "jwks-extra-cacerts"
			mountPath: "/cacerts"
			readOnly:  true
		}]
	}
}).tasks
