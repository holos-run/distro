package foundation

// The launch set (Holos_Run_Website, capabilities-in-cue): six parts under
// the verbs, a planned one under each verb nothing serves yet, and the
// platform group for the two that fit no verb. The components are directories
// under components/, as the registry knows them. A vendor is named only where
// it publicly sells a commercial layer on one of the projects, with the page
// of that offer. The outcome is one line; each page's prose is in
// docs/foundation/<slug>.md.
order: [
	"identity",
	"certificates-and-trust",
	"secrets",
	"zero-trust-network",
	"agent-and-mcp-control",
	"signed-and-governed-delivery",
	"monitoring",
	"controls-and-evidence",
	"developer-delivery",
	"durable-workflows",
]

part: identity: {
	name:    "Identity for people and agents"
	group:   "secure"
	outcome: "People sign in through one identity provider that federates to your existing enterprise SSO provider, so no users are migrated. Product engineering and platform teams keep authorization and RBAC, with their groups in git and enforced at the Kubernetes API; security teams keep authentication and can revoke credentials quickly. Agents and workloads carry identities of their own."
	components: [
		"keycloak-operator",
		"keycloak",
		"keycloak-realm",
		"holos-controller",
		"holos-authenticator",
	]
	projects: [
		{name: "Keycloak", url: "https://www.keycloak.org/"},
		{name: "holos-controller", url: "https://github.com/holos-run/controller"},
		{name: "holos-authenticator", url: "https://github.com/holos-run/authenticator"},
		{
			name: "OAuth2 Proxy"
			url:  "https://oauth2-proxy.github.io/oauth2-proxy/"
			note: "A helper the components that need a login in front of them render, not a component of its own."
		},
	]
	vendors: [{
		name:    "Red Hat"
		offer:   "Red Hat build of Keycloak"
		project: "Keycloak"
		url:     "https://access.redhat.com/products/red-hat-build-keycloak/"
	}]
}

part: "certificates-and-trust": {
	name:    "Certificates and trust"
	group:   "secure"
	outcome: "Every workload gets certificates from a private authority, issued under policy, with the trust bundle in every namespace. Holos builds on industry standards, such as X.509, TLS 1.3, SPIFFE, OIDC and JWT, and invents no encryption or signature algorithm of its own."
	components: [
		"cert-manager",
		"approver-policy",
		"private-ca",
		"trust-manager",
		"private-ca-bundle",
	]
	projects: [
		{name: "cert-manager", url: "https://cert-manager.io/"},
		{name: "approver-policy", url: "https://cert-manager.io/docs/policy/approval/approver-policy/"},
		{name: "trust-manager", url: "https://cert-manager.io/docs/trust/trust-manager/"},
	]
}

part: secrets: {
	name:    "Secrets"
	group:   "secure"
	outcome: "Platform secrets are made in one place and copied to the workloads that need them, never written to git."
	components: [
		"external-secrets",
		"management-namespaces",
		"secrets-manager",
	]
	projects: [
		{name: "External Secrets Operator", url: "https://external-secrets.io/"},
		{name: "Holos Secrets Manager", url: "https://github.com/holos-run/secrets-manager"},
	]
}

part: "zero-trust-network": {
	name:    "Zero-trust network"
	group:   "contain"
	outcome: "Workloads enrolled in the ambient mesh get a mesh identity and mutual TLS between them, with policy enforced at waypoints and gateways, for a defense in depth security posture that can evolve rapidly to keep pace with the innovation across the industry today and in the coming years."
	components: [
		"cilium",
		"cilium-resources",
		"gateway-api",
		"istio-base",
		"istiod",
		"istio-cni",
		"ztunnel",
		"ingress-gateway",
	]
	projects: [
		{name: "Istio", url: "https://istio.io/"},
		{name: "Cilium", url: "https://cilium.io/"},
		{name: "Gateway API", url: "https://gateway-api.sigs.k8s.io/"},
	]
	vendors: [{
		name:    "Solo.io"
		offer:   "Solo Enterprise for Istio"
		project: "Istio"
		url:     "https://www.solo.io/products/istio-enterprise"
	}]
}

part: "agent-and-mcp-control": {
	name:    "Agent and MCP control"
	group:   "control"
	outcome: "Agents run in sandboxes, and the MCP tools they call sit behind a proxy that checks who is calling and what they may do. Holos incorporates the cross vendor Agent Substrate project for robust sandboxing."
	components: [
		"toolhive-crds",
		"toolhive-operator",
		"toolhive",
		"kagent-crds",
		"kagent",
		"substrate",
		"substrate-shim",
	]
	projects: [
		{name: "ToolHive", url: "https://github.com/stacklok/toolhive"},
		{name: "kagent", url: "https://kagent.dev/"},
		{name: "Agent Substrate", url: "https://ate.dev/"},
		{
			name: "agentgateway"
			url:  "https://agentgateway.dev/"
			note: "Bundled with istiod, not deployed: istiod ships its templates, and no Gateway uses them yet."
		},
	]
	vendors: [
		{
			name:    "Stacklok"
			offer:   "Stacklok platform"
			project: "ToolHive"
			url:     "https://stacklok.com/platform/"
		},
		{
			name:    "Solo.io"
			offer:   "Solo Enterprise for Agent Substrate and kagent"
			project: "kagent"
			url:     "https://www.solo.io/products/kagent-enterprise"
		},

	]
}

part: "signed-and-governed-delivery": {
	name:    "Signed and governed delivery"
	group:   "control"
	outcome: "Argo CD syncs a cluster only from commits signed by a trusted key, and images are stored in a registry inside the platform."
	components: [
		"argocd",
		"argocd-apps",
		"kro",
		"quay",
		"clair",
	]
	projects: [
		{name: "Argo CD", url: "https://argo-cd.readthedocs.io/"},
		{name: "KRO", url: "https://kro.run/"},
		{name: "Quay", url: "https://www.projectquay.io/"},
		{name: "Clair", url: "https://quay.github.io/clair/"},
	]
	vendors: [
		{
			name:    "Akuity"
			offer:   "Akuity Platform"
			project: "Argo CD"
			url:     "https://akuity.io/akuity-platform"
		},
		{
			name:    "Red Hat"
			offer:   "Red Hat Quay"
			project: "Quay"
			url:     "https://www.redhat.com/en/technologies/cloud-computing/quay"
		},
	]
}

part: monitoring: {
	name:    "Monitoring"
	group:   "monitor"
	outcome: "Holos offers a robust configuration layer that lets your existing SRE, platform and product teams add the dashboards and alerts they need most."
	components: [
		"prometheus-operator-crds",
		"kube-prometheus-stack",
		"victoria-logs",
		"opentelemetry-collector",
		"telemetry-reader",
		"opentelemetry-gateway",
		"prometheus-projects",
		"perses-operator",
		"perses",
	]
	projects: [
		{name: "Prometheus", url: "https://prometheus.io/"},
		{name: "Prometheus Operator", url: "https://prometheus-operator.dev/"},
		{name: "kube-prometheus-stack", url: "https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack"},
		{name: "OpenTelemetry Collector", url: "https://opentelemetry.io/docs/collector/"},
		{name: "VictoriaLogs", url: "https://docs.victoriametrics.com/victorialogs/"},
		{name: "Perses", url: "https://perses.dev/"},
	]
}

part: "controls-and-evidence": {
	name:    "Controls contract and evidence"
	group:   "evaluate"
	outcome: "Planned: a contract stating each control the platform claims, and one schema for the evidence that it holds."
	planned: true
}

part: "developer-delivery": {
	name:    "Developer delivery"
	group:   "platform"
	outcome: "A developer publishes a site or runs a workload in their own project, with one call, inside the platform's guard rails."
	components: [
		"console-project-root",
		"kro",
	]
	projects: [
		{name: "kro", url: "https://kro.run/"},
	]
}

part: "durable-workflows": {
	name:    "Durable workflows"
	group:   "platform"
	outcome: "Teams run long-lived workflows that survive restarts, with each team's namespace and workers kept apart."
	components: [
		"temporal",
		"temporal-worker-controller-crds",
		"temporal-worker-controller",
	]
	projects: [
		{name: "Temporal", url: "https://temporal.io/"},
		{name: "Temporal Worker Controller", url: "https://github.com/temporalio/temporal-worker-controller"},
	]
	vendors: [{
		name:    "Temporal Technologies"
		offer:   "Temporal Cloud"
		project: "Temporal"
		url:     "https://temporal.io/cloud"
	}]
}
