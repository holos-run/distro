package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// #KindRules are what a project may write in one kind that the platform did
// not write itself, such as CloudNativePG's Cluster: which fields it may set,
// which it has to set, and what may be in them. An upstream kind was not
// written for many teams on one cluster, so a field of it can reach past the
// project that sets it. A capability names them beside its kinds
// (#CapabilityAdmission, rules), which makes an admission policy of their
// own beside the rule of who may use the capability:
//
//	resources: [{group: "example.com", resource: "widgets"}]
//	rules: "widgets.example.com": {
//		version: "v1"
//		allowed: ["spec.color", "spec.parts[].name"]
//		most: "spec.size": "20Gi"
//	}
//
// docs/upstream-kinds.md is the guide, with a list to follow for each kind.
//
// A field is named by its path from the top of the object, with [] after a
// list, whose every element the rest of the path is for: spec.parts[].name. A
// path stands for the field and all that is in it. metadata has rules of its
// own (annotations and labels), and the status is the controller's.
//
// The rules see the object as the API server is about to store it, with the
// defaults of the kind and what mutating webhooks filled in, and cannot tell
// them from what the project wrote. So beside a list of allowed fields, each
// field that upstream fills in is in values, with what upstream puts there.
// rendertest's TestKindRulesFields finds a default that is not; what a webhook
// fills in shows only on a cluster.
#KindRules: {
	// version is the version of the kind that the paths are written in. A
	// write through another version is refused, since a field may have another
	// name there.
	version: =~"^v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$"

	// allowed are the fields that a project may set. Every other field is
	// refused, by name, also one that a later release adds. The fields of
	// required, values, most, keys and scale are allowed too, without being here.
	// Without it, a project may set every field that refused does not name:
	// only for a kind where nothing else can give access.
	allowed?: [...#FieldPath]
	// refused are fields that a project may not set, whatever their value. Use
	// it for a field inside one of allowed, or without allowed.
	refused: [...#FieldPath]
	// required are fields that have to be set, in each element of a list.
	required: [...#FieldPath & !~"\\[\\]$"]
	// values are the values that a field may have, when it is set. For an object,
	// name each field in it.
	values: [#FieldPath]: [_, ...] & [...(string | bool | int)]
	// most is the most that a field may ask for, when it is set: a number or a
	// Kubernetes quantity.
	most: [#FieldPath]: int | =~"^[0-9]+([.][0-9]+)?(m|k|Ki|[MGTPE]i?)?$"
	// keys are the keys that a map may have, such as the parameters of a
	// PostgreSQL server, by the map's path. Each other one is refused, by name.
	// One that ends with a dot stands for each key that begins with it. A key of
	// the map that values or most names is allowed too, without being here.
	keys: [#FieldPath & !~"\\[\\]$"]: [_, ...] & [...=~"^[A-Za-z0-9][-_./A-Za-z0-9]*$"]

	// scale is the field that the kind's scale subresource writes, such as
	// spec.replicas, whose values and most then hold for it too. Without it, a
	// project may not write that subresource.
	scale?: #FieldPath & !~"\\[\\]"

	// annotations and labels are the ones that a project may set, by the
	// domain that they belong to, with its subdomains: each other one of the
	// domain is refused, and those of other domains are free. A controller
	// often reads annotations that no schema shows. One that is there already
	// may stay as it is.
	annotations: [#MetadataDomain]: [...string]
	labels: [#MetadataDomain]: [...string]

	// checks are rules that the fields above cannot say, in CEL. expression is
	// true for a good object, and reads it as dyn(object). message says what is
	// wrong, and names the field. says is CEL that gives the message in its place, for one
	// that names the value, such as a host that nobody allowed. It is read only for an
	// object that expression refuses.
	checks: [...{
		expression: string & !=""
		message:    =~"^[^\n]+$"
		says?:      string & !=""
	}]

	// exempt are the ServiceAccounts that these rules do not hold, for a
	// controller that writes the platform's own objects of the kind in a
	// project's namespace, such as KRO's. Never one that writes what a project
	// tells it to: Argo CD, or a controller whose web page a project uses.
	exempt: [...#ServiceAccountUser]

	// platforms is the domain of the annotations by which the platform marks its own
	// objects of the kind in a project's namespace. The rules do not hold an object
	// that carries one. So use it only where another policy keeps everyone else
	// from writing those annotations, as Kagent.harnessGuard does.
	platforms?: #MetadataDomain

	// own is CEL that is true for a write of the platform's own, where neither a
	// user nor an annotation of the platform's says so. The rules do not hold it.
	// It reads the request and the object, and nothing that a project can write.
	own?: string & !=""
}

// #FieldPath is the path of a field, with [] after a list.
#FieldPath: =~"^[A-Za-z][-_A-Za-z0-9]*(\\[\\])?([.][A-Za-z][-_A-Za-z0-9]*(\\[\\])?)*$" & !~"^(metadata|status|apiVersion|kind)([.\\[]|$)"

// #MetadataDomain is the domain of an annotation or a label, the part before
// the slash.
#MetadataDomain: =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)+$"

// #ServiceAccountUser is the user name of a ServiceAccount.
#ServiceAccountUser: =~"^system:serviceaccount:[a-z0-9]([-a-z0-9]*[a-z0-9])?:[a-z0-9]([-.a-z0-9]*[a-z0-9])?$"

// #FieldValue is the CEL that reads the field at path. Each list on the way is
// one step in: open goes before what is asked of the field, value is the field
// as an optional, and close goes after it. each is the macro that goes over a
// list: "all", or "map", whose answer is that of the first element that has one,
// so that a long list with one fault in it has a short refusal.
#FieldValue: {
	path: string
	each: *"all" | "map"
	// Chunks are the parts of the path between lists.
	let Chunks = [for C in strings.Split(path+".", "[].") {strings.TrimSuffix(C, ".")}]
	let Last = len(Chunks) - 1
	let Start = [if each == "map" {"["}, ""][0]
	let Values = [for I, C in Chunks {
		let From = [if I == 0 {"dyn(object)"}, "e\(I)"][0]
		[
			if C == "" && I == 0 {"optional.of(dyn(object))"},
			if C == "" {"optional.of(\(From))"},
			From + strings.Join([for F in strings.Split(C, ".") {"[?'\(F)']"}], ""),
		][0]
	}]
	open: strings.Join([for I in list.Range(0, Last, 1) {"\(Start)\(Values[I]).orValue([]).\(each)(e\(I+1), "}], "")
	value: Values[Last]
	close: strings.Join([for I in list.Range(0, Last, 1) {[if each == "map" {").filter(s, s != '')].map(l, size(l) == 0 ? '' : l[0])[0]"}, ")"][0]}], "")
}

// _sameButMetadata is the CEL of whether an update leaves all but the metadata
// and the status as it was: every field at the top, since a kind need not have
// a spec.
_sameButMetadata: strings.Join([
	"dyn(object).all(k, k in ['metadata', 'status'] || (k in dyn(oldObject) && dyn(object)[k] == dyn(oldObject)[k]))",
	"dyn(oldObject).all(k, k in ['metadata', 'status'] || k in dyn(object))",
], " && ")

// #KindRulesPolicy is the policy of the rules of one kind of a capability, and
// its binding.
//
// It holds for a create, and for a change of anything but the metadata and the
// status, by everyone but exempt, in each namespace with a project's label. It
// does not read the Capability, so it holds also when that is gone. The one
// other write that passes takes the last finalizer off an object that is being
// deleted, after which there is no object: while one is left, a controller may
// still act on what the object says.
#KindRulesPolicy: {
	capability: string
	// contact is whom a refusal says to ask.
	contact:  string
	group:    string
	resource: string
	rules:    #KindRules
	name:     string

	let R = rules

	// Whole is the rules as text. A comparison with _|_, and a default, take a
	// rule with an error in it for one that is not there, so this is what fails
	// the render on one.
	let Whole = json.Marshal(R)
	let UPDATE = "request.operation == 'UPDATE'"

	// Listed are the fields that a project may set, where there is a list.
	let Listed = {
		for P in list.Concat([*R.allowed | [], R.required, [for P, _ in R.values {P}], [for P, _ in R.most {P}], [for P, _ in R.keys {P}], [if R.scale != _|_ {R.scale}]]) {
			(strings.TrimSuffix(P, "[]")): true
		}
	}

	// Nodes are the objects on the way to them, by path, each with the fields
	// that it may have. One that is itself listed, or is in one that is, may
	// have any.
	let Nodes = {
		"": {apiVersion: true, kind: true, metadata: true, status: true}
		for P, _ in Listed {
			let Segments = strings.Split(P, ".")
			for I, S in Segments {
				let NODE = strings.Join(list.Slice(Segments, 0, I), ".")
				if len([for L, _ in Listed if strings.HasPrefix(NODE+".", L+".") || strings.HasPrefix(NODE, L+"[]") {L}]) == 0 {
					(NODE): (strings.TrimSuffix(S, "[]")): true
				}
			}
		}
	}

	// Unlisted is, for each node, the CEL of the paths of the fields in it that
	// are not listed, joined with commas.
	let Unlisted = [
		if R.allowed != _|_
		for NODE, FIELDS in Nodes {
			let V = #FieldValue & {path: NODE, each: "map"}
			let PREFIX = [if NODE == "" {""}, NODE + "."][0]
			"\(V.open)\(V.value).orValue({}).filter(k, !(k in \(json.Marshal([for F, _ in FIELDS {F}])))).map(k, '\(PREFIX)' + k).join(', ')\(V.close)"
		},
	]

	// Unkeyed is, for each map with a list of keys, the CEL of the others in it.
	let Unkeyed = [for P, KEYS in R.keys {
		let V = #FieldValue & {path: P, each: "map"}
		let Named = [for F in list.Concat([[for F, _ in R.values {F}], [for F, _ in R.most {F}]]) if strings.HasPrefix(F, P+".") {strings.TrimPrefix(F, P+".")}]
		let Whole = list.Concat([[for N in KEYS if !strings.HasSuffix(N, ".") {N}], Named])
		let Starts = [for N in KEYS if strings.HasSuffix(N, ".") {N}]
		"\(V.open)\(V.value).orValue({}).filter(k, !(k in \(json.Marshal(Whole))) && !\(json.Marshal(Starts)).exists(p, k.startsWith(p))).map(k, '\(P).' + k).join(', ')\(V.close)"
	}]
	let Refused = [for P in R.refused {
		let V = #FieldValue & {path: P}
		"\(V.open)!\(V.value).hasValue()\(V.close) ? '' : '\(P)'"
	}]

	// Bounds are what a value has to be, as CEL of it as an optional, by path.
	let Bounds = [
		for P, L in R.values {
			path: P
			let Words = [if len(L) == 1 {"\(P) may only be \(L[0])"}, "\(P) may only be one of: " + strings.Join([for V in L {"\(V)"}], ", ")][0]
			message: Words
			let M = json.Marshal(L)
			is: {in: string, out: "(!\(in).hasValue() || \(in).value() in \(M))"}
		},
		for P, Q in R.most {
			path:    P
			message: "\(P) may be at most \(Q)"
			// int() is needed: the API server's CEL finds no function for a
			// number that comes straight from an optional.
			is: {in: string, out: "(!\(in).hasValue() || (type(\(in).value()) == int ? !quantity('0').add(int(\(in).value())).isGreaterThan(quantity('\(Q)')) : isQuantity(string(\(in).value())) && !quantity(string(\(in).value())).isGreaterThan(quantity('\(Q)'))))"}
		},
	]
	let Held = [
		for P in R.required {
			let V = #FieldValue & {path: P}
			"\(V.open)\(V.value).hasValue()\(V.close) ? '' : '\(P) is required'"
		},
		for B in Bounds {
			let V = #FieldValue & {path: B.path}
			"\(V.open)\((B.is & {in: V.value}).out)\(V.close) ? '' : \(json.Marshal(B.message))"
		},
		for C in R.checks {"(\(C.expression)) ? '' : \([if C.says != _|_ {"(\(C.says))"}, json.Marshal(C.message)][0])"},
	]
	let Scaled = [
		if R.scale != _|_ for B in Bounds if B.path == R.scale {
			"\((B.is & {in: "dyn(object)[?'spec'][?'replicas']"}).out) ? '' : \(json.Marshal(B.message))"
		},
		if R.scale == _|_ {"'it cannot be scaled: change the object itself'"},
	]

	// Metadata are the annotations and labels that the write sets and may not.
	let Metadata = [
		for FIELD, RULES in {annotations: R.annotations, labels: R.labels}
		for DOMAIN, KEYS in RULES {
			let Old = "(\(UPDATE) ? dyn(oldObject).metadata[?'\(FIELD)'].orValue({}) : {})"
			let Word = strings.TrimSuffix(FIELD, "s")
			"dyn(object).metadata[?'\(FIELD)'].orValue({}).filter(k, (k.split('/')[0] == '\(DOMAIN)' || k.split('/')[0].endsWith('.\(DOMAIN)')) && !(k in \(json.Marshal(KEYS))) && !(k in \(Old) && \(Old)[k] == dyn(object).metadata.\(FIELD)[k])).map(k, 'the \(Word) ' + k).join(', ')"
		},
	]

	let Fields = json.Marshal({
		"group":    group
		"resource": resource
		version:    R.version
		// Whether every other field is refused.
		closed: R.allowed != _|_
		listed: list.SortStrings([for P, _ in Listed {P}])
		refused: list.SortStrings([for P in R.refused {strings.TrimSuffix(P, "[]")}])
		values: R.values
	})

	let List = {in: [...string], out: "[" + strings.Join([for E in in {"(\(E))"}], ", ") + "].filter(s, s != '')"}
	let Projects = {matchExpressions: [{key: "holos.run/project", operator: "Exists"}]}
	let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}

	out: {
		ValidatingAdmissionPolicy: (name): {
			metadata: annotations: {
				WAVE

				// The fields that the rules name, for the test that looks for
				// each in the kind's definition: a refused field with a typing
				// error in its name would refuse nothing.
				if len(Whole) > 0 {
					"capabilities.holos.run/fields": Fields
				}
			}
			spec: {
				failurePolicy: "Fail"
				matchConstraints: {
					namespaceSelector: Projects
					resourceRules: [{
						apiGroups: [group]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE"]
						resources: [resource, "\(resource)/scale"]
						scope: "Namespaced"
					}]
				}
				let Conditions = [
					if len(R.exempt) > 0 {
						name:       "not-exempt"
						expression: "!(request.userInfo.username in \(json.Marshal(R.exempt)))"
					},
					if R.platforms != _|_ {
						name:       "not-the-platforms"
						expression: "!dyn(object).metadata.?annotations.orValue({}).exists(k, k.startsWith('\(R.platforms)/'))"
					},
					if R.own != _|_ {
						name:       "not-the-platforms-own"
						expression: "!(\(R.own))"
					},
				]
				if len(Conditions) > 0 {
					matchConditions: Conditions
				}
				variables: [
					{name: "scales", expression: "request.?subResource.orValue('') == 'scale'"},
					{name: "same", expression: "\(UPDATE) && \(_sameButMetadata)"},
					{name: "gone", expression: "\(UPDATE) && has(dyn(oldObject).metadata.deletionTimestamp) && size(dyn(object).metadata.?finalizers.orValue([])) == 0"},
					{name: "unset", expression: (List & {in: list.Concat([Unlisted, Unkeyed, Refused])}).out + ".join(', ')"},
					{name: "held", expression: (List & {in: Held}).out + ".join('; ')"},
					{name: "metadata", expression: (List & {in: Metadata}).out + ".join(', ')"},
					{name: "scaled", expression: (List & {in: Scaled}).out + ".join('; ')"},
					{name: "problems", expression: strings.Join([
						"variables.scales ? variables.scaled",
						"variables.gone ? ''",
						"!variables.same && dyn(object).apiVersion != '\(group)/\(R.version)' ? 'it is written as ' + dyn(object).apiVersion + ', and a project writes it as \(group)/\(R.version)'",
						"[variables.same || variables.unset == '' ? '' : 'a project may not set ' + variables.unset, variables.same ? '' : variables.held, variables.metadata == '' ? '' : 'a project may not set ' + variables.metadata].filter(s, s != '').join('; ')",
					], " : ")
					},
				]
				validations: [{
					expression: "variables.problems == ''"
					message:    "The project cannot use the capability \(capability) on the cluster \(Cluster.name) in this way. Ask \(contact)."
					// A message with a line break in it, or of more than 5 KiB, is
					// not used. A field that a kind takes without a schema can
					// have any name.
					messageExpression: strings.Join([
						"'The project ' + request.namespace + ' cannot use the capability \(capability) on the cluster \(Cluster.name) in this way: '",
						"(size(variables.problems) > 1000 ? variables.problems.substring(0, 1000) + ' ...' : variables.problems).replace('\\n', ' ')",
						json.Marshal(". Ask \(contact)."),
					], " + ")
					reason: "Forbidden"
				}]
			}
		}
		ValidatingAdmissionPolicyBinding: (name): {
			metadata: annotations: WAVE
			spec: {
				policyName: name
				validationActions: ["Deny"]
			}
		}
	}
}
