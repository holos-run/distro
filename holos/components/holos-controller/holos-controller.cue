package holos

import (
	"encoding/json"
	"encoding/yaml"
)

// holos-controller, the platform controller, reconciles the realm's groups, group memberships, users and
// clients from keycloak.holos.run resources, against an Instance naming a
// realm that already exists (the keycloak-realm component's import), and
// Quay's organizations and repositories from quay.holos.run resources (the
// quay component's). It reads security.holos.run ReferenceGrants, which
// authorize a reference from one namespace to an Instance or Group in
// another.
//
// The source of truth is holos-run/controller at tag v<version>
// (Cluster.pins.holosController); releases before 0.23.0 were tagged
// holos-controller-v<version>. Its CRD base,
// config/crd/holos-controller/bases, and its deploy base,
// config/deploy/holos-controller without its kustomization.yaml files, are
// vendored unmodified in vendor/<version>/ for each version a cluster pins.
// 0.24.1's:
//
//	crd/keycloak.holos.run_clients.yaml               sha256:bcc80506b2c9ecca973916a706ce01dfea0f207b6498bfe6d12c6b709f53aed7
//	crd/keycloak.holos.run_groupmemberships.yaml      sha256:2a1725b9a08e542beb75eec96e403680d674aedd0fe348ff6bac1ed1b7b0c13f
//	crd/keycloak.holos.run_groups.yaml                sha256:4df701a4423361ce8da9afa2be7f9f2eb95fb208e518e197dc2facf677e175e9
//	crd/keycloak.holos.run_instances.yaml             sha256:696f0a74194b1298725249a5ebba8e83d83be11702ab8041db24f4458c7898cf
//	crd/keycloak.holos.run_users.yaml                 sha256:0f66f4247e766e60352a0e37ccd8946b8bc9474b0c251378a0c15e6a397e380a
//	crd/quay.holos.run_organizations.yaml             sha256:938f05859a746d4e2dc1c30d0038acec369e090aa35bd24d02b29fd1fc78b718
//	crd/quay.holos.run_repositories.yaml              sha256:e0a3a979941fa72d5efa3592a269fed05242a19b4f01979f344d66202bf1736d
//	crd/security.holos.run_referencegrants.yaml       sha256:af667a412674a21ce2e2a683ea744977c0ea1e9858ecffbcdd0b211b359c8805
//	deploy/manager.yaml                               sha256:61cf7aa76b3ba6c19969ee147bdcf8acdcf29e9016c691b799e12f4ab80ba590
//	deploy/metrics_service.yaml                       sha256:4f3d5cfea1c79f680a0b47603c718d4d23bd4128d67068f2e95791987d02e3c0
//	deploy/rbac/groupmembership_editor_role.yaml      sha256:22cd446d829855888d7ef5282a69e0023aa366a8ccd0d5baf61021fee59ee9da
//	deploy/rbac/groupmembership_viewer_role.yaml      sha256:b29f0f94e74f5f370027304b3660b17bf6e6ca5b0569416f37d4d08c8413edde
//	deploy/rbac/leader_election_role_binding.yaml     sha256:5ae02945ea08e3f6db336814de02122f97d3d3d32db1220e76c4e4e3fb86a597
//	deploy/rbac/leader_election_role.yaml             sha256:a84ab79997e6c6c4ee1f17ca62c70b6e11cdd11b00f25568c2e54837cb0a1e57
//	deploy/rbac/metrics_reader_role.yaml              sha256:843f412251790c1a346b49300b5e4a9620f178036656b5d5c81c3025dae64f41
//	deploy/rbac/role_binding.yaml                     sha256:a452256b8eca3573bc013bd17632df6e98dfd76589efb521807ae73c95711bad
//	deploy/rbac/role.yaml                             sha256:c9853ff93ce4987ebf59db90988a6065912055b1e8cc2cadd6a1348dc55a095e
//	deploy/rbac/service_account.yaml                  sha256:c689a096d5b87f1232b2a4a5e40c44e085570a1ba2b0c9a606cb6ef4751a1300
//
// 0.24.2's are 0.24.1's but for one file, whose Group custodians description
// adds the Keycloak FGAP v2 and manage-realm requirement:
//
//	crd/keycloak.holos.run_groups.yaml                sha256:4baa20e6d6ec6a2c62a8360e3ca19fe3a5b4b0686d3a51a4fea30fca32d7f737
//
// 0.25.0's are 0.24.2's but for two files: the manager's ClusterRole gains
// substrate.holos.run's Atespace, and the new CRD, which only a release from
// 0.25.0 vendors (PlatformController.atespaces):
//
//	crd/substrate.holos.run_atespaces.yaml            sha256:afeb043124eaace19d132bafa838f90e685bfe36f6b3ab16ad8f5585ec6abf86
//	deploy/rbac/role.yaml                             sha256:bd76d71736f4a029f99e863b091970294e882a7374e7c8a2f0787f133e0254a1
//
// 0.26.0's are 0.25.0's but for one file: the Client gains standardFlow,
// deviceAuthorizationGrant, accessTokenLifespan, fullScopeAllowed and
// ownAudience, which machines-api's login client sets (MachinesAPI.login):
// with ownAudience the client's audience mapper puts its own ID in aud, which
// is the provider's login audience (#Platform.login, providers/apps), so no
// other client emits it:
//
//	crd/keycloak.holos.run_clients.yaml               sha256:d625527ac991eaccfeb41037b8fef9d84b4312fb04e2940725a46761ba97af5f
//
// 0.27.0's are 0.26.0's but for three files, whose status.created
// descriptions say a Keycloak client, group or user the resource creates
// carries the attribute holos.run/owner-uid, which keeps the record of the
// create through a lost status write:
//
//	crd/keycloak.holos.run_clients.yaml               sha256:3669f1ea67607db7b6ed93943ebd843ad50b170aa586be3725264d541c799a8d
//	crd/keycloak.holos.run_groups.yaml                sha256:cdb2f63f4dbc768e4a50eb4cdc0859f8691add5f752580f3ea508ad973482e48
//	crd/keycloak.holos.run_users.yaml                 sha256:1aac6903abfd98b1018c6c8164d4912fea52de8c7c1f83704dd5488e48b00c95
//
// 0.28.0's are 0.27.0's but for one file: the Atespace gains spec.adopt, and
// an existing atespace the resource did not record is a Conflict without it
// (PlatformController.atespaces.adopt):
//
//	crd/substrate.holos.run_atespaces.yaml            sha256:1585040f84ec02f13f999044af994a74492ccf782fe8e5420178ae8a8659266a
//
// 0.29.0's are 0.28.0's but for six files: the Client gains serviceAccounts,
// audiences and userAttributeClaims, the GroupMembership gains
// spec.serviceAccountMembers and status.managedServiceAccountMembers, the
// manager's ClusterRole gains GroupAttribute, and the new kind
// keycloak.holos.run's GroupAttribute brings its CRD and its editor and
// viewer roles, which only a release from 0.29.0 vendors
// (PlatformController.groupAttributes):
//
//	crd/keycloak.holos.run_clients.yaml               sha256:615feb4457415e017eb073f8664ae8da8ec82f8891ddd5eef9117a24195889bd
//	crd/keycloak.holos.run_groupattributes.yaml       sha256:ee3da80ff138591e33a45af1811fee6daa275452ca1b6ac05a471b4ff37edf5d
//	crd/keycloak.holos.run_groupmemberships.yaml      sha256:45c775287b12853ad1a22df9cd86ffab96131b3a5ae787d3013988b0cebf2286
//	deploy/rbac/groupattribute_editor_role.yaml       sha256:2b941726ed5d2ed44752b35f939182c2652ab9b4c976e3912cbb7f60d8ffa95b
//	deploy/rbac/groupattribute_viewer_role.yaml       sha256:bd206530abf2efa18cae8e4a99ae424f44c176d34011682fcdb42e15f051d487
//	deploy/rbac/role.yaml                             sha256:d54caefa79be2c5d2be3bb988dac19e1a05ea910652bc0684a3cb6f74ff36c33
//
// 0.30.0's are 0.29.0's but for two files, whose descriptions change: the
// Group's custodians and clientRoles say what a custodian may reach and what
// Keycloak may refuse, and the User's names say a user whose names Keycloak
// refuses at create is created without them (NamesRejected):
//
//	crd/keycloak.holos.run_groups.yaml                sha256:04c83e14217abdaba9add9c8a52f13119bc7aca90d863a79df05d69bd1867e99
//	crd/keycloak.holos.run_users.yaml                 sha256:d3bf91b843e16e87f70a4263e00484dc39118e29eaf57c084aac589f5b3f829e
//
// 0.30.1's are 0.30.0's but for two files, whose descriptions change: the
// Client's clientId and clientRoles and the Group's clientRoles name their
// example client https://quay.example.com:
//
//	crd/keycloak.holos.run_clients.yaml               sha256:d47846f9155312fb9f40d4bde95bcb23f0b43fcb080d6eb691fa43ab3d6fa812
//	crd/keycloak.holos.run_groups.yaml                sha256:d54d8ed349aea10b747482d72a89ebd7d0e2b511b1a035681a677857d966677e
//
// 0.31.0's are 0.30.1's but for one file: the User's passwordSecretRef says a
// Secret labeled keycloak.holos.run/user-password=true applies a rotated
// password at once, not at the next resync. There is no new kind and no RBAC
// change:
//
//	crd/keycloak.holos.run_users.yaml                 sha256:87e220655b3ee0610d92b7a3c699b5b710fd75a42ac13fb97c3d6d230f0ea1d9
//
// 0.32.0's are 0.31.0's but for one file: the Organization gains spec.robots,
// several robots each with its own role, delivered as a Docker config, an
// Argo CD repo-creds Secret or a Kargo image credential, and status.robots and
// the RobotsReady condition. spec.robot is unchanged. There is no new kind and
// no RBAC change:
//
//	crd/quay.holos.run_organizations.yaml             sha256:650d3a1b0887315c5003b2dd26df92401a2afd0155d75892894c7eb7bee9c74c
//
// 0.32.1's are 0.32.0's but for the same file, whose spec.robots format
// description says an Organization delivers at most one ArgoCD and one Kargo
// Secret per namespace:
//
//	crd/quay.holos.run_organizations.yaml             sha256:baaa235110131c22c2aafd09766042705894e23e1265c3afa750b4fbb5efb2d4
//
// 0.33.4's are 0.32.1's but for one file: the Repository's webhook says the
// controller starts a webhook again that Quay stopped after three failed
// deliveries, which Promotion.kargo.receiver counts on. There is no new kind
// and no RBAC change:
//
//	crd/quay.holos.run_repositories.yaml              sha256:d0d567d2148efbc019fffa26ca6dbf69abf08a87631c43cdc5a0f98498ba1eca
//
// 0.33.5's are 0.33.4's but for one file: the GroupMembership's deletionPolicy
// says a membership deleted after the ReferenceGrant for its Instance is
// released without a cleanup, so one made by hand in a console project's
// namespace does not hold the project's delete. There is no new kind and no
// RBAC change:
//
//	crd/keycloak.holos.run_groupmemberships.yaml      sha256:10341d4bd96fbb2c62f4625b66b2d5deeacca57095ffd98b6249cd2f8bba3351
//
// All eight CRDs, quay.holos.run's too: the manager starts a controller for
// every kind it serves and needs each kind's CRD to start. From 0.25.0 the
// ninth, Atespace's, on every cluster, though the manager starts its
// controller only where the pin gate turns it on. From 0.29.0 the tenth,
// GroupAttribute's, whose controller the manager always starts. The manager
// registers no admission webhook. Its own resources, the Instance and the
// rest, are the keycloak-realm and quay components', after this one, so
// their CRDs are established before Argo CD applies them.
//
// The manager reads its Keycloak credential from Secret
// seabank-controller-keycloak-creds in its own namespace, by
// POD_NAMESPACE, which keycloak-realm writes; until it exists, each resource
// reports CredentialsNotFound and is retried. Its Quay credential is
// seabank-controller-quay-creds, there too, which the quay component
// copies from the platform secret cmd/quay-bootstrap writes; until then each
// Organization and Repository is retried the same way. PlatformController
// (components/keycloak.cue) holds the version, the image and the names.
//
// The names are the distribution's, not the release's (Brand): the vendored
// files name the namespace holos-controller and their objects
// holos-controller-<suffix>, and the files stay as released, so the
// namespace below and the Rename patches give the namespace and every
// object PlatformController.name in their place, <slug>-controller and
// <slug>-controller-<suffix>. Kustomize follows a name a patch changes into
// every reference to it, the Deployment's serviceAccountName and the
// bindings' roleRef and subjects among them. The manager finds its
// namespace by POD_NAMESPACE, and hardcodes none of these names.

let Vendor = "vendor/\(PlatformController.version)"
let NS = PlatformController.namespace
let Name = PlatformController.name

// Upstream is the release's name for the manager, in the vendored files.
let Upstream = "holos-controller"

// Renamed are the vendored objects by kind, each named Upstream and a suffix,
// which the Rename patches give Name and the same suffix.
let Renamed = {
	ServiceAccount: ["-manager"]
	Deployment: ["-manager"]
	Service: ["-manager-metrics-service"]
	Role: ["-leader-election-role"]
	RoleBinding: ["-leader-election-rolebinding"]
	ClusterRole: ["-manager-role", "-metrics-reader"]
	ClusterRoleBinding: ["-manager-rolebinding"]
}

// CAMount is where the manager mounts the private root (patches, below).
let CAMount = "/etc/ssl/private-ca"

holos: spec: tasks: (#FileTasks & {
	files: [
		for F in [
			"keycloak.holos.run_clients",
			if PlatformController.groupAttributes.released {"keycloak.holos.run_groupattributes"},
			"keycloak.holos.run_groupmemberships",
			"keycloak.holos.run_groups",
			"keycloak.holos.run_instances",
			"keycloak.holos.run_users",
			"quay.holos.run_organizations",
			"quay.holos.run_repositories",
			"security.holos.run_referencegrants",
			if PlatformController.atespaces.released {"substrate.holos.run_atespaces"},
		] {"\(Vendor)/crd/\(F).yaml"},
		for F in [
			"rbac/service_account",
			"rbac/role",
			"rbac/role_binding",
			"rbac/groupmembership_editor_role",
			"rbac/groupmembership_viewer_role",
			if PlatformController.groupAttributes.released {"rbac/groupattribute_editor_role"},
			if PlatformController.groupAttributes.released {"rbac/groupattribute_viewer_role"},
			"rbac/leader_election_role",
			"rbac/leader_election_role_binding",
			"rbac/metrics_reader_role",
			"manager",
			"metrics_service",
		] {"\(Vendor)/deploy/\(F).yaml"},
	]
	// The deploy base names no namespace for the Deployment and the Service,
	// as its kustomization.yaml sets it, so namespace does the same.
	namespace: NS

	// The manager's namespace is in the mesh, like keycloak's: it calls
	// Keycloak at its public URL, through the gateway, as any pod does.
	resources: Namespace: (NS): metadata: labels: Istio.ambient

	patches: [
		// Argo CD does not prune the CRDs: deleting one deletes every
		// resource of its kind, and the controller's finalizers would then
		// delete the groups and clients they own in Keycloak.
		{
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
		},
		// The release's image, in place of the deploy base's development
		// default, controller:dev, which its kustomization's images
		// transformer would set. Pinned by digest, so pulled only when
		// missing. The manager already runs restricted: non-root, no
		// privilege escalation, all capabilities dropped, a read-only root.
		//
		// The private root, for the manager's calls to Quay at its public
		// URL, through the gateway, whose certificate the private CA issues.
		// The root is minted in the cluster and is not in git (Q52), so no
		// Organization or Repository carries it in caBundle. Instead, as
		// argocd-server does, the manager mounts trust-manager's private-ca
		// ConfigMap and adds it to Go's system trust: with SSL_CERT_DIR set,
		// Go reads every file in each directory listed, after the image's
		// bundle file, /etc/ssl/certs/ca-certificates.crt in distroless. A
		// resource with an empty caBundle uses the default transport, so the
		// system pool. Go reads the pool once, at start, so a new root needs
		// a restart of the manager. Not optional, unlike Argo CD's:
		// trust-manager comes earlier in the registry. The Instance's
		// caBundle, which keycloak-realm's Job writes, is left as it is.
		{
			target: {kind: "Deployment", name: "\(Upstream)-manager"}
			patch: yaml.Marshal({
				apiVersion: "apps/v1"
				kind:       "Deployment"
				metadata: {
					name:      "\(Upstream)-manager"
					namespace: NS
				}
				spec: template: spec: {
					containers: [{
						name:            "manager"
						image:           PlatformController.image
						imagePullPolicy: "IfNotPresent"
						env: [{name: "SSL_CERT_DIR", value: "/etc/ssl/certs:\(CAMount)"}]
						volumeMounts: [{name: "private-ca", mountPath: CAMount, readOnly: true}]
					}]
					volumes: [{name: "private-ca", configMap: name: PrivateCA.bundle}]
				}
			})
		},
		// The Atespace reconciler, where the pin gate is on
		// (PlatformController.atespaces): it serves Substrate's namespace
		// alone, calls the API at its Service as the ate-client ksa, by a
		// token from the TokenRequest API that the substrate component's
		// Role allows, and trusts the live signer's bundle, projected as the
		// atespace Job projects it (#AteAPIJob), at the path the flag
		// names. The kubelet refreshes the bundle and the manager reads it
		// on every connection. The bundle is optional: the platform
		// controller syncs before substrate, whose podcertificate controller
		// writes the bundle, so on a new cluster a required bundle would hold
		// the pod in ContainerCreating and the root at the controller for
		// good. Until the bundle exists the reconciler's dial fails and it
		// retries. args replaces the deploy base's list, so it repeats the
		// base's three.
		if PlatformController.atespaces.enabled {
			let AS = PlatformController.atespaces
			target: {kind: "Deployment", name: "\(Upstream)-manager"}
			patch: yaml.Marshal({
				apiVersion: "apps/v1"
				kind:       "Deployment"
				metadata: {
					name:      "\(Upstream)-manager"
					namespace: NS
				}
				spec: template: spec: {
					containers: [{
						name: "manager"
						args: [
							"--leader-elect",
							"--health-probe-bind-address=:8081",
							"--metrics-bind-address=:8080",
							"--atespace-namespace=\(AS.namespace)",
							"--substrate-api-address=\(Substrate.api.host):\(Substrate.api.port)",
							"--substrate-api-audience=\(Substrate.api.audience)",
							"--substrate-ca-file=\(AS.dir)/ca.pem",
							"--substrate-service-account=\(AS.serviceAccount)",
						]
						volumeMounts: [{name: "substrate-api", mountPath: AS.dir, readOnly: true}]
					}]
					volumes: [{
						name: "substrate-api"
						projected: sources: [{
							clusterTrustBundle: {
								signerName: Substrate.signers.serviceDNS
								labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
								path:     "ca.pem"
								optional: true
							}
						}]
					}]
				}
			})
		},
		// Rename: each vendored object to the distribution's name, after the
		// patches above, which name the Deployment as released.
		for KIND, SUFFIXES in Renamed for SUFFIX in SUFFIXES {
			target: {kind: KIND, name: "\(Upstream)\(SUFFIX)"}
			patch: json.Marshal([{op: "replace", path: "/metadata/name", value: "\(Name)\(SUFFIX)"}])
		},
		// The release's app.kubernetes.io/name label, on every object that
		// carries it, to the distribution's name. No selector reads it: the
		// Deployment and the Service select control-plane:
		// controller-manager.
		{
			target: labelSelector: "app.kubernetes.io/name=\(Upstream)"
			patch: json.Marshal([{op: "replace", path: "/metadata/labels/app.kubernetes.io~1name", value: Name}])
		},
	]
}).tasks
