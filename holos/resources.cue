package holos

import (
	corev1 "k8s.io/api/core/v1"
	appsv1 "k8s.io/api/apps/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	batchv1 "k8s.io/api/batch/v1"

	ci "cert-manager.io/clusterissuer/v1"
	rgv1 "gateway.networking.k8s.io/referencegrant/v1beta1"
	certv1 "cert-manager.io/certificate/v1"
	issuer "cert-manager.io/issuer/v1"
	hrv1 "gateway.networking.k8s.io/httproute/v1"
	grv1 "gateway.networking.k8s.io/grpcroute/v1"
	tlsv1 "gateway.networking.k8s.io/tlsroute/v1"
	gwv1 "gateway.networking.k8s.io/gateway/v1"
	app "argoproj.io/application/v1alpha1"
	ap "argoproj.io/appproject/v1alpha1"
)

#Resources: {
	[KindName=string]: [InternalLabel=string]: {
		kind: KindName
		metadata: name: string | *InternalLabel
	}

	Application?: [_]:        app.#Application
	AppProject?: [_]:         ap.#AppProject
	Certificate?: [_]:        certv1.#Certificate
	ClusterIssuer?: [_]:      ci.#ClusterIssuer
	ClusterRole?: [_]:        rbacv1.#ClusterRole
	ClusterRoleBinding?: [_]: rbacv1.#ClusterRoleBinding
	ConfigMap?: [_]:          corev1.#ConfigMap
	CronJob?: [_]:            batchv1.#CronJob
	DaemonSet?: [_]:          appsv1.#DaemonSet
	Deployment?: [_]:         appsv1.#Deployment
	GRPCRoute?: [_]:          grv1.#GRPCRoute
	HTTPRoute?: [_]:          hrv1.#HTTPRoute
	Job?: [_]:                batchv1.#Job
	LimitRange?: [_]:         corev1.#LimitRange
	Namespace?: [_]:          corev1.#Namespace
	ResourceQuota?: [_]:      corev1.#ResourceQuota
	Role?: [_]:               rbacv1.#Role
	RoleBinding?: [_]:        rbacv1.#RoleBinding
	Issuer?: [_]:             issuer.#Issuer
	Secret?: [_]:             corev1.#Secret
	Service?: [_]:            corev1.#Service
	ServiceAccount?: [_]:     corev1.#ServiceAccount
	StatefulSet?: [_]:        appsv1.#StatefulSet
	TLSRoute?: [_]:           tlsv1.#TLSRoute

	// Cilium's CRDs have no generated CUE schema here; these entries pin
	// the API version and leave the rest to the API server's validation.
	CiliumClusterwideNetworkPolicy?: [_]: {apiVersion: "cilium.io/v2", ...}
	CiliumL2AnnouncementPolicy?: [_]: {apiVersion: "cilium.io/v2alpha1", ...}
	CiliumLoadBalancerIPPool?: [_]: {apiVersion: "cilium.io/v2", ...}
	// Namespaced, so metadata is opened, as for External Secrets' below.
	CiliumNetworkPolicy?: [_]: {apiVersion: "cilium.io/v2", metadata: {...}, ...}

	// External Secrets' generated schemas here are from 0.10, which served
	// v1beta1; 2.x serves only v1, and generators v1alpha1. These entries
	// pin the served API versions and leave the rest to the API server's
	// validation. metadata is opened too: the pattern above closes it to
	// name alone, and these kinds are namespaced, so without it a
	// #GeneratedSecret's resources fail to unify with a component's own
	// #Resources and #HelmTasks silently drops them all. Every generator
	// kind #GeneratedSecret accepts gets the same entry.
	ExternalSecret?: [_]: {apiVersion: "external-secrets.io/v1", metadata: {...}, ...}
	SecretStore?: [_]: {apiVersion: "external-secrets.io/v1", metadata: {...}, ...}
	for K in #GeneratorKinds {
		(K)?: [_]: {apiVersion: "generators.external-secrets.io/v1alpha1", metadata: {...}, ...}
	}

	// trust-manager's Bundle has no generated CUE schema here either, nor
	// approver-policy's CertificateRequestPolicy, v1alpha1, the one version
	// its v0.29.0 CRD serves (components/approver-policy). Both are
	// cluster-scoped. CertificateRequestPolicy's metadata is opened as for
	// the kinds above, since a claim's carries labels and a sync wave
	// (components/project).
	Bundle?: [_]: {apiVersion: "trust.cert-manager.io/v1alpha1", ...}
	CertificateRequestPolicy?: [_]: {apiVersion: "policy.cert-manager.io/v1alpha1", metadata: {...}, ...}

	// Nor do NetworkPolicy, CloudNativePG's Cluster or the Keycloak
	// Operator's Keycloak and KeycloakRealmImport. All are namespaced, so
	// metadata is opened as it is for External Secrets' kinds above. The
	// Keycloak kinds' version is the storage version of the 26.8.2 CRDs;
	// v2alpha1 is deprecated.
	NetworkPolicy?: [_]: {apiVersion: "networking.k8s.io/v1", metadata: {...}, ...}
	Cluster?: [_]: {apiVersion: "postgresql.cnpg.io/v1", metadata: {...}, ...}
	// CloudNativePG's DatabaseRole, a login on a Cluster, which a claim's own
	// manifests may hold (#ProjectKinds, manifests.cue).
	DatabaseRole?: [_]: {apiVersion: "postgresql.cnpg.io/v1", metadata: {...}, ...}
	// CloudNativePG's Database, a database of a Cluster beside the one its
	// initdb creates, such as Temporal's visibility store (components/temporal).
	Database?: [_]: {apiVersion: "postgresql.cnpg.io/v1", metadata: {...}, ...}
	// Its ScheduledBackup, and the Barman Cloud plugin's ObjectStore, a bucket
	// that a Cluster is backed up to (Backups, components/backups.cue).
	ScheduledBackup?: [_]: {apiVersion: "postgresql.cnpg.io/v1", metadata: {...}, ...}
	ObjectStore?: [_]: {apiVersion: "barmancloud.cnpg.io/v1", metadata: {...}, ...}
	Keycloak?: [_]: {apiVersion: "k8s.keycloak.org/v2beta1", metadata: {...}, ...}
	KeycloakRealmImport?: [_]: {apiVersion: "k8s.keycloak.org/v2beta1", metadata: {...}, ...}

	// The kinds of #ProjectKinds (manifests.cue), which a claim's own
	// manifests may hold, that have no entry elsewhere here:
	// PersistentVolumeClaim, whose core schema is here, and
	// HorizontalPodAutoscaler, whose autoscaling/v2 schema is not, so this
	// entry pins the group and leaves the version and the rest to the API
	// server. Namespaced, so metadata is opened as for the kinds above.
	PersistentVolumeClaim?: [_]: corev1.#PersistentVolumeClaim
	HorizontalPodAutoscaler?: [_]: {apiVersion: =~"^autoscaling/", metadata: {...}, ...}

	// The Machine Room agent's HolosAgent, which a claim's own manifests may
	// hold (#ProjectKinds, manifests.cue) and KRO serves where its
	// definition is (HolosAgent, components/holos-agent.cue). Namespaced.
	HolosAgent?: [_]: {apiVersion: "console.holos.run/v1alpha1", metadata: {...}, ...}

	// A project's TemporalNamespace, which a claim's own manifests may hold
	// (#ProjectKinds, manifests.cue), where the cluster has the capability
	// (Capabilities.temporal). Namespaced.
	TemporalNamespace?: [_]: {apiVersion: "capabilities.holos.run/v1alpha1", metadata: {...}, ...}

	// The platform broker's ClaimPolicy (HolosBroker.claimPolicy,
	// components/holos-broker.cue), whose CRD the holos-broker component
	// renders beside it. Namespaced.
	ClaimPolicy?: [_]: {apiVersion: "console.holos.run/v1alpha1", metadata: {...}, ...}

	// A CustomResourceDefinition the platform writes in CUE, not vendored,
	// such as the ClaimPolicy's. No generated CUE schema here. Cluster-scoped;
	// metadata is opened for its annotations.
	CustomResourceDefinition?: [_]: {apiVersion: "apiextensions.k8s.io/v1", metadata: {...}, ...}

	// An APIService, by which the API server passes an API group on to a
	// Service, such as the workloads' logs (Capabilities.controller.logs). No
	// generated CUE schema here. Cluster-scoped; metadata is opened for the
	// annotation that has cert-manager fill its caBundle.
	APIService?: [_]: {apiVersion: "apiregistration.k8s.io/v1", metadata: {...}, ...}

	// holos-controller's keycloak.holos.run and quay.holos.run kinds,
	// v1alpha1, the one version its 0.24.1 CRDs serve
	// (components/holos-controller). Namespaced too.
	Instance?: [_]: {apiVersion: "keycloak.holos.run/v1alpha1", metadata: {...}, ...}
	Group?: [_]: {apiVersion: "keycloak.holos.run/v1alpha1", metadata: {...}, ...}
	GroupMembership?: [_]: {apiVersion: "keycloak.holos.run/v1alpha1", metadata: {...}, ...}
	User?: [_]: {apiVersion: "keycloak.holos.run/v1alpha1", metadata: {...}, ...}
	Client?: [_]: {apiVersion: "keycloak.holos.run/v1alpha1", metadata: {...}, ...}
	// Its GroupAttribute, from 0.29.0, one value of an attribute on a
	// group, such as the Temporal system role of the platform's owners
	// (components/temporal). Namespaced too.
	GroupAttribute?: [_]: {apiVersion: "keycloak.holos.run/v1alpha1", metadata: {...}, ...}
	Organization?: [_]: {apiVersion: "quay.holos.run/v1alpha1", metadata: {...}, ...}

	// temporal-worker-controller's Connection, v1alpha1, the one version its
	// 1.15.0 CRD serves (components/temporal-worker-controller), which a
	// claim that opts in to Temporal renders (components/project).
	// Namespaced too.
	Connection?: [_]: {apiVersion: "temporal.io/v1alpha1", metadata: {...}, ...}
	// Its WorkerDeployment, v1alpha1, a worker it rolls out by version, such
	// as the capabilities worker (Capabilities). Namespaced too.
	WorkerDeployment?: [_]: {apiVersion: "temporal.io/v1alpha1", metadata: {...}, ...}
	Repository?: [_]: {apiVersion: "quay.holos.run/v1alpha1", metadata: {...}, ...}

	// The Prometheus Operator's Prometheus and ScrapeConfig, of the Prometheus of
	// the projects (components/prometheus-projects). Namespaced too.
	Prometheus?: [_]: {apiVersion: "monitoring.coreos.com/v1", metadata: {...}, ...}
	ScrapeConfig?: [_]: {apiVersion: "monitoring.coreos.com/v1alpha1", metadata: {...}, ...}
	// Its Alertmanager and AlertmanagerConfig, of the Alertmanager of the projects.
	Alertmanager?: [_]: {apiVersion: "monitoring.coreos.com/v1", metadata: {...}, ...}
	AlertmanagerConfig?: [_]: {apiVersion: "monitoring.coreos.com/v1alpha1", metadata: {...}, ...}
	// The Perses operator's Perses, the server of the dashboards, and its
	// PersesDashboard and PersesDatasource (components/perses). Namespaced too.
	Perses?: [_]: {apiVersion: "perses.dev/v1alpha2", metadata: {...}, ...}
	PersesDashboard?: [_]: {apiVersion: "perses.dev/v1alpha2", metadata: {...}, ...}
	PersesDatasource?: [_]: {apiVersion: "perses.dev/v1alpha2", metadata: {...}, ...}
	// The Prometheus Operator's ServiceMonitor, PodMonitor and PrometheusRule,
	// monitoring.coreos.com/v1 (components/prometheus-operator-crds), which a
	// component renders beside what it scrapes on a cluster that takes
	// kube-prometheus-stack (Monitoring). Namespaced too.
	ServiceMonitor?: [_]: {apiVersion: "monitoring.coreos.com/v1", metadata: {...}, ...}
	PodMonitor?: [_]: {apiVersion: "monitoring.coreos.com/v1", metadata: {...}, ...}
	PrometheusRule?: [_]: {apiVersion: "monitoring.coreos.com/v1", metadata: {...}, ...}

	// Its substrate.holos.run Atespace, v1alpha1, from 0.25.0
	// (PlatformController.atespaces). Namespaced too.
	Atespace?: [_]: {apiVersion: "substrate.holos.run/v1alpha1", metadata: {...}, ...}

	// Istio's AuthorizationPolicy, which ztunnel enforces at L4 for a
	// policy that selects ambient pods. Namespaced too.
	AuthorizationPolicy?: [_]: {apiVersion: "security.istio.io/v1", metadata: {...}, ...}

	// Istio's Telemetry, which turns on the request log of a Gateway, and its
	// EnvoyFilter, which puts the request's ID in an answer (RequestLog,
	// components/istio.cue). Namespaced too.
	Telemetry?: [_]: {apiVersion: "telemetry.istio.io/v1", metadata: {...}, ...}
	EnvoyFilter?: [_]: {apiVersion: "networking.istio.io/v1alpha3", metadata: {...}, ...}

	// The rest of the Substrate shim's Istio policy (components/substrate-shim):
	// the RequestAuthentication and the DestinationRule at the versions
	// Istio 1.31 stores, and the TrafficExtension, which is served only as
	// v1alpha1. Namespaced too.
	RequestAuthentication?: [_]: {apiVersion: "security.istio.io/v1", metadata: {...}, ...}
	DestinationRule?: [_]: {apiVersion: "networking.istio.io/v1", metadata: {...}, ...}
	TrafficExtension?: [_]: {apiVersion: "extensions.istio.io/v1alpha1", metadata: {...}, ...}

	// Istio's ServiceEntry, at the version Istio 1.31 stores. Namespaced too.
	ServiceEntry?: [_]: {apiVersion: "networking.istio.io/v1", metadata: {...}, ...}

	// holos-authenticator's Backend, authenticator.holos.run/v1alpha1, the
	// one version its vendored CRD serves (components/holos-authenticator).
	// Namespaced too.
	Backend?: [_]: {apiVersion: "authenticator.holos.run/v1alpha1", metadata: {...}, ...}

	// Its GroupGrant, from 0.23.0 (PlatformAuthenticator.groupGrants), which
	// each claim renders (components/project). Namespaced too.
	GroupGrant?: [_]: {apiVersion: "authenticator.holos.run/v1alpha1", metadata: {...}, ...}

	// Substrate's WorkerPool, ate.dev/v1, the one version its CRD serves
	// (components/substrate). Namespaced too.
	WorkerPool?: [_]: {apiVersion: "ate.dev/v1", metadata: {...}, ...}
	// Its SandboxConfig, cluster-scoped, the microvm class's
	// (components/substrate); gvisor-default comes from upstream's tree.
	SandboxConfig?: [_]: {apiVersion: "ate.dev/v1", metadata: {...}, ...}

	// kagent's Harness, AgentTemplate, Agent, ModelConfig, EgressPolicy and RemoteMCPServer,
	// api.kagent.dev/v1alpha3, the one version the fork's CRDs serve
	// (components/kagent-crds). Namespaced too.
	Harness?: [_]: {apiVersion: "api.kagent.dev/v1alpha3", metadata: {...}, ...}
	AgentTemplate?: [_]: {apiVersion: "api.kagent.dev/v1alpha3", metadata: {...}, ...}
	Agent?: [_]: {apiVersion: "api.kagent.dev/v1alpha3", metadata: {...}, ...}
	ModelConfig?: [_]: {apiVersion: "api.kagent.dev/v1alpha3", metadata: {...}, ...}
	EgressPolicy?: [_]: {apiVersion: "api.kagent.dev/v1alpha3", metadata: {...}, ...}
	RemoteMCPServer?: [_]: {apiVersion: "api.kagent.dev/v1alpha3", metadata: {...}, ...}

	// ToolHive's MCPServer, MCPOIDCConfig and MCPAuthzConfig,
	// toolhive.stacklok.dev/v1beta1, the storage version of its CRDs since 0.63.0
	// (components/toolhive). Namespaced too.
	MCPServer?: [_]: {apiVersion: "toolhive.stacklok.dev/v1beta1", metadata: {...}, ...}
	MCPOIDCConfig?: [_]: {apiVersion: "toolhive.stacklok.dev/v1beta1", metadata: {...}, ...}
	MCPAuthzConfig?: [_]: {apiVersion: "toolhive.stacklok.dev/v1beta1", metadata: {...}, ...}

	// ReferenceGrant is two kinds of one name: the Gateway API's, the
	// default, and holos-controller's security.holos.run one, which
	// authorizes a reference from another namespace to an Instance or a
	// Group and is chosen by its apiVersion. Resources are keyed by kind
	// alone, so both share this entry.
	ReferenceGrant?: [_]: *rgv1.#ReferenceGrant | {apiVersion: "security.holos.run/v1alpha1", metadata: {...}, ...}

	Gateway?: [_]: gwv1.#Gateway & {
		spec: gatewayClassName: string | *"istio"
	}

	// The admission policies the platform writes with no webhook, such as
	// the kro component's write guard, and their bindings, at the version
	// Kubernetes 1.30 made GA. Cluster-scoped; no generated CUE schema here.
	// metadata is opened, as for the kinds above, for a sync wave.
	ValidatingAdmissionPolicy?: [_]: {apiVersion: "admissionregistration.k8s.io/v1", metadata: {...}, ...}
	ValidatingAdmissionPolicyBinding?: [_]: {apiVersion: "admissionregistration.k8s.io/v1", metadata: {...}, ...}

	// The admission policies that change what is written, of the
	// provides-labels component, at the version Kubernetes 1.36 made GA.
	// Cluster-scoped; no generated CUE schema here.
	MutatingAdmissionPolicy?: [_]: {apiVersion: "admissionregistration.k8s.io/v1", metadata: {...}, ...}
	MutatingAdmissionPolicyBinding?: [_]: {apiVersion: "admissionregistration.k8s.io/v1", metadata: {...}, ...}

	// KRO's ResourceGraphDefinition, the version KRO 0.10 serves
	// (components/kro). Cluster-scoped; metadata is opened for its labels.
	// Argo CD neither prunes nor deletes one: a definition that goes stops the
	// controller that serves its instances' finalizers, so each would be stuck
	// in deletion. Remove one by hand (README.md, KRO).
	ResourceGraphDefinition?: [_]: {
		apiVersion: "kro.run/v1alpha1"
		metadata: {
			annotations: {"argocd.argoproj.io/sync-options": "Prune=false,Delete=false", ...}
			...
		}
		...
	}

	// holos-api's Kind, v1alpha1, the one version its CRD serves
	// (components/holos-api): a kind of layer or stack, such as the
	// platform's onyx kinds in holos-api's namespace (components/holos-api,
	// onyx.cue). Namespaced.
	Kind?: [_]: {apiVersion: "api.holos.run/v1alpha1", metadata: {...}, ...}

	// holos-api's Capability, v1alpha1, what the platform's owner offers to
	// every project on the cluster, such as static-sites
	// (HolosAPI.staticSites). Namespaced, in holos-api's namespace.
	Capability?: [_]: {apiVersion: "api.holos.run/v1alpha1", metadata: {...}, ...}

	// The PreviewSource of holos-run/capabilities, v1alpha1, which connects a
	// repository to a project for the previews of its pull requests
	// (Capabilities.previews). Namespaced.
	PreviewSource?: [_]: {apiVersion: "capabilities.holos.run/v1alpha1", metadata: {...}, ...}

	// The Gateway API's ListenerSet has no generated CUE schema here; this
	// entry pins the version the v1.6.3 CRD serves (components/gateway-api)
	// and leaves the rest to the API server's validation. Namespaced, so
	// metadata is opened as for the kinds above.
	ListenerSet?: [_]: {apiVersion: "gateway.networking.k8s.io/v1", metadata: {...}, ...}

	// Kargo's kargo.akuity.io kinds, v1alpha1, the one version its 1.12.8
	// CRDs serve (components/kargo), which a cluster that promotes renders
	// for its own Project (Promotion.kargo). The generated schemas under
	// cue.mod/gen predate ProjectConfig, so these entries pin the version
	// and leave the rest to the API server and Kargo's webhook. Project is
	// cluster-scoped, the rest namespaced; metadata is opened for a sync
	// wave.
	Project?: [_]: {apiVersion: "kargo.akuity.io/v1alpha1", metadata: {...}, ...}
	ProjectConfig?: [_]: {apiVersion: "kargo.akuity.io/v1alpha1", metadata: {...}, ...}
	Warehouse?: [_]: {apiVersion: "kargo.akuity.io/v1alpha1", metadata: {...}, ...}
	Stage?: [_]: {apiVersion: "kargo.akuity.io/v1alpha1", metadata: {...}, ...}

	// Kyverno's ImageValidatingPolicy, policies.kyverno.io/v1, which its
	// 1.20.0 CRDs serve (components/kyverno), the one Kyverno policy the
	// platform writes (Promotion.policy). Cluster-scoped; metadata is opened
	// for a sync wave.
	ImageValidatingPolicy?: [_]: {apiVersion: "policies.kyverno.io/v1", metadata: {...}, ...}
}

// #GeneratorKinds are the namespaced generator kinds of
// generators.external-secrets.io that ESO 2.14 serves, the kinds
// #GeneratedSecret (components/generated-secret.cue) accepts.
#GeneratorKinds: ["ACRAccessToken", "BeyondtrustWorkloadCredentialsDynamicSecret", "CloudsmithAccessToken", "ECRAuthorizationToken", "Fake", "GCRAccessToken", "GithubAccessToken", "GitlabDeployToken", "Grafana", "MFA", "Password", "QuayAccessToken", "SSHKey", "STSSessionToken", "UUID", "VaultDynamicSecret", "Webhook"]
