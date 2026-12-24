package holos

// MaintenanceWindows names the kind of the capability maintenance-windows, the
// example of a capability that a platform team builds
// (docs/your-own-capability.md, the Capability_Catalog planning project): a
// project says when its app may be interrupted, and gets a ConfigMap that says
// so. It teaches the parts of a capability and does nothing else, so nothing on
// the cluster acts on a window.
//
// The parts, and where each is:
//
//   - the kind, KRO's right to it, the roles of a project's people and the
//     admission rule: the component, components/maintenance-windows;
//   - the entry in kro-crd-guard, without which KRO cannot make the kind's
//     CRD: KRO.teamCRDs, below;
//   - what the capability is, for people and for Claude:
//     maintenance-windows.cue of the module's root, with its SKILL.md;
//   - who may use it on a cluster: providers.holosAPI.capabilities of the
//     cluster (clusters.cue).
//
// The broker's rights to list the kind and to count it, and the right to write
// it for a form, come from providers.holosAPI.capabilities (HolosBroker,
// PlatformAuthenticator.formChanges), so nothing here gives them.
MaintenanceWindows: {
	enabled: Takes["maintenance-windows"]

	// capability is the Capability's ID.
	capability: "maintenance-windows"

	group:      "example.holos.run"
	version:    "v1alpha1"
	kind:       "MaintenanceWindow"
	plural:     "maintenancewindows"
	definition: "maintenance-windows"
	crd:        "\(plural).\(group)"
}

if MaintenanceWindows.enabled {
	KRO: teamCRDs: (MaintenanceWindows.crd): true
}
