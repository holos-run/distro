package holos

import (
	"encoding/json"
	"encoding/yaml"
)

// local-path is Rancher's local-path-provisioner and its local-path
// StorageClass: a volume is a directory on one node's disk, and its pod is
// pinned to that node. Every cluster takes it. Where the cluster's storage is
// ceph it is the fallback, not used without a compelling reason, and not the
// default: ceph-rbd is (README.md, "Storage"), and the release manifest gives
// local-path no default annotation. Where the storage is localPath it is the
// default class, and a patch below adds the annotation (Storage,
// components/storage.cue).
//
// vendor/<version>/local-path-storage.yaml is the release's manifest,
// unmodified, for each version a cluster pins (Cluster.pins.localPath); the
// patches below make it fit Talos. v0.0.37's:
// https://raw.githubusercontent.com/rancher/local-path-provisioner/v0.0.37/deploy/local-path-storage.yaml
// sha256:9781b39c24f3f651bd6d6e41b561e04e4904bbdb6d4f8c7a6009df3a702dcd65
let Pins = Cluster.pins.localPath

// The manifest's namespace. The provisioner's helper pods mount the node's
// volume directory as a hostPath, which Talos's baseline Pod Security
// enforcement refuses, so the component labels it privileged (ADR 0001).
LocalPathNamespace: "local-path-storage"

// The volumes' directory on every worker. Talos's /opt, the manifest's
// default, is an overlay; /var is the node's persistent partition. The
// kubelet runs in its own mount namespace and sees little of /var, and it
// checks there that a volume's path exists: for the manifest's hostPath
// volumes (DirectoryOrCreate) it would make a stray directory and pass, and
// for volumeType local it would fail. So the directory is a Talos user volume
// of type directory, which Talos mounts at /var/mnt/<name> and propagates into
// the kubelet. The workers' machine config patch,
// providers/talos/patches/worker.yaml, makes the volume
// local-path-provisioner; this path is /var/mnt/ and that name, and
// holos/rendertest checks that the two agree. /var/mnt itself is read-only
// in the kubelet, so a node without the volume, a control plane or a worker
// generated before the patch, fails the helper pod rather than keep a volume.
LocalPathDir: "/var/mnt/local-path-provisioner"

// offControlPlane keeps a pod off nodes labeled
// node-role.kubernetes.io/control-plane, which Talos sets on every control
// plane: storage has nothing to mount on the node that holds the cluster's
// secrets.
let offControlPlane = {
	nodeAffinity: requiredDuringSchedulingIgnoredDuringExecution: nodeSelectorTerms: [{
		matchExpressions: [{
			key:      "node-role.kubernetes.io/control-plane"
			operator: "DoesNotExist"
		}]
	}]
}

holos: spec: artifacts: [(#FileArtifact & {
	file: "vendor/\(Pins.version)/local-path-storage.yaml"
	patches: [
		{
			target: {kind: "Namespace", name: LocalPathNamespace}
			patch: yaml.Marshal({
				apiVersion: "v1"
				kind:       "Namespace"
				metadata: {
					name: LocalPathNamespace
					labels: "pod-security.kubernetes.io/enforce": "privileged"
				}
			})
		},
		{
			// Every worker's volumes under LocalPathDir. The other keys of the
			// ConfigMap, the helper pod and its scripts, are as released.
			target: {kind: "ConfigMap", name: "local-path-config"}
			patch: yaml.Marshal({
				apiVersion: "v1"
				kind:       "ConfigMap"
				metadata: {
					name:      "local-path-config"
					namespace: LocalPathNamespace
				}
				data: "config.json": json.Indent(json.Marshal({
					nodePathMap: [{
						node: "DEFAULT_PATH_FOR_NON_LISTED_NODES"
						paths: [LocalPathDir]
					}]
				}), "", "  ")
			})
		},
		if Storage.defaultClass == Storage.classes.localPath {
			// The default class, where the cluster's storage is localPath.
			target: {kind: "StorageClass", name: Storage.classes.localPath}
			patch: yaml.Marshal({
				apiVersion: "storage.k8s.io/v1"
				kind:       "StorageClass"
				metadata: {
					name: Storage.classes.localPath
					annotations: "storageclass.kubernetes.io/is-default-class": "true"
				}
			})
		},
		{
			// The provisioner keeps off the control plane. Its helper pods
			// are scheduled to the volume's node by name.
			target: {kind: "Deployment", name: "local-path-provisioner"}
			patch: yaml.Marshal({
				apiVersion: "apps/v1"
				kind:       "Deployment"
				metadata: {
					name:      "local-path-provisioner"
					namespace: LocalPathNamespace
				}
				spec: template: spec: affinity: offControlPlane
			})
		},
	]
}).artifact]
