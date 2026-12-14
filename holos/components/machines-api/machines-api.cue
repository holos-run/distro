package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/yaml"
	"list"
	"strings"
)

// machines-api is the server that answers a stock fly CLI on the cluster
// (the Machines_Service_On_Marina planning project), at
// https://machines-api.<ingressDomain>: one Deployment of the release's
// distroless image, serving plain HTTP on 8080 behind the ingress gateway,
// which terminates TLS, in the mesh namespace machines-api. It is deployed the
// way the Secrets Manager is (components/secrets-manager).
//
// Every call carries one token, a Kubernetes ServiceAccount token of the
// app's ServiceAccount with the server's own audience, which
// `kubectl machines token` mints: the bearer on the API planes and the
// password of registry user x. The server verifies it against the cluster's
// issuer, accepts it only for MachinesAPI.appServiceAccount, and lets it act
// on the app its namespace names and no other (interview Q23, Q25, Q26). It
// acts under its own ServiceAccount and impersonates no one. It holds no
// grant of its own: a claim that opts in grants it what it needs in the
// claim's namespace and atespace (#Project.machinesAPI, components/project).
//
// MachinesAPI (components/machines-api.cue) holds the release, the names, the
// host, the issuer and the audience.
//
// The server keeps each app's state as Release and Machine objects, group
// machines.holos.run, in the app's namespace (the project's section 5). Their
// CRDs are the release asset machines-api-crds-v<version>.yaml, vendored
// unmodified in vendor/<version>/ for each version a cluster pins. They are
// validated by CEL in the API server, with no webhook, so ADR 0003 has
// nothing to check. Each is vendored with the sha256 the release's
// `checksums` lists for it, which the Holos project co-signing key signs in
// `checksums.asc` (holos-run/machines-api-release, README, Verify). Marina
// pins v0.49.1, whose CRDs are v0.45.0's byte for byte: v0.44.0's and the
// namespaced DataServiceKind's (MachinesAPI.dataServiceKinds), and shipyard v0.44.0, whose AppKind is
// namespaced and has the fields of v0.43.0's, which stays vendored so that a
// revert renders. The CRDs of v0.43.0 are v0.42.0's but for an example in a message, and v0.42.0's AppKind adds sets.secrets (member or
// owner) to the CRDs of v0.36.0 through v0.41.0 (whose AppKind added
// sets.runsWithMembers to v0.35.0's sets.serves and egress); from v0.24.0 they differ in the AppKind's
// registries, which must be dotted public DNS names and add to the cluster's
// copy list, and its credentials. holos-run/machines-api is private, and its
// releases from v0.24.0 are published in holos-run/machines-api-release:
// https://github.com/holos-run/machines-api-release/releases/download/v0.43.0/machines-api-crds-v0.43.0.yaml
// sha256:1beb9def6d25b7b1ef96c6e09facbb36874a74488fb94097557c1321dc999ff9
// https://github.com/holos-run/machines-api-release/releases/download/v0.44.0/machines-api-crds-v0.44.0.yaml
// sha256:434912b9358bcc1488d11daf395dd6a11b62df3c92c332af5f64698941609081
// https://github.com/holos-run/machines-api-release/releases/download/v0.45.0/machines-api-crds-v0.45.0.yaml
// sha256:9344cb94927ff505f584ad80149146f0f89f51cde3312d1f931a873914bb213a
// https://github.com/holos-run/machines-api-release/releases/download/v0.46.0/machines-api-crds-v0.46.0.yaml
// sha256:9344cb94927ff505f584ad80149146f0f89f51cde3312d1f931a873914bb213a
// https://github.com/holos-run/machines-api-release/releases/download/v0.47.0/machines-api-crds-v0.47.0.yaml
// sha256:9344cb94927ff505f584ad80149146f0f89f51cde3312d1f931a873914bb213a
// https://github.com/holos-run/machines-api-release/releases/download/v0.48.0/machines-api-crds-v0.48.0.yaml
// sha256:9344cb94927ff505f584ad80149146f0f89f51cde3312d1f931a873914bb213a
// https://github.com/holos-run/machines-api-release/releases/download/v0.49.0/machines-api-crds-v0.49.0.yaml
// sha256:9344cb94927ff505f584ad80149146f0f89f51cde3312d1f931a873914bb213a
// https://github.com/holos-run/machines-api-release/releases/download/v0.49.1/machines-api-crds-v0.49.1.yaml
// sha256:9344cb94927ff505f584ad80149146f0f89f51cde3312d1f931a873914bb213a
// https://github.com/holos-run/machines-api-release/releases/download/v0.50.0/machines-api-crds-v0.50.0.yaml
// sha256:9344cb94927ff505f584ad80149146f0f89f51cde3312d1f931a873914bb213a
// https://github.com/holos-run/machines-api-release/releases/download/v0.51.0/machines-api-crds-v0.51.0.yaml
// sha256:9344cb94927ff505f584ad80149146f0f89f51cde3312d1f931a873914bb213a
//
// From v0.24.0 the asset also holds the AppKind's CRD (MachinesAPI.appKinds):
// the release that reads the kinds of app. Its
// Machine and Release CRDs are v0.23.0's, byte for byte. A cluster whose
// pin names it renders an AppKind for each kind (AppKinds,
// components/app-kinds.cue), in the same sync as the CRD. The AppKind is
// cluster-scoped up to v0.43.0 and namespaced from v0.44.0, and the API
// server refuses the one CRD over the other, so Argo CD cannot compare or
// sync this component across v0.44.0 until the old CRD is deleted by hand,
// with the server stopped (holos/README.md, The AppKinds' namespace).
//
// They render in this component, beside the server, and Argo CD applies a
// CustomResourceDefinition before the other kinds of the same sync, as it
// does holos-controller's. The server needs them only when a call reads or
// writes an app's state. No ClusterRole aggregates these kinds to admin:
// only the server writes them, under the Role an opted-in claim grants it,
// and the claim's AppProject refuses them, since they are not on its list
// (#ProjectKinds, manifests.cue).

let MA = MachinesAPI
let NS = MA.namespace
let Name = MA.server
let Labels = {"app.kubernetes.io/name": Name}

// SATokenDir is the pod's own ServiceAccount mount, whose ca.crt is the
// cluster's CA, which signed the API server's certificate, and whose token is
// the bearer of the server's calls to the issuer's host for discovery and the
// JWKS, as for Substrate's API server (Authentication, components/substrate).
// The server sends it to no other host. The kubelet rotates the token in
// place, and the server reads the file for each call.
let SATokenDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// Vendor is the pinned release's vendored files.
let Vendor = "vendor/\(MA.version)"

holos: spec: artifacts: [(#FileArtifact & {
	files: ["\(Vendor)/machines-api-crds-v\(MA.version).yaml"]

	// Argo CD does not prune the CRDs: deleting one deletes every object of
	// its kind, and the Releases are the record of each deploy.
	patches: list.Concat([[{
		target: {
			group: "apiextensions.k8s.io"
			kind:  "CustomResourceDefinition"
		}
		patch: yaml.Marshal({
			apiVersion: "apiextensions.k8s.io/v1"
			kind:       "CustomResourceDefinition"
			metadata: {
				name: "any"
				annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
			}
		})
	}], OnRequestPath.patches, OnCredentials.patches])

	resources: {
		// The API's route is on the ingress Gateway's shared listener,
		// which admits the platform's namespaces alone
		// (IngressGateway.routes): without the label machines-api's own
		// host would not answer. Every app's route is on the apps
		// listener (MachinesAPI.parentRef), which admits this namespace by
		// its name, kubernetes.io/metadata.name, and not by the label.
		Namespace: (NS): metadata: labels: Istio.ambient & Substrate.api.access & IngressGateway.routes

		// The server's own identity: its mesh identity, and the account
		// every Kubernetes call it makes is audited under. Fetching the
		// issuer's discovery document and JWKS needs no grant of its own:
		// the API server's default ClusterRoleBinding
		// system:service-account-issuer-discovery admits every
		// ServiceAccount.
		ServiceAccount: (Name): metadata: namespace: NS

		// The guard rails (MachinesAPI.rules), as the JSON the server reads
		// from MachinesAPI.rulesFile at startup. A release before the one
		// that reads it ignores the file and its variable.
		ConfigMap: (MA.rulesConfigMap): {
			metadata: namespace: NS
			data: (MA.rulesKey): RulesJSON
		}

		// The private root of the creator client's realm, where it is
		// another cluster's (MachinesAPI.creatorClient).
		OnCreatorClient.resources

		Deployment: (Name): {
			metadata: namespace: NS
			spec: {
				// One replica, replaced rather than rolled: later releases
				// keep each Machine's lease in memory (the project's
				// section 5), and two replicas would each hold their own.
				replicas: 1
				strategy: type:        "Recreate"
				selector: matchLabels: Labels
				template: {
					// The rules are read once at startup, so a change to them
					// replaces the pod.
					metadata: {
						labels: Labels
						annotations: "holos.run/rules-hash": strings.SliceRunes(hex.Encode(sha256.Sum256(RulesJSON)), 0, 8)
					}
					spec: {
						serviceAccountName:           Name
						automountServiceAccountToken: true
						securityContext: {
							runAsNonRoot: true
							runAsUser:    65532
							runAsGroup:   65532
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  Name
							image: MA.image
							env:   Env
							ports: list.Concat([[{name: "http", containerPort: MA.port}], OnSecrets.containerPorts, OnAppRoles.containerPorts, OnCredentials.containerPorts])
							// The kubelet's probes reach an ambient pod from
							// 169.254.7.127, which cilium-resources' policy
							// admits.
							volumeMounts: list.Concat([RulesMounts, OnSubstrate.mounts, OnRequestPath.mounts, OnCredentials.mounts, OnCreatorClient.mounts])
							livenessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							readinessProbe: httpGet: {
								path: "/healthz"
								port: "http"
							}
							resources: {
								requests: {cpu: "10m", memory: "32Mi"}
								limits: memory: "128Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
						}]
						volumes: list.Concat([RulesVolumes, OnSubstrate.volumes, OnCreatorClient.volumes])
					}
				}
			}
		}

		Service: (Name): {
			metadata: namespace: NS
			spec: {
				selector: Labels
				ports: list.Concat([[{name: "http", port: MA.port, targetPort: "http"}], OnSecrets.servicePorts])
			}
		}

		// Every path goes to the server: the Machines API under /v1, uiex
		// under /api/v1, GraphQL at /graphql, the registry under /v2, and
		// /healthz, which tells only the version.
		//
		// flyctl's HTTP client repeats a POST on a 502 or a 503, so the server
		// never answers either after a side effect, and nothing between it and
		// flyctl may repeat a request it has received. The standard channel's
		// HTTPRoute has no retry field (gateway-api), so istiod gives this
		// route its default policy: two retries on connect-failure,
		// refused-stream, and the gRPC statuses unavailable and cancelled,
		// and on no HTTP status, since it names no retriable code. Each is a
		// request that never reached the server or an answer the server does
		// not give, so no request is repeated once the server has it.
		HTTPRoute: (Name): {
			metadata: namespace: NS
			spec: {
				parentRefs: [IngressGateway.parentRef]
				hostnames: [MA.host]
				rules: [{backendRefs: [{name: Name, port: MA.port}]}]
			}
		}

		// The grant to read the worker pods' logs (MachinesAPI.workerLogs),
		// in the pool's namespace and no other: list on pods, to find the
		// worker pods, and get on pods/log, to follow each one's log; with
		// byPool list on workerpools.ate.dev, to find the pools the
		// Machines' worker selector matches, and without it get on pods, the
		// restart count an older release reads. It lists rather than
		// watches, so it holds no watch. A pod's log there holds the output
		// of every actor on it, whichever claim's, and the grant reaches
		// every pod there, whatever pool the server follows, so the server
		// keeps only its Machines' lines
		// (security-the-service-reads-every-tenants-worker-logs).
		if MA.workerLogs.grant {
			Role: (MA.workerLogs.role): {
				metadata: namespace: MA.workerLogs.namespace
				rules: MA.workerLogs.rules
			}
			RoleBinding: (MA.workerLogs.role): {
				metadata: namespace: MA.workerLogs.namespace
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     MA.workerLogs.role
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
		}

		// The server's watch of the app namespaces, list and watch on
		// Namespaces, cluster wide, from the release that finds its apps by
		// the label each opted-in claim puts on its Namespace
		// (MachinesAPI.claimObjects). A Namespace's labels are all it reads;
		// it gets nothing in one by this grant. Without it the server goes
		// on with MACHINES_API_APPS alone, and with claimObjects.only it
		// finds nothing.
		if MA.claimObjects.enabled {
			let W = MA.claimObjects.namespaceWatch
			ClusterRole: (W): rules: [{
				apiGroups: [""]
				resources: ["namespaces"]
				verbs: ["list", "watch"]
			}]
			ClusterRoleBinding: (W): {
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     W
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
		}

		// The server's App records (MachinesAPI.appRecords): it creates an
		// App for a person's fly apps create or fly launch, and reads and
		// lists them for the caps, the wait and the creator's reach; from
		// the release that serves fly apps destroy, deletes the creator's
		// App, whose children KRO then removes; and
		// gets an App's registry Organization, to name a
		// registry organization the platform did not make. Only the server
		// writes an App: the platform's admission refuses every other
		// writer (components/project/app_admission.cue).
		if MA.appRecords.enabled {
			let A = MA.appRecords.clusterRole
			ClusterRole: (A): rules: [{
				apiGroups: [MA.group]
				resources: ["apps"]
				verbs: ["create", "get", "list", if MA.appRecords.destroys {"delete"}]
			}, {
				apiGroups: ["quay.holos.run"]
				resources: ["organizations"]
				verbs: ["get"]
			}]
			// From the release that reads the kinds of app
			// (MachinesAPI.appKinds), an AppKind for each kind (AppKinds,
			// components/app-kinds.cue), which Argo CD applies after the
			// CRD above, in the same sync.
			if MA.appKinds.enabled {
				for _, K in MachinesAPIKinds {
					AppKind: (K.name): K.object
				}
			}
			ClusterRoleBinding: (A): {
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     A
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
		}

		// The server's read of the kinds of app, from the release that
		// reads them (MachinesAPI.appKinds), on every cluster that runs it,
		// with App records or not: get, list and watch on the AppKinds and the
		// write of their status alone, the Ready condition, in a Role of this
		// namespace where they are in it (appKinds.namespaced); get on the KRO
		// definitions they name, and get and list on the records of every
		// kind but App, whose grant is above, with create and delete from
		// the release that writes them (appKinds.writesRecords), and patch
		// from the release that marks a root ready (appKinds.marksReady). The server fails closed where
		// it may not list the AppKinds, so the grant goes with the release.
		if MA.appKinds.released {
			let R = MA.appKinds.clusterRole
			let Others = [for P in MA.appKinds.recordPlurals if P != KRO.app.plural {P}]

			// From the release that reads the kinds of managed data service
			// (MachinesAPI.dataServiceKinds), the DataServiceKinds beside the
			// AppKinds, in the same change that installs their CRD.
			let DS = MA.dataServiceKinds.released
			let KindRules = [{
				apiGroups: [MA.group]
				resources: ["appkinds", if DS {"dataservicekinds"}]
				verbs: ["get", "list", "watch"]
			}, {
				apiGroups: [MA.group]
				resources: ["appkinds/status", if DS {"dataservicekinds/status"}]
				verbs: ["get", "update", "patch"]
			}]
			if MA.appKinds.namespaced {
				let L = MA.appKinds.role
				Role: (L): {
					metadata: namespace: NS
					rules: KindRules
				}
				RoleBinding: (L): {
					metadata: namespace: NS
					roleRef: {
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "Role"
						name:     L
					}
					subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
				}
			}
			ClusterRole: (R): rules: list.Concat([[if !MA.appKinds.namespaced for K in KindRules {K}], [{
				apiGroups: ["kro.run"]
				resources: ["resourcegraphdefinitions"]
				verbs: ["get"]
			}], [if len(Others) > 0 {
				apiGroups: [MA.group]
				resources: Others
				verbs: ["get", "list", if MA.appKinds.writesRecords for V in ["create", "delete"] {V}, if MA.appKinds.marksReady {"patch"}]
			}]])
			ClusterRoleBinding: (R): {
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     R
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
		}

		// The kinds of managed data service (MachinesAPI.dataServiceKinds,
		// DataServices, components/data-services.cue): a DataServiceKind for
		// each, in the server's namespace beside the AppKinds, which Argo CD
		// applies after the CRD in the same sync, and the server's create,
		// get, list, watch and delete on each kind's records, cluster-scoped,
		// which the platform's admission lets it alone write
		// (components/project/app_admission.cue). The label folds in the
		// kinds' checks (DataServicesOK): a kind that fails one fails the
		// render.
		if MA.dataServiceKinds.enabled && DataServices.enabled {
			let D = MA.dataServiceKinds
			for _, K in DataServices.kinds {
				DataServiceKind: (K.name): K.object & {
					metadata: labels: "app.kubernetes.io/name": [if DataServicesOK {Name}][0]
				}
			}
			ClusterRole: (D.clusterRole): rules: [{
				apiGroups: [MA.group]
				resources: D.recordPlurals
				// patch writes a service's attachments annotation
				// (A.attachmentsAnnotation, app_admission.cue), from 0.46.0.
				verbs: ["create", "get", "list", "watch", "patch", "delete"]
			}]
			ClusterRoleBinding: (D.clusterRole): {
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     D.clusterRole
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}

			// The platform's names, from 0.48.0: a person chooses a Valkey's
			// name, which becomes a namespace, so the server refuses the
			// prefixes and names no app may take itself, read from the policy
			// app-record (its prefixes), its binding (the params) and the
			// ConfigMap the binding names in KRO's namespace (the reserved
			// names, AppAdmission.params, project/app_admission.cue). Get by
			// name only; without it the server checks only kube- and project-.
			let Names = "\(Name)-platform-names"
			ClusterRole: (Names): rules: [{
				apiGroups: ["admissionregistration.k8s.io"]
				resources: ["validatingadmissionpolicies", "validatingadmissionpolicybindings"]
				resourceNames: ["app-record"]
				verbs: ["get"]
			}]
			ClusterRoleBinding: (Names): {
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     Names
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
			Role: (Names): {
				metadata: namespace: KRO.namespace
				rules: [{
					apiGroups: [""]
					resources: ["configmaps"]
					resourceNames: ["app-admission"]
					verbs: ["get"]
				}]
			}
			RoleBinding: (Names): {
				metadata: namespace: KRO.namespace
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     Names
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
		}

		// The server's get on the claims' robot Secrets in its own namespace,
		// by name, and no other Secret (MachinesAPI.registryFront). Only with
		// an opted-in claim: a rule with no resourceNames would reach every
		// Secret here. holos-controller writes each Secret, under the grant the
		// claim renders (components/project); the server only reads it. Not
		// where each claim's own Role alone grants it
		// (MachinesAPI.claimObjects.only).
		if MA.registryFront.enabled && len(MA.apps) > 0 && !MA.claimObjects.only {
			Role: (MA.registryFront.rbac): {
				metadata: namespace: NS
				rules: [{
					apiGroups: [""]
					resources: ["secrets"]
					resourceNames: [for APP in MA.apps {"\(MA.registryFront.secretPrefix)\(APP)"}]
					verbs: ["get"]
				}]
			}
			RoleBinding: (MA.registryFront.rbac): {
				metadata: namespace: NS
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     MA.registryFront.rbac
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
		}

		// The image copy's repositories (MachinesAPI.imageCopy): each
		// opted-in claim's Role lets the server create a quay.holos.run
		// Repository in the claim's namespace, and this policy holds what
		// it may create to the copy's own shape, so the grant reaches no
		// other Quay repository, Secret or URL: only a create; never an
		// adoption, a webhook or a CA bundle; the platform's Quay
		// credentials, as the claim's own Repository names them; public; in
		// the claim's own organization; marked as a copy; never the claim's
		// own repository's name; and named for its Quay repository, with
		// each _ and . a -. failurePolicy Fail, and no webhook.
		if MA.imageCopy.enabled && Quay.enabled {
			ValidatingAdmissionPolicy: (MA.imageCopy.policy): spec: {
				failurePolicy: "Fail"
				matchConditions: [{
					name:       "machines-api"
					expression: "request.userInfo.username == 'system:serviceaccount:\(NS):\(Name)'"
				}]
				matchConstraints: resourceRules: [{
					apiGroups: ["quay.holos.run"]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE", "DELETE"]
					resources: ["repositories", "repositories/status"]
				}]
				let Copy = "'The Machines service may create only a public Repository for a copied image in the app\\'s own organization, and '"
				validations: [
					{
						expression:        "request.operation == 'CREATE' && !has(request.subResource)"
						message:           "The Machines service only creates a Repository for a copied image."
						messageExpression: "'The Machines service only creates a Repository for a copied image, and may not ' + request.operation.lowerAscii() + ' ' + request.namespace + '/' + request.name + '.'"
						reason:            "Forbidden"
					},
					{
						expression:        "request.operation != 'CREATE' || ((!has(object.spec.adopt) || object.spec.adopt == false) && !has(object.spec.webhook) && (!has(object.spec.caBundle) || size(object.spec.caBundle) == 0))"
						message:           "The Machines service may not create a Repository that adopts one, has a webhook or carries a CA bundle."
						messageExpression: "\(Copy) + request.namespace + '/' + request.name + ' adopts a repository, has a webhook or carries a CA bundle.'"
						reason:            "Forbidden"
					},
					{
						expression:        "request.operation != 'CREATE' || (has(object.spec.credentialsSecretRef) && object.spec.credentialsSecretRef.name == '\(Quay.credentials.controller)' && !has(object.spec.credentialsSecretRef.key))"
						message:           "The Machines service may create a Repository only with the platform's Quay credentials."
						messageExpression: "\(Copy) + request.namespace + '/' + request.name + ' names other Quay credentials.'"
						reason:            "Forbidden"
					},
					{
						expression:        "request.operation != 'CREATE' || (object.spec.visibility == 'public' && object.spec.organizationRef == request.namespace && object.metadata.?labels[?'\(MA.imageCopy.label)'].orValue('') == 'true')"
						message:           "The Machines service may create only a public Repository, marked as a copy, in the app's own organization."
						messageExpression: "\(Copy) + request.namespace + '/' + request.name + ' is not public, not in organization ' + request.namespace + ', or not marked \(MA.imageCopy.label).'"
						reason:            "Forbidden"
					},
					{
						expression:        "request.operation != 'CREATE' || (object.spec.name != request.namespace && object.metadata.name == object.spec.name.replace('_', '-').replace('.', '-'))"
						message:           "The Machines service may create a Repository only named for its Quay repository, and never the app's own."
						messageExpression: "\(Copy) + request.namespace + '/' + request.name + ' is not named for its Quay repository, or is the app\\'s own.'"
						reason:            "Forbidden"
					},
				]
			}
			ValidatingAdmissionPolicyBinding: (MA.imageCopy.policy): spec: {
				policyName: MA.imageCopy.policy
				validationActions: ["Deny"]
			}
		}

		// The sets of related claims (MachinesAPI.sets): the server's grant
		// of Services and AuthorizationPolicies in its own namespace, where
		// it writes a root's Service and a member's policy on the waypoint,
		// and reads a member's own app-<member> policy, whose rules it copies
		// with the root's groups; and the admission policy that holds every
		// write it makes of either kind to exactly those two shapes, so the
		// grant reaches nothing else here: no other name, no Service with
		// another selector, port or type, no policy off the waypoint, and no
		// rule that admits another identity or another host. failurePolicy
		// Fail, and no webhook.
		if MA.sets.enabled {
			let S = MA.sets
			Role: (S.role): {
				metadata: namespace: NS
				rules: [
					{
						apiGroups: [""]
						resources: ["services"]
						verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
					},
					{
						apiGroups: ["security.istio.io"]
						resources: ["authorizationpolicies"]
						verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
					},
				]
			}
			RoleBinding: (S.role): {
				metadata: namespace: NS
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "Role"
					name:     S.role
				}
				subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
			}
			ValidatingAdmissionPolicy: (S.policy): spec: (#MachinesAPISetsPolicy & {
				namespace:       NS
				server:          Name
				waypoint:        AR.waypoint.ref
				appsPort:        AR.port
				selector:        Labels
				egressPrincipal: S.egressPrincipal
				signinPrincipal: "\(Istio.trustDomain)/ns/\(NS)/sa/signin-"
				issuer:          Keycloak.issuer
				appDomain:       MA.appDomain
				dnsDomain:       Cluster.network.dnsDomain
				group:           MA.group
				groupsClaim:     Keycloak.groupsClaim
				sets:            S
				if MA.creatorClient.enabled {creatorProject: MA.creatorClient.project}
				servingMembers: MA.setApps.enabled
			}).spec
			ValidatingAdmissionPolicyBinding: (S.policy): spec: {
				policyName: S.policy
				validationActions: ["Deny"]
			}
		}

		// The secrets listener answers the egress gateway alone
		// (MachinesAPI.secrets): ztunnel refuses port 8081 to every
		// connection whose mesh identity is not the gateway's, a plaintext
		// one with none among them, as Istio's STRICT mode itself is
		// rendered for ztunnel. A deny, so the API's port keeps admitting
		// the ingress gateway and the kubelet's probes as before.
		if MA.secrets.enabled {
			AuthorizationPolicy: "\(Name)-secrets": {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: Labels
					action: "DENY"
					rules: [{
						from: [{source: notPrincipals: [MA.secrets.egressPrincipal]}]
						to: [{operation: ports: ["\(MA.secrets.port)"]}]
					}]
				}
			}
		}

		// The credential provider (MachinesAPI.credentials): its Service,
		// whose name the gateway dials and the server's servicedns
		// certificate carries (the servicedns signer names the Services
		// that select the pod when the pod asks for its certificate, so the
		// Service must exist first: Argo CD applies a Service before a
		// Deployment of the same sync, and the pod's rollout follows); a
		// DENY like the secrets listener's, so ztunnel refuses its port to
		// every mesh identity but the gateway's, which keeps out the pods of
		// other namespaces but not actors, who reach the port through the
		// gateway as its identity, so the server's check of the caller's
		// pod certificate for gatewayID is the only gate against an actor;
		// and the platform secrets the kinds' credentials
		// name, copied here from the Secrets Manager's namespace through a
		// store that may read those alone, which the server may get by name
		// and no other Secret here.
		if MA.credentials.enabled {
			let C = MA.credentials
			let Held = Cluster.providers.machinesAPI.apps.platformSecrets
			let Names = [for N, _ in C.platformSecrets if list.Contains(Held, N) {N}]
			Service: (C.service): {
				metadata: namespace: NS
				spec: {
					selector: Labels
					ports: [{name: "credentials", port: C.port, targetPort: "credentials", appProtocol: "grpc"}]
				}
			}
			AuthorizationPolicy: (C.policy): {
				metadata: namespace: NS
				spec: {
					selector: matchLabels: Labels
					action: "DENY"
					rules: [{
						from: [{source: notPrincipals: [C.egressPrincipal]}]
						to: [{operation: ports: ["\(C.port)"]}]
					}]
				}
			}
			if len(Names) > 0 {
				(#ScopedSecretStore & {
					name:      C.store
					namespace: NS
					secrets:   list.SortStrings(Names)
				}).resources
			}
			for N, V in C.platformSecrets if list.Contains(Held, N) {
				// Owner, as kagent's copy of the same platform secret: the
				// platform secret is the truth. Until it is written by hand
				// through the Secrets Manager this reports an error, and the
				// gateway refuses the kind's requests to the host with 403.
				ExternalSecret: (N): {
					metadata: namespace: NS
					spec: {
						refreshInterval: "1h"
						secretStoreRef: {kind: "SecretStore", name: C.store}
						target: creationPolicy: "Owner"
						data: [{secretKey: V.key, remoteRef: {key: N, property: V.key}}]
					}
				}
			}

			// An empty resourceNames would grant every Secret here, so the Role
			// renders only for a cluster that holds a platform secret.
			if len(Names) > 0 {
				Role: (C.role): {
					metadata: namespace: NS
					rules: [{
						apiGroups: [""]
						resources: ["secrets"]
						resourceNames: list.SortStrings(Names)
						verbs: ["get"]
					}]
				}
				RoleBinding: (C.role): {
					metadata: namespace: NS
					roleRef: {
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "Role"
						name:     C.role
					}
					subjects: [{kind: "ServiceAccount", name: Name, namespace: NS}]
				}
			}
		}

		// Each app's own name, <app>.app.<ingressDomain>, on the request
		// path (MachinesAPI.requestPath): every host of the apps' zone, on
		// the ingress Gateway's apps listener (MachinesAPI.parentRef), a
		// listener of its own, so no platform service's name is behind this
		// route. A Gateway API wildcard also matches names of more than one
		// label under the zone, which the server finds no app for. The
		// server checks the app's token itself; the same retry policy holds
		// as for the route above.
		//
		// With appRoles each opted-in claim's app has a route of its own to
		// its sign-in proxy instead (AppRoles, below), and the wildcard is
		// not rendered: a name no claim holds finds no route.
		if MA.requestPath && !MA.appRoles.enabled {
			HTTPRoute: "\(Name)-apps": {
				metadata: namespace: NS
				spec: {
					parentRefs: [MA.parentRef]
					hostnames: [MA.wildcard]
					rules: [{backendRefs: [{name: Name, port: MA.port}]}]
				}
			}
		}

		if MA.appRoles.enabled {
			AppRoles
		}

		// Each client here, every claim's sign-in client (AppRoles) and the
		// login client (Login), names the Instance in keycloak, which
		// holos-controller allows only with a ReferenceGrant there.
		if MA.appRoles.enabled || MA.login.enabled {
			ReferenceGrant: "\(Name)-clients": {
				apiVersion: "security.holos.run/v1alpha1"
				metadata: namespace: PlatformController.instance.namespace
				spec: {
					from: [{
						group:     "keycloak.holos.run"
						kind:      "Client"
						namespace: NS
					}]
					to: [{
						group: "keycloak.holos.run"
						kind:  "Instance"
						name:  PlatformController.instance.name
					}]
				}
			}
		}

		if MA.login.enabled {
			Login
		}
	}
}).artifact]

let L = MA.login

// Login is a person's sign-in to the service (MachinesAPI.login): the login
// client, here beside the claims' sign-in clients, and the members group with
// its membership, in keycloak beside /platform/owners, where they need no
// ReferenceGrant. The controller finds a member by email among the realm's
// users, whose Users keycloak-realm and the claims make. The Client leaves
// spec.adopt unset, which is false: a client of that name that this Client
// did not create, such as one made by hand, is a Conflict (Ready=False) and is
// never seized.
let Login = {
	Client: (L.client): {
		metadata: namespace: NS
		spec: {
			clientId:    L.client
			type:        "public"
			description: "kubectl machines login: a person's sign-in to machines-api"
			instanceRef: PlatformController.instance
			// The standard flow only for the web view, whose callback
			// is the one redirect URI (MachinesAPI.login.webView).
			standardFlow: L.webView
			if L.webView {
				redirectUris: [L.callback]
			}
			deviceAuthorizationGrant: true
			accessTokenLifespan:      L.lifespan
			fullScopeAllowed:         false
			ownAudience:              true
		}
	}
	Group: (L.group.name): {
		metadata: namespace: PlatformController.instance.namespace
		spec: {
			path: strings.TrimPrefix(L.group.path, "/")
			instanceRef: name: PlatformController.instance.name
		}
	}
	GroupMembership: (L.group.name): {
		metadata: namespace: PlatformController.instance.namespace
		spec: {
			instanceRef: name: PlatformController.instance.name
			groupRef: name:    L.group.name
			members: [for E in L.members {email: E}]
		}
	}
}

// OnLogin is the server's -oidc- flags, which make it take a person's token
// of the realm for the login client (MachinesAPI.login), when enabled; empty
// otherwise. The issuer's discovery and keys are public and fetched with no
// bearer, over the private root the server mounts with the Substrate wiring.
let OnLogin = {
	let Set = [
		{name: "MACHINES_API_OIDC_ISSUER", value: L.issuer},
		{name: "MACHINES_API_OIDC_ISSUER_CA_FILE", value: L.caFile},
		{name: "MACHINES_API_OIDC_AUDIENCE", value: L.client},
		{name: "MACHINES_API_OIDC_AUTHORIZED_PARTY", value: L.client},
		{name: "MACHINES_API_OIDC_MEMBER", value: L.member},
		if L.webView {{name: "MACHINES_API_WEB_REDIRECT_URL", value: L.callback}},
	]
	env: [if L.enabled for X in Set {X}]
}

// OnCreatorClient is the server's -creator-client- flags, which make it
// take the named client's token as a creator's (MachinesAPI.creatorClient),
// when enabled; empty otherwise. Where the client's realm is another
// cluster's, the server trusts that cluster's root, mounted from the
// ConfigMap the component renders with it (ClusterRoots, cluster-roots.cue).
let CC = MA.creatorClient
let OnCreatorClient = {
	let Set = {
		env: [
			{name: "MACHINES_API_CREATOR_CLIENT", value: CC.name},
			{name: "MACHINES_API_CREATOR_CLIENT_ISSUER", value: CC.issuer},
			{name: "MACHINES_API_CREATOR_CLIENT_ISSUER_CA_FILE", value: CC.caFile},
			{name: "MACHINES_API_CREATOR_CLIENT_AUDIENCE", value: CC.audience},
			{name: "MACHINES_API_CREATOR_CLIENT_PROJECT", value: CC.project},
			{name: "MACHINES_API_CREATOR_CLIENT_TITLE", value: CC.title},
		]
		mounts: [if CC.peer {name: "creator-client-ca", mountPath: CC.caDir, readOnly: true}]
		volumes: [if CC.peer {name: "creator-client-ca", configMap: name: CC.caConfigMap}]
		resources: {
			if CC.peer {
				ConfigMap: (CC.caConfigMap): {
					metadata: namespace: NS
					data: "ca.crt":      ClusterRoots[CC.cluster]
				}
			}
		}
	}
	env: [if CC.enabled for X in Set.env {X}]
	mounts: [if CC.enabled for X in Set.mounts {X}]
	volumes: [if CC.enabled for X in Set.volumes {X}]
	resources: {
		if CC.enabled {Set.resources}
	}
}

let AR = MA.appRoles

// OnSets is the server's sets of related claims (MachinesAPI.sets), when
// enabled; empty otherwise: its own namespace, where it writes a root's
// Service and a member's policy, the waypoint and the app plane's Service
// they are of, the egress gateway's mesh identity, the person's groups and
// the prefix of a project's role groups.
let OnSets = {
	let S = MA.sets
	let Set = [
		{name: "MACHINES_API_SETS_NAMESPACE", value: NS},
		{name: "MACHINES_API_SETS_WAYPOINT", value: AR.waypoint.name},
		{name: "MACHINES_API_SETS_APPS_SERVICE", value: AR.service},
		{name: "MACHINES_API_SETS_EGRESS_PRINCIPAL", value: S.egressPrincipal},
		{name: "MACHINES_API_OIDC_GROUPS", value: S.groups},
		{name: "MACHINES_API_PROJECT_ROLE_GROUP", value: S.roleGroup},
	]
	env: [if S.enabled for X in Set {X}]
}

// RoleRules are the waypoint's rules, two for each opted-in claim
// (MachinesAPI.appRoles.claims, MachinesAPIClaims): its app's host, from its
// own sign-in proxy's mesh identity, with a token the RequestAuthentication
// verified from the realm for the claim's own client or kubectl, the reads
// for the claim's three groups and every other method for its owner and
// editor groups. The requestPrincipals condition is what refuses a request
// with no token, which RequestAuthentication passes as anonymous. From the
// pin gate MachinesAPI.claimObjects each claim also renders its two rules in
// a policy of its own; this list keeps them until the pin
// machinesAPI.claimObjectsOnly empties it (MachinesAPI.claimObjects.only,
// the-shared-entries-and-the-hook-job-removed).
let RoleRules = [if !MA.claimObjects.only for APP, _ in AR.claims for R in MachinesAPIClaims[APP].rules {R}]

// Audiences are the shared RequestAuthentication's: every claim's client's and
// kubectl's (AR.audiences), or, where each claim's own RequestAuthentication
// takes its client's (MachinesAPI.claimObjects.only), kubectl's alone, so the
// list is never empty.
let Audiences = [
	if MA.claimObjects.only {[Keycloak.clients.kubectl]},
	AR.audiences,
][0] & [_, ...]

// Moved is whether the claims render their own sign-in (MachinesAPIClaims,
// signin) in project-<claim>, from the pin gate MachinesAPI.claimObjects,
// and not this component.
let Moved = MA.claimObjects.enabled

// PruneGuard is put on each claim's sign-in objects while this component
// renders them, so that the sync that moves them to project-<claim> cannot
// delete them first. Argo CD tracks an object by its tracking-id annotation,
// which names one Application: when the objects leave this render, this
// Application prunes every live object that still names it, and the two
// Applications sync the same commit in no set order, so it could delete
// the client, the proxy and the route before project-<claim> applies them,
// and project-<claim> would make them anew, a gap in sign-in. Argo CD reads
// a prune's sync options from the live object, since the render has none
// left, and skips one marked Prune=false. With this guard live before the
// move, the move is one merge: this Application skips the prune, and
// project-<claim>'s apply writes its own tracking-id, after which this
// Application no longer sees the objects; its server-side apply, under the
// same field manager, leaves out the annotation and so removes it, and the
// claim prunes them as any other object of its own from then on. The cookie
// secret's ExternalSecret and Password carry Prune=false,Delete=false
// already (#GeneratedSecret), which the guard leaves as it is.
let PruneGuard = {
	metadata: annotations: "argocd.argoproj.io/sync-options": "Prune=false"
}

// StatusGE400 is a filter of Envoy's on a response's status, 400 and above.
let StatusGE400 = {status_code_filter: comparison: {
	op: "GE"
	value: {default_value: 400, runtime_key: "machines_api.status_ge_400"}
}}

// LocalReply is the waypoint's answer to a request it refuses: Envoy's own
// body, RBAC: access denied for a policy's refusal, with the request ID the
// waypoint holds for the request after it, and that ID in the x-request-id
// response header, so a person can quote it and an operator can find the
// waypoint's access log line (AccessLog). Istio's stock body has no ID. It
// applies to every local reply of 400 and above, the 401 of a bad token
// among them, and to no answer from the server or an app.
let LocalReply = {
	let Format = "%LOCAL_REPLY_BODY%. Request ID: %REQ(X-REQUEST-ID)%\n"
	mappers: [{
		filter: StatusGE400
		headers_to_add: [{
			header: {key: "x-request-id", value: "%REQ(X-REQUEST-ID)%"}
			append_action: "OVERWRITE_IF_EXISTS_OR_ADD"
		}]
		body_format_override: {
			text_format_source: inline_string: Format
			content_type: "text/plain; charset=utf-8"
		}
	}]
}

// AccessLog is the waypoint's access log, on its stdout, for every answer of
// 400 and above, so the request ID a refusal names finds its line:
// kubectl logs -n machines-api deploy/machines-api-waypoint | grep <id>.
// The mesh logs nothing otherwise. A format of its own rather than a
// Telemetry's, whose format would be Istio's default and carry the path with
// its query: the time, the request ID, the host, the method, the status and
// why, and the Istio policy that refused it, and no path, header or cookie.
let AccessLog = [{
	name:   "envoy.access_loggers.stdout"
	filter: StatusGE400
	typed_config: {
		"@type": "type.googleapis.com/envoy.extensions.access_loggers.stream.v3.StdoutAccessLog"
		log_format: text_format_source: inline_string: "[%START_TIME%] request_id=%REQ(X-REQUEST-ID)% host=%REQ(:AUTHORITY)% method=%REQ(:METHOD)% status=%RESPONSE_CODE% details=%RESPONSE_CODE_DETAILS%\n"
	}
}]

// AppRoles is the sign-in and the role check in front of the app plane
// (MachinesAPI.appRoles). A request for an app's name takes this path:
//
//	browser or curl
//	  -> the ingress gateway, the app's own route signin-<app>, which
//	     removes the identity headers
//	  -> the app's sign-in proxy, which sends a request with no session to
//	     Keycloak with the app's own client, and otherwise adds the ID token
//	     as a bearer and the identity headers, to the app plane's Service,
//	     keeping the Host
//	  -> ztunnel, to the waypoint over HBONE
//	  -> the waypoint: RequestAuthentication (the realm), AuthorizationPolicy
//	     (the app's proxy, the app's client or kubectl, the claim's groups by
//	     host and method), or 403 RBAC: access denied with the request ID
//	  -> the server's app plane, which takes off the token and the session
//	     cookies, and on to a Machine through Substrate's router
let AppRoles = {
	// The app plane, with the waypoint. Port http, so the waypoint reads it
	// as HTTP.
	Service: (AR.service): {
		metadata: {
			namespace: NS
			labels: "istio.io/use-waypoint": AR.waypoint.name
		}
		spec: {
			selector: Labels
			ports: [{name: "http", port: AR.port, targetPort: "apps"}]
		}
	}

	// The waypoint, for the Services that name it, of which there is one.
	// One HBONE listener, which is how ztunnel hands it a connection.
	Gateway: (AR.waypoint.name): {
		metadata: {
			namespace: NS
			labels: "istio.io/waypoint-for": "service"
		}
		spec: {
			gatewayClassName: AR.waypoint.class
			listeners: [{name: "mesh", port: 15008, protocol: "HBONE"}]
		}
	}

	// A bearer token, when the request has one, must be a realm ID token for
	// an app's client or for kubectl: a realm token for any other audience is
	// a 403, logged as jwt_authn_access_denied{Audiences_in_Jwt_are_not_allowed}
	// (marina, 2026-11-30), and Envoy answers a token it cannot verify at
	// all with a 401. The policy then
	// takes only the host's own app's client or kubectl. A request with none
	// passes here as anonymous, and RoleRules refuse it. The token is not
	// forwarded: the waypoint removes it, and the server would.
	RequestAuthentication: (AR.waypoint.name): {
		metadata: namespace: NS
		spec: {
			targetRefs: [AR.waypoint.ref]
			jwtRules: [{
				issuer:    Keycloak.issuer
				audiences: Audiences
				fromHeaders: [{name: "Authorization", prefix: "Bearer "}]
				forwardOriginalToken: false
			}]
		}
	}

	// Who reaches which app's name (RoleRules). An ALLOW policy refuses every
	// request no rule matches, so with no opted-in claim it refuses all.
	// Where the claims' own policies alone hold the rules
	// (MachinesAPI.claimObjects.only) it has none, and stays: an ALLOW
	// policy with no rules matches nothing, so it is what refuses every
	// request no claim's policy admits, as a waypoint with no ALLOW policy
	// at all would admit everything.
	AuthorizationPolicy: (AR.waypoint.name): {
		metadata: namespace: NS
		spec: {
			targetRefs: [AR.waypoint.ref]
			action: "ALLOW"
			if len(RoleRules) > 0 {
				rules: RoleRules
			}
		}
	}

	// The refusal with its request ID (LocalReply) and the access log
	// (AccessLog), merged into the waypoint's HTTP connection managers.
	EnvoyFilter: "\(AR.waypoint.name)-local-reply": {
		metadata: namespace: NS
		spec: {
			targetRefs: [AR.waypoint.ref]
			configPatches: [{
				applyTo: "NETWORK_FILTER"
				match: listener: filterChain: filter: name: "envoy.filters.network.http_connection_manager"
				patch: {
					operation: "MERGE"
					value: typed_config: {
						"@type":            "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager"
						local_reply_config: LocalReply
						access_log:         AccessLog
					}
				}
			}]
		}
	}

	// ztunnel admits the app plane's port from the waypoint alone, a
	// plaintext caller with no identity among those refused, so a pod that
	// dials the server's address past the waypoint is refused. A deny, as
	// for the secrets port, so the API's port is as before.
	AuthorizationPolicy: "\(Name)-apps": {
		metadata: namespace: NS
		spec: {
			selector: matchLabels: Labels
			action: "DENY"
			rules: [{
				from: [{source: notPrincipals: [AR.waypoint.principal]}]
				to: [{operation: ports: ["\(AR.port)"]}]
			}]
		}
	}

	// ztunnel admits every sign-in proxy's port from the ingress gateway's
	// mesh identity alone.
	AuthorizationPolicy: "signin": {
		metadata: namespace: NS
		spec: {
			selector: matchLabels: AR.proxyPods
			action: "ALLOW"
			rules: [{
				from: [{source: principals: [IngressGateway.principal]}]
				to: [{operation: ports: ["\(AR.proxyPort)"]}]
			}]
		}
	}

	// Each claim's sign-in (MachinesAPIClaims, signin), here until the
	// claims render their own (Moved), each object with PruneGuard but the
	// cookie secret's two, which have Prune=false,Delete=false of their own.
	if !Moved {
		for APP, _ in AR.claims {
			let SI = MachinesAPIClaims[APP].signin
			for KIND, OBJS in SI for NAME, OBJ in OBJS {
				(KIND): (NAME): OBJ
				if KIND != "ExternalSecret" && KIND != "Password" {
					(KIND): (NAME): PruneGuard
				}
			}
		}
	}
}

// OnAppRoles is the server's app plane (MachinesAPI.appRoles), when enabled;
// empty otherwise: MACHINES_API_APP_LISTEN, and the port apps on the
// container, which the app plane's Service names.
let OnAppRoles = {
	let Set = {
		env: [{name: "MACHINES_API_APP_LISTEN", value: ":\(AR.port)"}]
		containerPorts: [{name: "apps", containerPort: AR.port}]
	}
	env: [if AR.enabled for X in Set.env {X}]
	containerPorts: [if AR.enabled for X in Set.containerPorts {X}]
}

// Env is the server's configuration (cmd/machines-api at the release). It is
// the environment rather than flags, so a release older than the one that
// reads a setting still starts: the server refuses an unknown flag and
// ignores an unknown variable.
//
//   - MACHINES_API_LISTEN, the plain HTTP port, since TLS ends at the gateway.
//   - MACHINES_API_ISSUER, the cluster's ServiceAccount issuer. It must be
//     set: the server refuses to start without one.
//   - MACHINES_API_ISSUER_CA_FILE and MACHINES_API_ISSUER_TOKEN_FILE, the CA
//     the issuer's certificate is checked against and the bearer of calls
//     to the issuer's host, both from the pod's ServiceAccount mount.
//   - MACHINES_API_AUDIENCE, the aud every token must carry.
//   - MACHINES_API_SERVICE_ACCOUNT, the one ServiceAccount name a token may
//     be for.
//   - MACHINES_API_ORGANIZATION, the slug of the one organization flyctl is
//     shown.
//   - MACHINES_API_APP_DOMAIN, the domain each app answers in, for the
//     hostname the server reports. Releases before the one that reads it
//     ignore it.
//   - MACHINES_API_RULES_FILE, the guard rails' JSON from the ConfigMap
//     MachinesAPI.rulesConfigMap, mounted read-only at
//     MachinesAPI.rulesDir. Releases before the one that reads it ignore it.
let Env = list.Concat([Base, OnRegion.env, OnSubstrate.env, OnRequestPath.env, OnWorkerLogs.env, OnSecrets.env, OnDataServices.env, OnKinds.env, OnCredentials.env, OnRegistryFront.env, OnAppRoles.env, OnLogin.env, OnSets.env, OnCreatorClient.env])

// OnRegion is the cluster's one region (MachinesAPI.region), when it has
// one; empty otherwise: MACHINES_API_REGION, the code, which every release
// from 0.16.0 names in the discovery document, and from 0.17.0 also lists
// for the regions call, answers every placement with and reports on each
// Machine; and MACHINES_API_REGION_NAME, its name, which fly launch prints
// and releases before 0.17.0 ignore.
let OnRegion = {
	env: [if MA.region != _|_ for X in [
		{name: "MACHINES_API_REGION", value: MA.region.code},
		{name: "MACHINES_API_REGION_NAME", value: MA.region.name},
	] {X}]
}

let Base = [
	{name: "MACHINES_API_LISTEN", value: ":\(MA.port)"},
	{name: "MACHINES_API_ISSUER", value: MA.issuer},
	{name: "MACHINES_API_ISSUER_CA_FILE", value: "\(SATokenDir)/ca.crt"},
	{name: "MACHINES_API_ISSUER_TOKEN_FILE", value: "\(SATokenDir)/token"},
	{name: "MACHINES_API_AUDIENCE", value: MA.audience},
	{name: "MACHINES_API_SERVICE_ACCOUNT", value: MA.appServiceAccount},
	{name: "MACHINES_API_ORGANIZATION", value: MA.organization},
	{name: "MACHINES_API_APP_DOMAIN", value: MA.appDomain},
	{name: "MACHINES_API_RULES_FILE", value: MA.rulesFile},
]

// RulesJSON is MachinesAPI.rules as the server reads them.
let RulesJSON = json.Marshal(MA.rules)

let RulesMounts = [{name: "rules", mountPath: MA.rulesDir, readOnly: true}]
let RulesVolumes = [{name: "rules", configMap: name: MA.rulesConfigMap}]

// OnSubstrate is what the server needs to answer the Machine calls, each
// Machine an actor in its app's atespace (MachinesAPI.substrate), on a cluster
// that pins the release's init helper (MachinesAPI.initImage); empty
// otherwise, and the server answers no Machine call.
//
//   - The volume api: the pod's own ServiceAccount token for Substrate's API,
//     for the ten minutes that are the shortest the API server issues, which
//     the kubelet rotates in place and the server reads for each call; and
//     the servicedns signer's live trust bundle, which the API server's
//     certificate chains to, as the atespace hook Job projects them
//     (#AteAPIJob). The API server's NetworkPolicy admits the pod by its
//     namespace's label (Substrate.api.access, on the namespace above).
//   - The volume private-ca: trust-manager's bundle of the private root,
//     which the cluster's Quay's certificate chains to.
//   - MACHINES_API_SUBSTRATE_ADDRESS, _CA_FILE and _TOKEN_FILE, the API.
//   - MACHINES_API_INIT_IMAGE, the init helper's image by digest.
//   - MACHINES_API_REGISTRIES and MACHINES_API_REGISTRY_CA_FILE, the
//     registries an image may come from and the root their certificates
//     chain to.
//   - MACHINES_API_WORKER_SELECTOR, every template's worker selector.
//   - MACHINES_API_APPS, the opted-in claims, reconciled at startup; from
//     the release that watches the app namespaces (MachinesAPI.claimObjects)
//     the fallback for a claim whose Namespace has no label yet, and not set
//     where the claims' own objects alone stand for them
//     (MachinesAPI.claimObjects.only), nor from 0.13.0, which reads no list
//     (MachinesAPI.claimObjects.readsAppsList).
let OnSubstrate = {

	let S = MA.substrate
	let Selector = [for K, V in MA.workerSelector {"\(K)=\(V)"}]
	let Set = {
		env: [
			{name: "MACHINES_API_SUBSTRATE_ADDRESS", value: S.address},
			{name: "MACHINES_API_SUBSTRATE_CA_FILE", value: S.ca},
			{name: "MACHINES_API_SUBSTRATE_TOKEN_FILE", value: S.token},
			{name: "MACHINES_API_INIT_IMAGE", value: MA.initImage},
			{name: "MACHINES_API_REGISTRIES", value: strings.Join(MA.registries, ",")},
			{name: "MACHINES_API_REGISTRY_CA_FILE", value: MA.registryCAFile},
			{name: "MACHINES_API_WORKER_SELECTOR", value: strings.Join(list.SortStrings(Selector), ",")},
			if MA.claimObjects.readsAppsList && !MA.claimObjects.only {
				{name: "MACHINES_API_APPS", value: strings.Join(MA.apps, ",")}
			},
		]
		mounts: [
			{name: "api", mountPath: S.dir, readOnly: true},
			{name: "private-ca", mountPath: MA.registryCADir, readOnly: true},
		]
		volumes: [
			{
				name: "api"
				projected: sources: [
					{serviceAccountToken: {
						audience:          Substrate.api.audience
						expirationSeconds: 600
						path:              S.tokenFile
					}},
					{clusterTrustBundle: {
						signerName: Substrate.signers.serviceDNS
						labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
						path: S.caFile
					}},
				]
			},
			{
				name: "private-ca"
				configMap: name: PrivateCA.bundle
			},
		]
	}

	// Empty unless MA.initImage != _|_; Set has no default to fall back to, so a
	// conflict in it fails the render.
	let On = MA.initImage != _|_
	env: [if On for X in Set.env {X}]
	mounts: [if On for X in Set.mounts {X}]
	volumes: [if On for X in Set.volumes {X}]
}

// OnWorkerLogs is the server's pointer at the worker pods' logs, for fly logs
// (MachinesAPI.workerLogs), when enabled; empty otherwise. The ring of lines
// it keeps for each app takes the server's defaults, a thousand lines and a
// MiB.
//
//   - MACHINES_API_WORKER_LOG_NAMESPACE, the pool's namespace.
//   - MACHINES_API_WORKER_LOG_SELECTOR, the pool's pods' label, for a
//     release before byPool; from it the server follows the pools
//     MACHINES_API_WORKER_SELECTOR matches.
//   - MACHINES_API_WORKER_LOG_CONTAINER, their worker container.
let OnWorkerLogs = {
	let W = MA.workerLogs
	let Set = {
		env: [
			{name: "MACHINES_API_WORKER_LOG_NAMESPACE", value: W.namespace},
			if !W.byPool {{name: "MACHINES_API_WORKER_LOG_SELECTOR", value: W.selector}},
			{name: "MACHINES_API_WORKER_LOG_CONTAINER", value: W.container},
		]
	}
	env: [if W.enabled for X in Set.env {X}]
}

// OnSecrets is the server's secrets listener and its pointer at Substrate's
// actor JWT issuer (MachinesAPI.secrets), when enabled; empty otherwise.
//
//   - MACHINES_API_SECRETS_URL, the URL the init helper calls and the egress
//     rule names, and MACHINES_API_SECRETS_LISTEN, its port in the pod.
//   - MACHINES_API_ACTOR_ISSUER and _CA_FILE, the issuer and the servicedns
//     bundle its certificate chains to, already in the volume api
//     (OnSubstrate), which needs initDigest as secrets does.
//   - MACHINES_API_ACTOR_AUDIENCE, the audience of the actor's JWT.
//   - The port secrets on the container and the Service. No route names it,
//     so the ingress gateway never reaches it.
let OnSecrets = {
	let S = MA.secrets
	let Set = {
		env: [
			{name: "MACHINES_API_SECRETS_URL", value: S.url},
			{name: "MACHINES_API_SECRETS_LISTEN", value: ":\(S.port)"},
			{name: "MACHINES_API_ACTOR_ISSUER", value: S.issuer},
			{name: "MACHINES_API_ACTOR_ISSUER_CA_FILE", value: MA.substrate.ca},
			{name: "MACHINES_API_ACTOR_AUDIENCE", value: S.audience},
		]
		containerPorts: [{name: "secrets", containerPort: S.port}]
		servicePorts: [{name: "secrets", port: S.port, targetPort: "secrets"}]
	}
	env: [if S.enabled for X in Set.env {X}]
	containerPorts: [if S.enabled for X in Set.containerPorts {X}]
	servicePorts: [if S.enabled for X in Set.servicePorts {X}]
}

// OnDataServices turns on the server's tls_passthrough rules for each app's
// data services (MachinesAPI.dataServices), when enabled, with the data
// ports, the same list each claim's namespace fences; empty otherwise.
let OnDataServices = {
	let Set = {
		env: [
			{name: "MACHINES_API_DATA_SERVICES", value: "true"},
			{name: "MACHINES_API_DATA_SERVICE_PORTS", value: strings.Join([for P in MA.dataServices.ports {"\(P)"}], ",")},
		]
	}
	env: [if MA.dataServices.enabled for X in Set.env {X}]
}

// OnKinds is the server's namespace of the AppKinds, its own, where they are
// in it (MachinesAPI.appKinds.namespaced); empty otherwise:
// MACHINES_API_KINDS_NAMESPACE, the one namespace it reads them from. While
// that has none, or the cluster serves no AppKind there, the server refuses
// every call that needs a kind.
let OnKinds = {
	env: [if MA.appKinds.namespaced {name: "MACHINES_API_KINDS_NAMESPACE", value: NS}]
}

// OnCredentials is the server's credential provider (MachinesAPI.credentials),
// when enabled; empty otherwise.
//
//   - MACHINES_API_CREDENTIALS_NAMESPACE, this namespace, where the kinds'
//     credentials' Secrets are, and MACHINES_API_CREDENTIALS_LISTEN, the
//     provider's port, credentials on the container.
//   - MACHINES_API_CREDENTIALS_CREDENTIAL_FILE, the server's serving
//     certificate from Substrate's servicedns signer, for the names of the
//     Services that select the pod, the provider's among them, which the
//     gateway trusts for every provider; and _CLIENT_CA_FILE, the pod
//     identity signer's live bundle, which the gateway's certificate
//     chains to. Both in the volume credentials, a JSON patch of the
//     Deployment, since the Kubernetes schema the CUE is checked against has
//     no podCertificate projection. The kubelet rotates the certificate in
//     place and the server reads both again.
//   - MACHINES_API_CREDENTIALS_GATEWAY_ID, the gateway's pod identity, the
//     provider's one caller. The server's check of it is the only gate
//     against an actor: the port's DENY admits the gateway's mesh identity,
//     which an actor's request to the port through the gateway carries.
//   - MACHINES_API_CREDENTIAL_SETTLE, how long a policy holds one version
//     before a credential is given for it, longer than the gateway may act
//     on a policy it read (MachinesAPI.credentials.settleSeconds).
let OnCredentials = {
	let C = MA.credentials
	let Set = {
		env: [
			{name: "MACHINES_API_CREDENTIALS_NAMESPACE", value: NS},
			{name: "MACHINES_API_CREDENTIALS_LISTEN", value: ":\(C.port)"},
			{name: "MACHINES_API_CREDENTIALS_CREDENTIAL_FILE", value: "\(C.dir)/\(C.credentialFile)"},
			{name: "MACHINES_API_CREDENTIALS_CLIENT_CA_FILE", value: "\(C.dir)/\(C.clientCAFile)"},
			{name: "MACHINES_API_CREDENTIALS_GATEWAY_ID", value: C.gatewayID},
			{name: "MACHINES_API_CREDENTIAL_SETTLE", value: "\(C.settleSeconds)s"},
		]
		containerPorts: [{name: "credentials", containerPort: C.port}]
		mounts: [{name: "credentials", mountPath: C.dir, readOnly: true}]
		patches: [{
			target: {
				group:     "apps"
				kind:      "Deployment"
				name:      Name
				namespace: NS
			}
			patch: yaml.Marshal([{
				op:   "add"
				path: "/spec/template/spec/volumes/-"
				value: {
					name: "credentials"
					projected: sources: [
						{podCertificate: {
							signerName:           Substrate.signers.serviceDNS
							keyType:              "ECDSAP256"
							credentialBundlePath: C.credentialFile
						}},
						{clusterTrustBundle: {
							signerName: Substrate.signers.podIdentity
							labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
							path: C.clientCAFile
						}},
					]
				}
			}])
		}]
	}
	let On = C.enabled
	env: [if On for X in Set.env {X}]
	containerPorts: [if On for X in Set.containerPorts {X}]
	mounts: [if On for X in Set.mounts {X}]
	patches: [if On for X in Set.patches {X}]
}

// OnRegistryFront is the server's pointer at the claims' robot Secrets
// (MachinesAPI.registryFront), when enabled; empty otherwise.
//
//   - MACHINES_API_ROBOT_NAMESPACE, the server's own namespace, where the
//     Secrets are, and MACHINES_API_ROBOT_SECRET, their name with {app} for
//     the claim. Set, the server fronts the registry on its /v2/ paths.
//   - MACHINES_API_HOST, the registry host flyctl names, the server's own,
//     unless the request path has set it already.
//
// The route needs nothing more for a large layer. On marina the ingress
// gateway's route to the server, as istiod renders this HTTPRoute, has its
// timeout off (0s) and the listener's stream idle timeout off (0s), and
// nothing buffers a request body, so a layer streams through as long as it
// takes; the default retry policy buffers a body only while a retry could
// still be made, and gives the retry up, not the request, past its buffer.
// Quay's own route is the same, which a docker push to Quay already
// crosses. The server streams each body to Quay without holding it.
let OnRegistryFront = {
	let F = MA.registryFront
	let Set = {
		env: [
			{name: "MACHINES_API_ROBOT_NAMESPACE", value: NS},
			{name: "MACHINES_API_ROBOT_SECRET", value: F.secretPattern},
			if !MA.requestPath {{name: "MACHINES_API_HOST", value: MA.host}},
		]
	}
	env: [if F.enabled for X in Set.env {X}]
}

// OnRequestPath is what the server needs on each app's request path
// (MachinesAPI.requestPath, MachinesAPI.router); empty otherwise.
//
//   - The volume router: the server's pod certificate from Substrate's pod
//     identity signer, whose SPIFFE ID (MachinesAPI.spiffeID) the substrate
//     component puts on the router's allowed list, as a credential bundle,
//     and the servicedns signer's live trust bundle, which the router's
//     certificate chains to, as the router's README sets a client in the
//     cluster up (cmd/atenet/internal/router, "Common setups"). The kubelet
//     rotates the certificate in place and the server reads it again. The
//     volume is a JSON patch of the Deployment, since the Kubernetes schema
//     the CUE is checked against has no podCertificate projection.
//   - MACHINES_API_ROUTER_ADDRESS, _CA_FILE and _CREDENTIAL_FILE, the
//     router.
//   - MACHINES_API_HOST, the server's own host, whose requests stay the
//     API's although it is one label under the app domain.
//
// The idle window and the wake timeout keep the server's defaults, five
// minutes and two.
let OnRequestPath = {

	let R = MA.router
	let Set = {
		env: [
			{name: "MACHINES_API_ROUTER_ADDRESS", value: R.address},
			{name: "MACHINES_API_ROUTER_CA_FILE", value: R.ca},
			{name: "MACHINES_API_ROUTER_CREDENTIAL_FILE", value: R.credential},
			{name: "MACHINES_API_HOST", value: MA.host},
		]
		mounts: [{name: "router", mountPath: R.dir, readOnly: true}]
		patches: [{
			target: {
				group:     "apps"
				kind:      "Deployment"
				name:      Name
				namespace: NS
			}
			patch: yaml.Marshal([{
				op:   "add"
				path: "/spec/template/spec/volumes/-"
				value: {
					name: "router"
					projected: sources: [
						{podCertificate: {
							signerName:           Substrate.signers.podIdentity
							keyType:              "ECDSAP256"
							credentialBundlePath: R.credentialFile
						}},
						{clusterTrustBundle: {
							signerName: Substrate.signers.serviceDNS
							labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
							path: R.caFile
						}},
					]
				}
			}])
		}]
	}

	// Empty unless MA.requestPath; Set has no default to fall back to, so a
	// conflict in it fails the render.
	let On = MA.requestPath
	env: [if On for X in Set.env {X}]
	mounts: [if On for X in Set.mounts {X}]
	patches: [if On for X in Set.patches {X}]
}

// #MachinesAPISetsPolicy is the admission policy over the server's writes of
// Services and AuthorizationPolicies (MachinesAPI.sets), the only kinds its
// sets grant reaches. Each write the server makes must be one of two shapes,
// in its own namespace:
//
//   - a Service <servicePrefix><root>: the app plane's Service again, type
//     ClusterIP, the server's pods' selector, the one app plane port to the
//     port named apps, the waypoint's label and the root's, and owned by one
//     record, the root's, with no blockOwnerDeletion;
//   - an AuthorizationPolicy <policyPrefix><member> on the waypoint alone,
//     ALLOW, labelled with the member and a root, owned by one record, the
//     member's, whose every rule has one source and is either the actor
//     rule, the egress gateway's identity alone to the hosts of the root's
//     Service with the actor header required, or a member's rule, the
//     member's own sign-in proxy with a realm token to the member's own
//     host, for the root's role groups alone: a when on the groups claim
//     with values only, each a role group of the root's project, or, with
//     the creator client on, of its project (creatorProject), and no
//     notValues anywhere.
//
// The actor rule's hosts, setHosts, come from the policy's own root label,
// which the server writes and nothing here checks against a record: an
// admission policy cannot read one. So this policy bounds the shape of the
// waypoint's admission, the egress gateway's identity to some set's name
// with the actor header, and no more; the real check of who may reach a
// root is the server's own, of the actor JWT against the live set, on the
// app plane (sets.go in machines-api, serveSet).
//
// With servingMembers, the release whose members of a kind with sets.serves
// answer their root's other members (MachinesAPI.setApps, 0.35.0), a
// Service may also be <servicePrefix><member> for such a member, named
// <root>-<suffix>: labelled appLabel with its own name and rootLabel with
// its root's, and owned by the member's record alone. A member's actor rule
// may then name the hosts of its root's Service and of every serving
// member's, each <servicePrefix><root>-<suffix>. The policy cannot read a
// record either, so it admits any such name under the policy's root; the
// server checks that the name is a live serving member of that root, and
// never the sender itself, at each request (setTarget, serveSet).
//
// A delete reaches those names alone. The objects are read as the API server
// gives them, after defaulting.
#MachinesAPISetsPolicy: {
	namespace: string
	server:    string
	waypoint: {group: string, kind: string, name: string}
	appsPort: int
	selector: [string]: string
	egressPrincipal: string
	signinPrincipal: string
	issuer:          string
	appDomain:       string
	dnsDomain:       string
	group:           string
	groupsClaim:     string
	// creatorProject is the creator client's project
	// (MachinesAPI.creatorClient.project), where it is on: a member of a
	// root the client made gets that project's role groups in place of the
	// root's own, which name no person. The policy cannot read the root's
	// record, so it admits that one project's groups for any member, and no
	// other project's; the server writes them only for a client's root.
	creatorProject: string | *""
	servingMembers: bool | *false
	sets: {
		servicePrefix: string
		policyPrefix:  string
		rootLabel:     string
		appLabel:      string
		memberLabel:   string
		header:        string
		roleGroup:     string
		...
	}

	let S = sets
	let SP = S.servicePrefix
	let PP = S.policyPrefix
	let Q = json.Marshal
	let Sentence = "'The Machines service may write in \(namespace) only a Service \(SP)<root> for a set\\'s root and an AuthorizationPolicy \(PP)<member> for a member, each in its one shape, and '"

	spec: {
		failurePolicy: "Fail"
		matchConditions: [{
			name:       "machines-api"
			expression: "request.userInfo.username == 'system:serviceaccount:\(namespace):\(server)'"
		}]
		matchConstraints: resourceRules: [
			{
				apiGroups: [""]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: ["services"]
			},
			{
				apiGroups: ["security.istio.io"]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: ["authorizationpolicies"]
			},
		]
		variables: [
			{name: "svc", expression: "request.resource.resource == 'services'"},
			{name: "write", expression: "request.operation != 'DELETE'"},
			{name: "obj", expression: "request.operation == 'DELETE' ? oldObject : object"},
			{name: "name", expression: "variables.obj.metadata.name"},
			{name: "labels", expression: "variables.obj.metadata.?labels.orValue({})"},
			{name: "owners", expression: "variables.obj.metadata.?ownerReferences.orValue([])"},
			// root is a Service's root and member a policy's member, from the
			// name, empty when the name is not of that shape.
			{name: "root", expression: "variables.svc && variables.name.startsWith('\(SP)') ? variables.name.substring(\(len(SP))) : ''"},
			{name: "member", expression: "!variables.svc && variables.name.startsWith('\(PP)') ? variables.name.substring(\(len(PP))) : ''"},
			{name: "setRoot", expression: "variables.labels[?'\(S.rootLabel)'].orValue('')"},
			{name: "owner", expression: "variables.svc ? variables.root : variables.member"},
			{name: "setHosts", expression: "['\(SP)' + variables.setRoot + '.\(namespace).svc.\(dnsDomain)', '\(SP)' + variables.setRoot + '.\(namespace).svc.\(dnsDomain):\(appsPort)']"},
			// With servingMembers: setApp is a serving member's Service's
			// own name, from its label; served is whether a Service is a
			// set's, the root's, labelled with the root alone, or a serving
			// member's, labelled with its own name, <root>-<suffix>; and
			// setHostTail matches what follows <servicePrefix><root> in a
			// host the actor rule may name beside setHosts, a serving
			// member's Service's under the root, on its own or with the app
			// plane's port: an optional -<suffix> of a DNS label's
			// characters, and the Service's domain. The root is compared as
			// a prefix, never put into a pattern, so no character of it is
			// read as a regular expression. This bounds the shape alone. The
			// server's own check is the gate against another root's host, or
			// a member that does not serve: at each request it resolves the
			// name to a live serving member of a live root, and the sender to
			// a live member of that same root (setTarget, currentMember,
			// sets.go in machines-api).
			if servingMembers {
				{name: "setApp", expression: "variables.labels[?'\(S.appLabel)'].orValue('')"}
			},
			if servingMembers {
				{name: "served", expression: "(variables.setApp == '' && variables.setRoot == variables.root) || (variables.setApp == variables.root && variables.setRoot != '' && variables.root.startsWith(variables.setRoot + '-') && size(variables.root) > size(variables.setRoot) + 1)"}
			},
			if servingMembers {
				{name: "setHostTail", expression: "'^(-[a-z0-9]([-a-z0-9]*[a-z0-9])?)?[.]\(strings.Replace(namespace, ".", "[.]", -1))[.]svc[.]\(strings.Replace(dnsDomain, ".", "[.]", -1))(:\(appsPort))?$'"}
			},
			{name: "memberHosts", expression: "[variables.member + '.\(appDomain)', variables.member + '.\(appDomain):443']"},
			{name: "signin", expression: "'\(signinPrincipal)' + variables.member"},
			// rootGroups is the prefix of the root's project's role groups,
			// the one kind of group a member's sign-in rule may name.
			{name: "rootGroups", expression: "\(Q(strings.Split(S.roleGroup, "{app}")[0])) + variables.setRoot + \(Q(strings.Split(S.roleGroup, "{app}")[1]))"},
			// creatorGroups is the prefix of the creator client's project's
			// role groups, or rootGroups again where the client is off.
			{name: "creatorGroups", expression: [
				if creatorProject != "" {Q(strings.Replace(S.roleGroup, "{app}", creatorProject, 1))},
				"variables.rootGroups",
			][0]},
			{name: "what", expression: "request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + request.namespace + '/' + variables.name"},
		]
		validations: [
			{
				expression:        "request.namespace == '\(namespace)' && (variables.svc ? variables.root != '' : variables.member != '')"
				message:           "The Machines service may write only a Service \(SP)<root> and an AuthorizationPolicy \(PP)<member> in \(namespace)."
				messageExpression: "\(Sentence) + 'may not ' + variables.what + '.'"
				reason:            "Forbidden"
			},
			{
				expression:        "!variables.write || (size(variables.owners) == 1 && variables.owners[0].apiVersion.startsWith('\(group)/') && variables.owners[0].name == variables.owner && !variables.owners[0].?blockOwnerDeletion.orValue(false) && !variables.owners[0].?controller.orValue(false))"
				message:           "The Machines service may write a set's Service or policy only owned by the one record it is for, with no blockOwnerDeletion."
				messageExpression: "\(Sentence) + variables.name + ' is not owned by the record ' + variables.owner + ' alone, or blocks its deletion.'"
				reason:            "Forbidden"
			},
			{
				expression:        "!variables.write || !variables.svc || (\([if servingMembers {"variables.served"}, "variables.setRoot == variables.root"][0]) && variables.labels[?'istio.io/use-waypoint'].orValue('') == '\(waypoint.name)' && variables.obj.spec.?type.orValue('ClusterIP') == 'ClusterIP' && variables.obj.spec.?selector.orValue({}) == \(Q(selector)) && !has(variables.obj.spec.externalIPs) && !has(variables.obj.spec.externalName) && !has(variables.obj.spec.loadBalancerIP) && !has(variables.obj.spec.loadBalancerSourceRanges) && size(variables.obj.spec.?ports.orValue([])) == 1 && variables.obj.spec.ports[0].port == \(appsPort) && variables.obj.spec.ports[0].?targetPort.orValue('') == 'apps' && variables.obj.spec.ports[0].?protocol.orValue('TCP') == 'TCP' && !has(variables.obj.spec.ports[0].nodePort))"
				message:           "A set's Service must be the app plane's Service again: ClusterIP, the server's pods, port \(appsPort) to apps, on the waypoint and labelled with its root."
				messageExpression: "\(Sentence) + 'the Service ' + variables.name + ' is not the app plane\\'s Service again: ClusterIP, the server\\'s pods, port \(appsPort) to apps, on the waypoint \(waypoint.name) and labelled \(S.rootLabel)=' + variables.root + '.'"
				reason:            "Forbidden"
			},
			{
				expression:        "!variables.write || variables.svc || (variables.labels[?'\(S.memberLabel)'].orValue('') == variables.member && variables.setRoot != '' && variables.obj.spec.all(k, k in ['targetRefs', 'action', 'rules']) && variables.obj.spec.?action.orValue('ALLOW') == 'ALLOW' && variables.obj.spec.?targetRefs.orValue([]) == [\(Q(waypoint))])"
				message:           "A member's policy must be an ALLOW on the waypoint alone, labelled with its member and its root."
				messageExpression: "\(Sentence) + 'the AuthorizationPolicy ' + variables.name + ' is not an ALLOW on the waypoint \(waypoint.name) alone, labelled \(S.memberLabel)=' + variables.member + ' and with a root.'"
				reason:            "Forbidden"
			},
			{
				expression: strings.Join([
					"!variables.write || variables.svc || variables.obj.spec.?rules.orValue([]).all(r,",
					"r.all(k, k in ['from', 'to', 'when']) && size(r.?from.orValue([])) == 1 && size(r.?to.orValue([])) > 0",
					"&& r.from[0].all(k, k == 'source') && r.to.all(t, t.all(k, k == 'operation'))",
					"&& ((r.from[0].source == {'principals': ['\(egressPrincipal)']}",
					"&& r.to.all(t, t.operation.all(k, k == 'hosts') && size(t.operation.?hosts.orValue([])) > 0 && t.operation.hosts.all(h, h in variables.setHosts\([if servingMembers {" || (variables.setRoot != '' && h.startsWith('\(SP)' + variables.setRoot) && h.substring(size('\(SP)' + variables.setRoot)).matches(variables.setHostTail))"}, ""][0])))",
					"&& r.?when.orValue([]).exists(w, w.key == 'request.headers[\(S.header)]' && size(w.?values.orValue([])) > 0))",
					"|| (r.from[0].source == {'principals': [variables.signin], 'requestPrincipals': ['\(issuer)/*']}",
					"&& r.to.all(t, t.operation.all(k, k in ['hosts', 'methods', 'notMethods']) && size(t.operation.?hosts.orValue([])) > 0 && t.operation.hosts.all(h, h in variables.memberHosts))",
					"&& r.?when.orValue([]).all(w, w.all(k, k in ['key', 'values']))",
					"&& r.?when.orValue([]).exists(w, w.key == 'request.auth.claims[\(groupsClaim)]' && size(w.?values.orValue([])) > 0 && w.values.all(v, v.startsWith(variables.rootGroups) || v.startsWith(variables.creatorGroups)))",
					"&& r.when.all(w, w.key != 'request.auth.claims[\(groupsClaim)]' || w.?values.orValue([]).all(v, v.startsWith(variables.rootGroups) || v.startsWith(variables.creatorGroups))))))",
				], " ")
				message:           "A member's policy may hold only the actor rule, the egress gateway to its root's Service with the actor header, and the member's own sign-in rules to its own host for the root's role groups alone."
				messageExpression: "\(Sentence) + 'a rule of the AuthorizationPolicy ' + variables.name + ' is neither the egress gateway to the hosts of \(SP)' + variables.setRoot + ' with the \(S.header) header, nor the sign-in proxy of ' + variables.member + ' with a realm token to its own host for the role groups of ' + variables.setRoot + ' alone.'"
				reason:            "Forbidden"
			},
		]
	}
}
