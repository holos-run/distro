package holos

import "packages.holos.run/artifacts"

// _Artifacts is the one call of the metapackage, on every cluster with the Holos API.
// The platform gives it what it knows of the cluster (Packages.artifacts,
// components/packages.cue). Add here what only you know. Keep the name _Artifacts, since
// the distro reads from it which packages are on.
_Artifacts: {
	if HolosAPI.enabled {
		artifacts.#MetaPackage & {config: Packages.artifacts}
	}
}

// KRO may make the kind StaticSite.
if Takes["static-sites"] {
	KRO: artifacts.#MetaPackage.components."static-sites".platform.kro
}
