package holos

import (
	"regexp"
	"strings"
)

// #ProductComponent is what the component of a product,
// components/product-<product>, renders a binding with: one instance per entry
// of the registry (#BindingRegistrations), which gives it the tags project and
// product. It is here, not in that component's directory, because this
// directory is an ancestor of every component, so the next product has the same
// rules without repeating them.
//
// The component fills the two buckets, platform and project, and takes its
// TaskSet's tasks from tasks, below, or a v1alpha6 BuildPlan's artifacts
// from artifacts, and from nowhere else. That is the rule the buckets exist
// for (overview §3), because what a product renders
// decides who may change it. Nothing makes a component use this definition, so
// a component that writes its own tasks or artifacts is a mistake for review
// to catch; within it, the buckets are schema:
//
//   - platform is everything outside the claim's namespace, and what the owner
//     may not change in it: the objects of the platform's Application
//     product-<product>-<claim>, in AppProject platform, rendered to the
//     component's OutputDir.
//   - project is what the owner may change live: the objects of the claim's own
//     Application, in AppProject <claim>, whose one destination is the claim's
//     namespace, rendered into the claim's directory (#ProjectDirectory) and
//     constrained to that namespace, so a product cannot hand an owner another
//     one. It holds only the kinds that AppProject allows of it, #ProjectKinds
//     (manifests.cue) and the product's own projectKinds (products/), so a
//     kind off the list fails at the render rather
//     than failing the claim's whole Application at its sync, and a product
//     cannot put in the owner's hands what lets them grant themselves more
//     than their claim does. The ConfigMap project is the claim's own, and
//     a second one would overwrite it in the directory, as would an object
//     of the claim's own manifests (projectManifests).
//
// An empty bucket renders no tasks or artifact, so a product that renders
// nothing leaves no directory. The platform's Application still points at the OutputDir,
// though, and reports a ComparisonError for a path that does not exist, so a
// product with a binding renders something into platform, as the project
// component renders its ConfigMap for the same reason.
//
// The component's tags default to "", which is how `cue vet ./...` evaluates
// its directory, so its tasks belong under `if ProjectName != ""`, as the
// project component's are. That is also why cue vet cannot see what is in a
// bucket: a refused object fails holos render platform, with exit 1. A component
// that reads claim or values holds the instance in a let, since a literal
// unified with this definition cannot refer to its fields:
//
//	let Read = #ProductComponent & {projectName: ProjectName, productName: ProductName}
//	if ProjectName != "" {holos: spec: tasks: (Read & {
//		platform: ConfigMap: x: data: repo: Read.values.repo.url
//		project: {}
//	}).tasks}
//
// A v1beta1 component's project bucket must be empty: holos v0.108.1
// writes a directory artifact whole, and refuses a v1beta1 artifact path
// that another component declares, or that lies under or over one, and the
// project component writes the claim's directory. A v1beta1 product whose
// project bucket holds an object fails the render with a sentence that says
// so (tasks, below). A product that fills it stays v1alpha6 and takes
// artifacts, as product-planboard does, until the project component and it
// can share the directory.
#ProductComponent: {
	// projectName and productName are the component's tags.
	projectName: string
	productName: string

	// claim, product, binding and values are what the component reads, beside
	// Cluster: the whole claim and product from their collections, and the
	// binding and its values for this product, resolved against the product's
	// schema, by the registry entry (productBindings and bindingValues,
	// collections.cue). cue vet has refused a reference to something that does
	// not exist, so nothing is copied or checked here.
	let ENTRY = "product-\(productName)-\(projectName)"
	claim:   projects[projectName]
	product: products[productName]
	binding: bindings[productBindings[ENTRY].binding]
	values:  bindingValues[ENTRY]

	// Kinds are what the project bucket may hold, by kind: #ProjectKinds and
	// the product's own projectKinds.
	let Kinds = {
		for K, V in #ProjectKinds {(K): V}
		for K, V in product.projectKinds {(K): V}
	}

	platform: #Resources
	project: #Resources & {
		[_]: [_]: metadata: namespace: projectName

		// What the claim's AppProject allows of a product and nothing else:
		// the kinds a claim's own manifests may hold, #ProjectKinds
		// (manifests.cue), and the product's own projectKinds (products/),
		// each from its own API group (Kinds). A kind off both fails here with
		// a sentence, as its apiVersion, and one of another group at its
		// apiVersion's pattern. A product's project bucket is the claim's own
		// Application, as the claim's own manifests are. What a product needs
		// off the list, such as a waypoint's Gateway or a route, goes in the
		// platform bucket (components/product-planboard).
		[KIND=string]: [_]: apiVersion: [
			if Kinds[KIND] == _|_ {"\(KIND) is not a kind product \(productName)'s project bucket may hold: the claim's AppProject allows #ProjectKinds (manifests.cue) and the product's own projectKinds (products/), and \(KIND) is in neither"},
			if Kinds[KIND] != _|_ if Kinds[KIND].group == "" {!~"/"},
			if Kinds[KIND] != _|_ {=~"^\(regexp.QuoteMeta(Kinds[KIND].group))/"},
		][0]

		ConfigMap?: [_]: metadata: name: !="project"
	}

	// Neither bucket may render an object in the claim's namespace of the kind
	// and name of one of the claim's own manifests (projectManifests,
	// manifests.cue): two Applications would take turns at it, or two files of
	// one name would overwrite each other in the claim's directory. One that
	// does fails the render with a sentence naming the claim's file, which
	// conflicts with the object's name.
	for M in projectManifests[projectName] {
		let KIND = M.object.kind
		let OBJ = M.object.metadata.name
		let Taken = "\(M.file): \(KIND) \(OBJ) is the claim's own, and product \(productName) renders one of the same name in the namespace \(projectName); give the claim's another name"
		project: (KIND)?: (OBJ)?: metadata: name: OBJ & Taken
		platform: (KIND)?: (OBJ)?: {
			metadata: namespace?: string
			if metadata.namespace != _|_ {
				if metadata.namespace == projectName {metadata: name: OBJ & Taken}
			}
		}
	}

	// Nor may a workload of the claim's own manifests run as one of the
	// product's ServiceAccounts in the namespace, or carry the labels one of
	// its selectors there selects (#ManifestImpersonation, manifests.cue): a
	// Deployment labelled as the login's oauth2-proxy would join its
	// endpoints. One that does fails the render, the sentence naming the
	// claim's file and the product's object conflicting with a fixed one in
	// the tasks or the artifacts.
	let Impersonation = (#ManifestImpersonation & {
		claim:     projectName
		owner:     "product \(productName)"
		manifests: projectManifests[projectName]
		objects: [
			for B in [platform, project] for K, OS in B for N, O in OS {kind: K, name: N, object: O},
		]
	}).all

	// The buckets' tasks, for a v1beta1 component: resources, slice and
	// deploy for platform (#ResourcesTasks). An object in project, and
	// impersonation, if any, are each a task that is a sentence, which fails
	// the render with it.
	tasks: {
		if len(Impersonation) > 0 {
			impersonation: "the claim's own manifests would pass for the product's objects" & strings.Join(Impersonation, "; ")
		}
		if len([for KIND in platform for O in KIND {O}]) > 0 {
			(#ResourcesTasks & {resources: platform}).tasks
		}
		if len([for KIND in project for O in KIND {O}]) > 0 {
			"project-bucket": "product \(productName) puts objects in the project bucket, which a v1beta1 product cannot render: the project component writes the claim's directory, and holos refuses a second artifact there; keep the component v1alpha6 (components/product.cue)"
		}
	}

	// The buckets' artifacts, for a v1alpha6 component. Each artifact of a
	// BuildPlan writes its intermediate files into one temporary directory
	// (#ResourcesArtifact), so the second names its own file.
	artifacts: [
		if len(Impersonation) > 0 {
			"the claim's own manifests would pass for the product's objects" & strings.Join(Impersonation, "; ")
		},
		if len([for KIND in platform for O in KIND {O}]) > 0 {
			(#ResourcesArtifact & {resources: platform}).artifact
		},
		if len([for KIND in project for O in KIND {O}]) > 0 {
			(#ResourcesArtifact & {
				directory: (#ProjectDirectory & {project: projectName}).path
				generated: "project-resources.yaml"
				resources: project
			}).artifact
		},
	]
}
