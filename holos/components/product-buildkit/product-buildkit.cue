package holos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"list"
	"strings"
)

// product-buildkit renders one binding of the builder product
// (products/buildkit.cue), as the component product-buildkit-<project>: the
// registry adds one per binding (#BindingRegistrations), a cluster takes the
// ones whose claim lands on it and whose components it names (clusterBindings),
// and argocd-apps gives each an Application in the platform AppProject
// (#ProductComponent, components/product.cue).
//
// The builder is buildkitd as one actor, buildkitd, in the claim's atespace, of
// Substrate's microVM class: a Kata guest on Cloud Hypervisor with a kernel of
// its own. README.md, The builder, has why each part is as it is; in short:
//
//   - buildkitd runs as root in the guest, with the default capabilities and
//     SETUID, SETGID and SETFCAP, which an ActorTemplate may add, and not
//     SYS_ADMIN, which it may not. Without SYS_ADMIN root cannot mount, so the
//     container's root, which may write its children's ID maps, starts
//     buildkitd in a user namespace of its own, uid and gid 0 to 65535 mapped
//     to themselves, with a mount and a cgroup namespace, where it may mount.
//     That is the OCI worker's rootless mode, with
//     --oci-worker-no-process-sandbox, which BuildKit allows only there.
//   - The cache is in the guest's root file system, which is the microvm
//     node's disk, and buildkitd's garbage collection holds it to
//     Builder.cache, below. The template's snapshots keep volumes alone, and
//     the builder's one volume is empty (Builder.state), so a suspend keeps
//     nothing and the cache never reaches RustFS: a
//     builder that was suspended boots cold, with no cache. Nothing suspends
//     it but a move to a new template (the hook, below) or an operator.
//   - A client reaches buildkitd's gRPC on 1234 through atenet-router, with
//     kubectl ate proxy, and holds the registry credential itself: BuildKit
//     asks the client for each push's token, so the robot's credential never
//     enters the guest.
//   - The egress policy lets the guest reach the cluster's Quay and nothing
//     else, by TLS passthrough, and the guest verifies Quay with the cluster's
//     private root, which the hook reads from the private-ca ConfigMap, since
//     the root is not in git, and gives the template in its environment.
//
// Everything is in the platform bucket, since none of it is the owner's to
// change in git:
//
//   - the claim's public Quay repository buildkit, which the image is copied
//     into and atelet pulls from anonymously, and the private buildkit-check,
//     which the check pushes to;
//   - a Sync hook that makes the template, the actor and its egress policy
//     through Substrate's API, since none is a Kubernetes object, on every
//     sync (#AteAPIJob, components/ate-api-job.cue);
//   - a ConfigMap beside the hook that nothing reads, which carries the hook's
//     revision, so a change to the hook is a difference and the automated sync
//     runs it.
//
// The robot the clients push with is the claim's Organization's
// (#Product.pushRobot, products/products.cue), which components/project
// renders.

// ProjectName and ProductName are the binding this instance renders, the
// parameters its registry entry passes. Without them, as `cue vet ./...`
// evaluates this directory, each is empty and the instance renders nothing.
ProjectName: string | *"" @tag(project)
ProductName: string | *"" @tag(product)

// Builder is what the builder is, for the template, the hook and README.md.
let Builder = {
	// actor is the actor's name in the claim's atespace.
	actor: "buildkitd"
	// port is buildkitd's gRPC, plain inside the guest: the router's mutual
	// TLS and the CONNECT tunnel are around it.
	port: 1234
	// debugPort is buildkitd's debug server, whose /debug/vars is the wakeup
	// probe.
	debugPort: 8080
	// root is buildkitd's state and cache, in the guest's root file system.
	root: "/var/lib/buildkit"
	// state is an empty durable directory, the template's one volume:
	// Substrate refuses a snapshot of volumes alone from an actor that has
	// none, and crashes it, so a suspend would crash a builder without it.
	// Nothing is written there, so a suspend keeps nothing.
	state: "/var/lib/builder-state"
	// config is the directory the start script writes buildkitd's
	// configuration and the private root into.
	config: "/etc/buildkit"
	// cache is buildkitd's garbage collection, which bounds the cache on the
	// node's disk: at most maxUsedSpace, and less where the disk would keep
	// less than minFreeSpace free. The microvm nodes have 200 GiB each.
	cache: {
		maxUsedSpace:  "40GB"
		minFreeSpace:  "40GB"
		reservedSpace: "4GB"
	}
	// resources are the actor's: the guest is booted at this size.
	resources: limits: {cpuMillicores: 4000, memoryBytes: 8589934592}
}

if ProjectName != "" {
	let Read = #ProductComponent & {projectName: ProjectName, productName: ProductName}

	// CLAIM is the claim's name, and also the binding's entry in
	// productVariants (collections.cue): the claim's name where the cluster's
	// registry is quay, and otherwise a conflict with a sentence naming the
	// product, the claim and the cluster. It is also refused, with a sentence,
	// on a cluster that does not run the microVM class, whose pool the template
	// selects.
	let MicroVM = list.Contains(Cluster.sandboxClasses, "microvm")
	let CLAIM = ProjectName & productVariants[Cluster.name]["product-\(ProductName)-\(ProjectName)"] & [
		if !MicroVM {"product \(ProductName), bound to claim \(ProjectName), runs in the microVM class, which cluster \(Cluster.name) does not run: its sandboxClasses are \(strings.Join(Cluster.sandboxClasses, ", ")) (clusters.cue)"},
		ProjectName,
	][0]
	let Labels = {"holos.run/project": CLAIM}

	let Image = "\(Quay.host)/\(CLAIM)/buildkit@\(Cluster.pins.buildkit.digest)"
	let ActorRef = {atespace: CLAIM, name: Builder.actor}

	// Config is buildkitd.toml: the OCI worker's garbage collection, and the
	// private root for the cluster's Quay. containerd's worker is off, as the
	// guest has none.
	let Config = """
		[worker.oci]
		  gc = true
		  maxUsedSpace = "\(Builder.cache.maxUsedSpace)"
		  minFreeSpace = "\(Builder.cache.minFreeSpace)"
		  reservedSpace = "\(Builder.cache.reservedSpace)"
		[worker.containerd]
		  enabled = false
		[registry."\(Quay.host)"]
		  ca = ["\(Builder.config)/private-ca.pem"]

		"""

	// StartScript is the container's. It waits for the guest's CRNG first
	// (README.md, The microVM class). Then it starts unshare, which makes a
	// user, a mount and a cgroup namespace and waits on a FIFO; once unshare
	// is in its own user namespace, the container's root, which holds
	// SETUID, SETGID and SETFCAP in the guest's, writes the namespace's ID
	// maps, uid and gid 0 to 65535 to themselves (mapping uid 0 takes
	// SETFCAP), and opens the FIFO. In the namespace, root may mount: cgroup2
	// over /sys/fs/cgroup, which the guest's container does not have and runc
	// needs, and whatever the OCI worker mounts for a build step. buildkitd's
	// exit is the container's.
	let StartScript = """
		set -eu
		head -c 1 /dev/random >/dev/null
		mkdir -p \(Builder.config)
		printf '%s\\n' "$PRIVATE_CA" >\(Builder.config)/private-ca.pem
		printf '%s' "$BUILDKITD_TOML" >\(Builder.config)/buildkitd.toml
		mkfifo /tmp/userns
		unshare --user --mount --cgroup --propagation private sh -c '
		  read _ </tmp/userns
		  mount -t cgroup2 cgroup2 /sys/fs/cgroup
		  exec buildkitd --config \(Builder.config)/buildkitd.toml --root \(Builder.root) \\
		    --oci-worker-rootless --oci-worker-no-process-sandbox --oci-worker-net=host \\
		    --addr tcp://0.0.0.0:\(Builder.port) --debugaddr 0.0.0.0:\(Builder.debugPort)' &
		pid=$!
		while [ "$(readlink /proc/$pid/ns/user)" = "$(readlink /proc/self/ns/user)" ]; do sleep 0.05; done
		echo '0 0 65536' >/proc/$pid/uid_map
		echo '0 0 65536' >/proc/$pid/gid_map
		echo go >/tmp/userns
		wait $pid
		"""

	// TemplateSpec is the ActorTemplate but for its metadata. It selects the
	// microVM class's pool by its label, never no pool, since a template that
	// selects none may have a snapshot cut on the gVisor pool (README.md, The
	// microVM class). PRIVATE_CA is a placeholder the hook replaces with the
	// root it reads, as JSON.
	let TemplateSpec = {
		workerSelector: matchLabels: Substrate.microvm.workerPool.labels
		containers: [{
			name:  "buildkitd"
			image: Image
			command: ["/bin/sh", "-c", StartScript]
			env: [
				{name: "PRIVATE_CA", value: "@@PRIVATE_CA@@"},
				{name: "BUILDKITD_TOML", value: Config},
			]
			securityContext: capabilities: add: ["SETUID", "SETGID", "SETFCAP"]
			volumeMounts: [{name: "state", mountPath: Builder.state}]
			wakeupProbe: {
				httpGet: {path: "/debug/vars", port: Builder.debugPort}
				timeoutSeconds: 120
			}
		}]
		volumes: [{name: "state", durableDir: {}}]
		resources: Builder.resources
		snapshotConfig: {
			preferredFidelity: "SNAPSHOT_FIDELITY_VOLUMES"
			goldenSnapshotConfig: mode: "GOLDEN_SNAPSHOT_MODE_DISABLED"
		}
	}

	// Template is the template's name but for the root's hash, which the hook
	// appends: the image's digest, to read, and a hash of the whole spec,
	// because a template is immutable.
	let Digest12 = strings.SliceRunes(strings.TrimPrefix(Cluster.pins.buildkit.digest, "sha256:"), 0, 12)
	let Spec8 = strings.SliceRunes(hex.Encode(sha256.Sum256(json.Marshal(TemplateSpec))), 0, 8)
	let Template = "\(Builder.actor)-\(Digest12)-\(Spec8)"

	// EgressRules are the builder's whole egress: the cluster's Quay, by TLS
	// passthrough, so the guest verifies Quay with the private root and sends
	// its own token. No credential is injected: the egress gateway does not
	// trust the private root, and Quay's registry API takes nothing but its
	// own bearer tokens, which injection would replace (README.md, The
	// builder).
	let EgressRules = [{
		tlsPassthrough: {
			hostnames: [Quay.host]
			ports: numbers: [443]
		}
	}]

	// JobEnv is HookScript's. @@TEMPLATE@@ and @@PRIVATE_CA@@ are what the
	// script replaces; those with a %s are printf formats, for what only the
	// API knows, the uid and version an update must name.
	let JobEnv = [
		{name: "TEMPLATE_PREFIX", value: Template},
		{name: "ACTOR_REF", value: json.Marshal({actor: ActorRef})},
		{name: "POLICY_REF", value: json.Marshal({actor: ActorRef, name: "default"})},
		{name: "LIST_TEMPLATES", value: json.Marshal({atespace: CLAIM, options: pageSize: 1000})},
		{name: "CREATE_TEMPLATE", value: json.Marshal({actorTemplate: TemplateSpec & {metadata: {atespace: CLAIM, name: "@@TEMPLATE@@"}}})},
		{name: "CREATE_ACTOR", value: json.Marshal({actor: {metadata: ActorRef, actorTemplate: {atespace: CLAIM, name: "@@TEMPLATE@@"}}})},
		{name: "UPDATE_ACTOR", value: json.Marshal({actor: {metadata: ActorRef & {uid: "%s", version: "%s"}, actorTemplate: {atespace: CLAIM, name: "@@TEMPLATE@@"}}})},
		{name: "CREATE_POLICY", value: json.Marshal({actor: ActorRef, egressPolicy: {metadata: {atespace: CLAIM, name: "default"}, rules: EgressRules}})},
		{name: "UPDATE_POLICY", value: json.Marshal({actor: ActorRef, egressPolicy: {metadata: {atespace: CLAIM, name: "default", uid: "%s", version: "%s"}, rules: EgressRules}})},
		{name: "DELETE_TEMPLATE", value: json.Marshal({actorTemplate: {atespace: CLAIM, name: "%s"}})},
		{name: "PRIVATE_CA", valueFrom: configMapKeyRef: {name: PrivateCA.bundle, key: PrivateCA.bundleKey}},
	]

	// HookScript is the hook's, Planboard's (components/product-planboard)
	// with the root: the template's name ends in the first eight hex digits
	// of the root's sha256, so a new root is a new template, and the root goes
	// into the template as a JSON string. Every step can run again. A crashed
	// actor is reverted first; an actor on another template is suspended,
	// which keeps nothing of it, and moved; the egress policy is written on
	// every sync; and the templates with this component's shape of name,
	// buildkitd-<hex12>-<hex8>-<hex8>, but the current are deleted, so that
	// shape is the hook's alone. grpcurl exits with 64 plus the gRPC status, so
	// 69 is NotFound and 70 AlreadyExists.
	let HookScript = """
		set -eu
		ATE_TOKEN=$(cat \(Substrate.atespaceSetup.dir)/token)
		export ATE_TOKEN

		rpc() {
		  grpcurl -cacert \(Substrate.atespaceSetup.dir)/ca.pem -max-time 60 \\
		    -expand-headers -H 'authorization: Bearer ${ATE_TOKEN}' \\
		    -d "$2" \(Substrate.api.host):\(Substrate.api.port) \(Substrate.api.service)/"$1"
		}

		uid() { printf '%s\\n' "$1" | sed -n 's/.*"uid": *"\\([^"]*\\)".*/\\1/p' | head -n 1; }
		version() { printf '%s\\n' "$1" | sed -n 's/.*"version": *"\\([0-9]*\\)".*/\\1/p' | head -n 1; }
		state() { printf '%s\\n' "$1" | sed -n 's/.*"state": *"ACTOR_STATE_\\([A-Z]*\\)".*/\\1/p' | head -n 1; }
		template() { printf '%s\\n' "$1" | sed -n '/"actorTemplate": *{/,/}/s/.*"name": *"\\([^"]*\\)".*/\\1/p' | head -n 1; }

		# The root as a JSON string's content, and the template's name.
		CA_JSON=$(printf '%s\\n' "$PRIVATE_CA" | awk '{printf "%s\\\\n", $0}')
		TEMPLATE="$TEMPLATE_PREFIX-$(printf '%s\\n' "$PRIVATE_CA" | sha256sum | cut -c1-8)"
		export CA_JSON TEMPLATE
		subst() {
		  printf '%s\\n' "$1" | awk '
		    function rep(s, k, v,   i, out) {
		      out = ""
		      while ((i = index(s, k)) > 0) { out = out substr(s, 1, i - 1) v; s = substr(s, i + length(k)) }
		      return out s
		    }
		    { print rep(rep($0, "@@TEMPLATE@@", ENVIRON["TEMPLATE"]), "@@PRIVATE_CA@@", ENVIRON["CA_JSON"]) }'
		}

		status=0
		rpc CreateActorTemplate "$(subst "$CREATE_TEMPLATE")" >/dev/null || status=$?
		case "$status" in
		0) echo "template $TEMPLATE: created" ;;
		70) echo "template $TEMPLATE: already exists" ;;
		*) exit "$status" ;;
		esac

		status=0
		actor=$(rpc GetActor "$ACTOR_REF") || status=$?
		case "$status" in
		0)
		  if [ "$(state "$actor")" = CRASHED ]; then
		    rpc RevertActor "$ACTOR_REF" >/dev/null
		    actor=$(rpc GetActor "$ACTOR_REF")
		    echo "actor: reverted from CRASHED"
		  fi
		  current=$(template "$actor")
		  if [ "$current" = "$TEMPLATE" ]; then
		    echo "actor: on $TEMPLATE"
		  else
		    if [ "$(state "$actor")" != SUSPENDED ]; then
		      rpc SuspendActor "$ACTOR_REF" >/dev/null
		    fi
		    actor=$(rpc GetActor "$ACTOR_REF")
		    rpc UpdateActor "$(printf "$(subst "$UPDATE_ACTOR")" "$(uid "$actor")" "$(version "$actor")")" >/dev/null
		    echo "actor: moved from $current to $TEMPLATE"
		  fi
		  ;;
		69)
		  rpc CreateActor "$(subst "$CREATE_ACTOR")" >/dev/null
		  echo "actor: created on $TEMPLATE"
		  ;;
		*) exit "$status" ;;
		esac

		status=0
		policy=$(rpc GetActorEgressPolicy "$POLICY_REF") || status=$?
		case "$status" in
		0)
		  rpc UpdateActorEgressPolicy "$(printf "$UPDATE_POLICY" "$(uid "$policy")" "$(version "$policy")")" >/dev/null
		  echo "egress policy: updated"
		  ;;
		69)
		  rpc CreateActorEgressPolicy "$CREATE_POLICY" >/dev/null
		  echo "egress policy: created"
		  ;;
		*) exit "$status" ;;
		esac

		templates=$(rpc ListActorTemplates "$LIST_TEMPLATES")
		for old in $(printf '%s\\n' "$templates" | sed -n 's/.*"name": *"\\(\(Builder.actor)-[0-9a-f]\\{12\\}-[0-9a-f]\\{8\\}-[0-9a-f]\\{8\\}\\)".*/\\1/p'); do
		  [ "$old" != "$TEMPLATE" ] || continue
		  status=0
		  rpc DeleteActorTemplate "$(printf "$DELETE_TEMPLATE" "$old")" >/dev/null || status=$?
		  case "$status" in
		  0) echo "template $old: deleted" ;;
		  69) echo "template $old: already gone" ;;
		  *) exit "$status" ;;
		  esac
		done
		"""

	// Hook is held here because two objects read it, the Job and its ConfigMap.
	let Hook = #AteAPIJob & {
		labels: Labels
		script: HookScript
		env:    JobEnv
	}

	holos: spec: artifacts: (Read & {
		platform: {
			// Public, so atelet pulls with no pull secret, as demo/echo is. Orphan,
			// as the claim's Organization is, so removing the binding leaves the
			// image in Quay.
			Repository: buildkit: {
				metadata: {
					namespace: CLAIM
					labels:    Labels
				}
				spec: {
					name:            "buildkit"
					organizationRef: CLAIM
					visibility:      "public"
					description:     "BuildKit's buildkitd, which the builder actor runs."
					deletionPolicy:  "Orphan"
					credentialsSecretRef: name: Quay.credentials.controller
				}
			}

			// What the README's check builds and pushes, private. The robot has
			// write on every repository of the organization but cannot make
			// one, so a push goes to a repository that exists, and whatever
			// the builder makes for real has its repository rendered by the
			// item that builds it.
			Repository: "buildkit-check": {
				metadata: {
					namespace: CLAIM
					labels:    Labels
				}
				spec: {
					name:            "buildkit-check"
					organizationRef: CLAIM
					visibility:      "private"
					description:     "The image the builder's check pushes (README.md, The builder)."
					deletionPolicy:  "Orphan"
					credentialsSecretRef: name: Quay.credentials.controller
				}
			}

			// #AteAPIJob holds where it runs, under what credential, and why, and
			// what a failure does. A claim's name can be 54 characters, which
			// here fits a Job's 63.
			Job: "buildkit-\(CLAIM)": Hook.job & {metadata: name: strings.MaxRunes(63)}

			// Compared, with no hook annotation, so that a change to the hook is
			// a difference and the automated sync runs it. A new root is not:
			// after the root is renewed, sync the Application by hand (README.md,
			// The builder).
			ConfigMap: "buildkit-\(CLAIM)": {
				metadata: {
					namespace: Substrate.namespace
					labels:    Labels
				}
				data: {
					templatePrefix: Template
					job:            Hook.revision
				}
			}
		}
		project: {}
	}).artifacts
}
