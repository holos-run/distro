package holos

import (
	"encoding/json"
	"list"
	"regexp"
	"strings"
)

// #HostPattern is a list of hosts (in) as one regular expression of a whole
// name (out). star is what a * stands for. An empty list matches no name.
#HostPattern: {
	in: [...string]
	star: string
	out: "^(" + strings.Join([for H in in {strings.Replace(strings.Replace(H, ".", "[.]", -1), "*", star, -1)}], "|") + ")$"
}

// ModelProviderHosts are the hosts of the providers of models, which no project
// may use, on any cluster: a project uses a model through the cluster's model
// gateway, which holds the key, masks the bank's own numbers and counts what
// each project uses (the Model_Use_Within_Bounds planning project).
ModelProviderHosts: [...#DeniedHost] & [
	// Anthropic, OpenAI, Mistral, Cohere, Groq, Together, Fireworks,
	// OpenRouter, DeepSeek and xAI.
	"api.anthropic.com",
	"*api.openai.com",
	"*api.mistral.ai",
	"api.cohere.com",
	"api.cohere.ai",
	"api.groq.com",
	"api.together.xyz",
	"api.together.ai",
	"api.fireworks.ai",
	"openrouter.ai",
	"api.deepseek.com",
	"*api.x.ai",
	// Google's Gemini API and Vertex AI, with the regions' own hosts.
	"generativelanguage.googleapis.com",
	"*aiplatform.googleapis.com",
	"aiplatform.*.rep.googleapis.com",
	// Azure OpenAI and Foundry.
	"*.openai.azure.com",
	"*.cognitiveservices.azure.com",
	"*.services.ai.azure.com",
	// Amazon Bedrock, in each region.
	"bedrock*.amazonaws.com",
	"*.bedrock*.amazonaws.com",
	"bedrock*.api.aws",
	// Hugging Face's inference.
	"router.huggingface.co",
	"api-inference.huggingface.co",
	"*.endpoints.huggingface.cloud",
	// Ollama's cloud.
	"ollama.com",
	"*.ollama.com",
]

// #HostKind is a kind whose objects name hosts.
#HostKind: {
	// version is the version of the kind that hosts reads. The API server
	// converts a write through another version to it.
	version: =~"^v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$"
	// hosts is the CEL of the hosts that an object names, a list of text. Each is
	// a name or a URL. It reads the spec as variables.spec, and each field that can
	// be absent as an optional. An empty text is refused, as a host that the rule
	// cannot read.
	hosts: string & !=""
	// services is whether an object may name a Service of the cluster in the same
	// field. Those are on no list.
	services: bool | *true
	// kind is the kind's name, as an approval of a project's owner has it, and
	// approvable whether an owner can approve a host for an object of the kind.
	kind:       =~"^[A-Z][A-Za-z0-9]*$"
	approvable: bool | *true
}

// #HostFields is the CEL of the texts in some fields of an object (from), but
// the empty ones. A field is named by its path, with [] after a list.
#HostFields: {
	from: string | *"variables.spec"
	paths: [_, ...] & [...=~"^[A-Za-z0-9]+(\\[\\])?([.][A-Za-z0-9]+(\\[\\])?)*$"]
	let From = from
	let Get = {
		at: string
		of: string
		out: at + strings.Join([for F in strings.Split(of, ".") {"[?'\(F)']"}], "")
	}
	out: "(" + strings.Join([for P in paths {
		let S = strings.Split(P, "[].")
		[
			if len(S) == 1 {"[\((Get & {at: From, of: P}).out).orValue('')]"},
			"\((Get & {at: From, of: S[0]}).out).orValue([]).map(e, \((Get & {at: "e", of: S[1]}).out).orValue(''))",
		][0]
	}], " + ") + ").filter(h, h != '')"
}

// OutsideHosts are the admission policies of the lists. A project's owner
// cannot change them: they come from Git, and hold for everyone who writes an
// object into a project's namespace.
//
//   - outside-hosts holds each host that an object names (kinds). A write that
//     leaves the spec as it was passes, so what runs keeps running, and can be
//     deleted, when a list becomes shorter.
//   - outside-hosts-networkpolicies refuses a NetworkPolicy that opens a way out
//     of the cluster by address, since no list sees where that leads.
//
// They hold what an object says. network (components/outside-hosts-network.cue)
// holds the pods themselves to the same lists.
OutsideHosts: {
	name:  "outside-hosts"
	lists: Cluster.outsideHosts

	// kinds are the kinds that name a host, by <resource>.<group>. They are here
	// for every cluster: the rule of a kind that a cluster lacks waits for it.
	kinds: [string]: #HostKind
	kinds: {
		"workloads.capabilities.holos.run": {
			kind:    "Workload"
			version: "v1alpha1"
			hosts: (#HostFields & {paths: ["egress[].host"]}).out
			// A workload names the Services that it uses in connections.
			services: false
		}
		"egresspolicies.api.kagent.dev": {
			kind:    "EgressPolicy"
			version: "v1alpha3"
			hosts: (#HostFields & {paths: ["destinations[].origin"]}).out
		}
		"remotemcpservers.api.kagent.dev": {
			kind:    "RemoteMCPServer"
			version: "v1alpha3"
			hosts:   "[variables.spec[?'url'].orValue('')]"
		}
		"modelconfigs.api.kagent.dev": {
			kind: "ModelConfig"
			// It names the cluster's model gateway alone.
			approvable: false
			version:    "v1alpha3"
			let Set = (#HostFields & {paths: [
				"anthropic.baseUrl",
				"openAI.baseUrl",
				"azureOpenAI.azureEndpoint",
				"ollama.host",
				"gemini.baseUrl",
				"mistral.baseUrl",
				"sapAICore.baseUrl",
				"sapAICore.authUrl",
				"foundry.endpoint",
			]}).out

			// One that names no host uses the provider's own. Foundry's can come
			// from a ConfigMap, which no rule reads, so that is refused as one that
			// the rule cannot read. Ollama's own is its cloud's, which kagent uses for
			// some models with a key.
			let Own = [
				for P, H in {
					Anthropic:         "'api.anthropic.com'"
					OpenAI:            "'api.openai.com'"
					Gemini:            "'generativelanguage.googleapis.com'"
					Mistral:           "'api.mistral.ai'"
					Ollama:            "'api.ollama.com'"
					Bedrock:           "'bedrock-runtime.' + variables.spec[?'bedrock'][?'region'].orValue('') + '.amazonaws.com'"
					GeminiVertexAI:    "variables.spec[?'geminiVertexAI'][?'location'].orValue('') + '-aiplatform.googleapis.com'"
					AnthropicVertexAI: "variables.spec[?'anthropicVertexAI'][?'location'].orValue('') + '-aiplatform.googleapis.com'"
				} {"variables.spec[?'provider'].orValue('') == '\(P)' ? [\(H)]"},
				"['']",
			]
			hosts: "size(\(Set)) > 0 ? \(Set) : " + strings.Join(Own, " : ")
		}
		"modelproviderconfigs.api.kagent.dev": {
			kind: "ModelProviderConfig"
			// It names the cluster's model gateway alone.
			approvable: false
			version:    "v1alpha3"
			let Set = (#HostFields & {paths: ["endpoint"]}).out
			hosts: "size(\(Set)) > 0 ? \(Set) : variables.spec[?'type'].orValue('') == 'Anthropic' ? ['api.anthropic.com'] : ['api.openai.com']"
		}
		// Where an agent's skills and plugins come from.
		let Sources = [for L in ["skills", "plugins"] for F in ["git.url", "bucket.s3.endpoint"] {"\(L)[].source.\(F)"}]
		"agenttemplates.api.kagent.dev": {
			kind:    "AgentTemplate"
			version: "v1alpha3"
			hosts: (#HostFields & {paths: Sources}).out
		}
		"agents.api.kagent.dev": {
			kind:    "Agent"
			version: "v1alpha3"
			hosts: (#HostFields & {from: "variables.spec[?'template'][?'inline']", paths: Sources}).out
		}
		// Where a certificate comes from. cert-manager calls these hosts itself.
		"issuers.cert-manager.io": {
			kind:    "Issuer"
			version: "v1"
			hosts: (#HostFields & {paths: [
				"acme.server",
				"acme.solvers[].dns01.acmeDNS.host",
				"acme.solvers[].dns01.rfc2136.nameserver",
				"vault.server",
				"venafi.cloud.url",
				"venafi.ngts.tokenEndpoint",
				"venafi.ngts.url",
				"venafi.tpp.url",
			]}).out
		}
		// A Service of type ExternalName is a name in the cluster for a host
		// that can be outside it.
		services: {
			kind:    "Service"
			version: "v1"
			hosts:   "variables.spec[?'type'].orValue('') == 'ExternalName' ? [variables.spec[?'externalName'].orValue('')] : []"
		}
	}

	// exempt are the ServiceAccounts that write the platform's own
	// NetworkPolicies into a project's namespace: KRO, for the workspaces of
	// Coder, and Substrate's controller, for a claim's workers, which a gateway
	// of Substrate's holds instead. What they write is the platform's to say, and
	// not the project's.
	exempt: [...#ServiceAccountUser] & [
		KRO.username,
		"system:serviceaccount:\(Substrate.namespace):ate-controller",
	]

	// owners are what no owner of a project can approve, in the patterns of the
	// policy below: the platform broker reads them before it takes an owner's
	// approval (HolosBroker.hostLists). kinds are the kinds that take one: the ones
	// above, by the object that names the host, and Pod, by the label
	// app.kubernetes.io/name. No approval opens a name in the cluster's domain,
	// which can be any address. A deny and the hosts of the model providers win.
	owners: {
		kinds: list.SortStrings(["Pod", for K in OutsideHosts.kinds if K.approvable {K.kind}])
		names: ["*.svc", Cluster.network.dnsDomain, "*.\(Cluster.network.dnsDomain)"]
		inCluster: (#HostPattern & {in: names, star: CLUSTER}).out
		modelProviders: (#HostPattern & {in: ModelProviderHosts, star: CLUSTER}).out
		denied: (#HostPattern & {in: lists.deny, star: CLUSTER}).out
		projects: {for P, L in lists.projects if len(L.deny) > 0 {(P): Of[P].deny}}
	}
	_kindsOnce: true & list.UniqueItems([for K in kinds {K.kind}])

	let NAME = name
	let LABEL = "holos.run/project"
	let Projects = {matchExpressions: [{key: LABEL, operator: "Exists"}]}
	let CLUSTER = "[-*a-z0-9_.]*"
	let ONE = "[-a-z0-9_]*"

	// APPROVABLE is a name that an approval can have: what ValidHost of
	// holos-run/api/delegation takes.
	let APPROVABLE = "^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?[.])+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$"

	// Denied and Allowed are the lists of a project (of), or of a namespace that
	// has none, as regular expressions: the cluster's and its own.
	let Denied = list.Concat([ModelProviderHosts, lists.deny])
	let Of = {for P, L in lists.projects {(P): {
		allow: (#HostPattern & {in: L.allow, star: ONE}).out
		deny: (#HostPattern & {in: L.deny, star: CLUSTER}).out
		uses: (#HostPattern & {in: L.stillUses, star: ONE}).out
	}}}
	let None = (#HostPattern & {in: [], star: ONE}).out

	// mistakes are what is wrong in the lists: a host that is allowed and denied,
	// which the deny would win without a word, and one that a project still uses
	// and that nothing denies. A render with one fails.
	mistakes: [
		for H in lists.allow if regexp.Match((#HostPattern & {in: Denied, star: CLUSTER}).out, H) {"\(H) is allowed and denied"},
		for P, L in lists.projects for H in L.allow if regexp.Match((#HostPattern & {in: list.Concat([Denied, L.deny]), star: CLUSTER}).out, H) {"\(H) is allowed for \(P) and denied"},
		for P, L in lists.projects for H in L.stillUses if !regexp.Match((#HostPattern & {in: list.Concat([Denied, L.deny]), star: CLUSTER}).out, H) {"\(H) is in stillUses of \(P), and nothing denies it: allow it instead"},
	]

	policies: {...}
	if len(mistakes) > 0 {
		policies: "outsideHosts of the cluster \(Cluster.name) (clusters.cue): " + strings.Join(mistakes, "; ")
	}
	policies: {
		ValidatingAdmissionPolicy: (NAME): spec: {
			failurePolicy: "Fail"
			matchConstraints: {
				namespaceSelector: Projects
				matchPolicy:       "Equivalent"
				resourceRules: [for K, V in kinds {
					let S = strings.SplitN(K, ".", 2)
					apiGroups: [[if len(S) == 2 {S[1]}, ""][0]]
					apiVersions: [V.version]
					operations: ["CREATE", "UPDATE"]
					resources: [S[0]]
					scope: "Namespaced"
				}]
			}
			// The last finalizer comes off whatever the object names: after that
			// there is no object.
			matchConditions: [{
				name:       "is-new"
				expression: "request.operation == 'CREATE' || !(\(_sameButMetadata) || has(dyn(oldObject).metadata.deletionTimestamp) && size(dyn(object).metadata.?finalizers.orValue([])) == 0)"
			}]
			variables: [
				{name: "spec", expression: "dyn(object)[?'spec'].orValue({})"},
				{name: "kind", expression: "request.resource.resource + (request.resource.group == '' ? '' : '.' + request.resource.group)"},
				{name: "named", expression: strings.Join([
					for K, V in kinds {"variables.kind == '\(K)' ? (\(V.hosts))"},
					"['']",
				], " : ")
				},
				// lists are the project's own. A namespace with the label of
				// another project has none, since its name is what a refusal and
				// the lists go by.
				{name: "lists", expression: "\(json.Marshal(Of))[?namespaceObject.metadata.?labels[?'\(LABEL)'].orValue('') == request.namespace ? request.namespace : ''].orValue(\(json.Marshal({allow: None, deny: None, uses: None})))"},
				{name: "services", expression: "!(variables.kind in \(json.Marshal([for K, V in kinds if !V.services {K}])))"},
				// hosts are each text with the host in it, in lower case and with
				// no dot at the end, or an empty one where the text is no address of
				// a host.
				{name: "hosts", expression: "variables.named.map(t, string(t)).map(t, [t, !t.matches('^(https?://)?[-_A-Za-z0-9.*]+(:[0-9]{1,5})?([/?].*)?$') ? '' : t.find('^(https?://)?[-_A-Za-z0-9.*]+').find('[-_A-Za-z0-9.*]+$').find('^.*[^.]').lowerAscii()])"},
				// takesApproval is whether an owner of the project can approve a host
				// for this object. On a cluster without the platform broker nobody can.
				if HolosBroker.enabled {
					let KINDS = json.Marshal([for K, V in kinds if V.approvable {K}])
					{name: "takesApproval", expression: "variables.kind in \(KINDS) && namespaceObject.metadata.?labels[?'\(LABEL)'].orValue('') == request.namespace && dyn(object).metadata.?name.orValue('') != ''"}
				},
				// approved are the hosts that the project's owners approved for this
				// object, which the platform broker keeps on the namespace
				// (ProjectRoot.approvedHosts), and nobody else can write
				// (HolosBroker.choicesGuard). Without the broker nothing holds that
				// annotation, so the rule does not read it.
				if HolosBroker.enabled {
					let A = "namespaceObject.metadata.?annotations[?'\(ProjectRoot.approvedHosts.annotation)'].orValue('')"
					{name: "approved", expression: "variables.takesApproval ? \(A).split(',').map(a, a.split('/')).filter(a, size(a) == 3 && a[0] == request.kind.kind && a[1] == dyn(object).metadata.name).map(a, a[2]) : []"}
				},
				// A name is one of the cluster's Services when it has no dot, not at its
				// end either, or is in the domain svc. Another name in the cluster's domain can
				// be any address, such as 192-0-2-1.shop.pod.cluster.local, which the
				// cluster's DNS answers with 192.0.2.1.
				{name: "problems", expression: "variables.hosts.map(h, " + strings.Join([
					"h[1] == '' ? '\"' + (size(h[0]) > 100 ? h[0].substring(0, 100) + ' ...' : h[0]) + '\", which the rule cannot read. Write the name of the host, or a URL that begins with http:// or https://, in this object'",
					"h[1].contains('*') ? h[1] + ', since only the platform team may use a wildcard, in Git. Name each host'",
					"!h[1].matches('(^|[.])[a-z_][^.]*$') ? h[1] + ', since it is an address. Name the host'",
					"h[1].matches(variables.lists.uses) ? ''",
					"h[1].matches(\(json.Marshal(owners.modelProviders))) ? h[1] + ', the host of a model provider. A project uses a model through the model gateway of the cluster. Ask your platform team for the use of a model'",
					"h[1].matches(\(json.Marshal(owners.denied))) || h[1].matches(variables.lists.deny) ? h[1] + ', which the platform team denies. An owner of the project cannot allow it'",
					"!h[1].contains('.') && !h[0].matches('^(https?://)?[^.:/?]+[.]') || h[1].endsWith('.svc') || h[1].endsWith('.svc.\(Cluster.network.dnsDomain)') ? (variables.services ? '' : h[1] + ', which is in the cluster. egress is for hosts outside it, and connections for what is in it')",
					"h[1].matches(\(json.Marshal((#HostPattern & {in: lists.allow, star: ONE}).out))) || h[1].matches(variables.lists.allow) ? ''",
					if HolosBroker.enabled {"h[1] in variables.approved && !h[1].matches(\(json.Marshal(owners.inCluster))) ? ''"},
					// The words that a person, or their assistant, asks an owner with. A
					// name in the cluster, and one that no approval can have, stays with the
					// platform team.
					if HolosBroker.enabled {"variables.takesApproval && size(h[1]) <= 253 && h[1].matches('\(APPROVABLE)') && !h[1].matches(\(json.Marshal(owners.inCluster))) ? h[1] + ', which nobody allowed for it. An owner of the project can approve it, on the page of the project in the Holos console or with an assistant that is connected to the console. Ask for the host ' + h[1] + ' for the ' + request.kind.kind + ' ' + dyn(object).metadata.name + ', and say why. Then write the object again'"},
					"h[1] + ', which is on no list of the cluster. Ask your platform team to allow it for the project'",
				], " : ") + ").filter(p, p != '')"
				},
			]
			validations: [{
				expression: "size(variables.problems) == 0"
				message:    "The object names a host outside the cluster that the project may not use. Ask your platform team."
				// A message with a line break in it, or of more than 5 KiB, is not
				// used.
				messageExpression: "('The ' + request.kind.kind + ' ' + dyn(object).metadata.?name.orValue('') + ' of the project ' + request.namespace + ' may not use the host ' + variables.problems[0] + '.' + (size(variables.problems) > 1 ? ' It names ' + string(size(variables.problems) - 1) + ' more that it may not use.' : '')).replace('\\n', ' ')"
				reason:            "Forbidden"
			}]
		}
		ValidatingAdmissionPolicy: "\(NAME)-networkpolicies": spec: {
			failurePolicy: "Fail"
			matchConstraints: {
				namespaceSelector: Projects
				matchPolicy:       "Equivalent"
				resourceRules: [{
					apiGroups: ["networking.k8s.io"]
					apiVersions: ["v1"]
					operations: ["CREATE", "UPDATE"]
					resources: ["networkpolicies"]
					scope: "Namespaced"
				}]
			}
			matchConditions: [
				{name: "not-exempt", expression: "!(request.userInfo.username in \(json.Marshal(exempt)))"},
				{name: "is-new", expression: "request.operation == 'CREATE' || object.spec != oldObject.spec"},
			]
			variables: [
				{name: "egress", expression: "object.spec.?egress.orValue([])"},
				{name: "inside", expression: "[" + strings.Join([for N in [Cluster.network.podSubnet, Cluster.network.serviceSubnet] {"cidr('\(N)')"}], ", ") + "]"},
				{name: "outside", expression: "variables.egress.map(e, e.?to.orValue([]).filter(t, has(t.ipBlock) && !variables.inside.exists(n, n.containsCIDR(t.ipBlock.cidr))).map(t, t.ipBlock.cidr)).filter(l, size(l) > 0)"},
			]
			let Ask = "A project reaches a host outside the cluster by its name, once the host is allowed. Ask your platform team."
			validations: [{
				expression: "variables.egress.all(e, size(e.?to.orValue([])) > 0)"
				message:    "The NetworkPolicy has an egress rule with no to, which opens a way out of the cluster. Name the pods or the namespaces in to. \(Ask)"
				reason:     "Forbidden"
			}, {
				expression:        "size(variables.outside) == 0"
				message:           "The NetworkPolicy opens a way out of the cluster by address. \(Ask)"
				messageExpression: "'The NetworkPolicy ' + object.metadata.name + ' of the project ' + request.namespace + ' opens a way out of the cluster, to ' + variables.outside[0][0] + '. ' + \(json.Marshal(Ask))"
				reason:            "Forbidden"
			}]
		}
		ValidatingAdmissionPolicyBinding: {
			for N in [NAME, "\(NAME)-networkpolicies"] {
				(N): spec: {
					policyName: N
					validationActions: ["Deny"]
				}
			}
		}
	}
}
