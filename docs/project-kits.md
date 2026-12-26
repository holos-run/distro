---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Set up a project when it turns a capability on

This page is for a platform engineer. It says how to give each project that uses a
capability what the capability's controller needs there, with no change in Git for each
project.

Some controllers need something in every project that they serve. kagent, for example,
needs a `RoleBinding` in the project, a worker pool, a `Harness`, and the project on a list
that it reads. The set of these is the capability's **kit**. When an owner turns the
capability on, in the console, the program `capabilities-projects` puts the kit in the
project. It holds for a project that is claimed in Git and for one that is claimed in the
console.

## What a project gets, and when

| The project | What happens |
| --- | --- |
| Turns the capability on, and may use it | The program makes the kit's objects in their order, then puts the project on the list |
| Turns it off | Nothing goes. The capability's admission rule ([Hand an upstream kind to projects](upstream-kinds.md)) refuses each new object and each change, so what the project made is frozen |
| Is released from the cluster | It stays on the list, with the value that the kit has for a released project |
| Is deleted | The project goes off the list when the last of its objects is gone. Then the kit's own objects go |

The program asks the same question as the admission rule: is the capability available to
the project, and is it enabled. It never takes over an object that somebody else made.
When an object of a kit already exists without its labels, the project waits, and the log says
why.

## Write a kit

The kit is data in the component that runs the capability's controller:

```cue
Capabilities: projects: kits: widgets: {
	objects: [{
		resource: "rolebindings"
		object: {
			metadata: name: "widget-controller"
			roleRef: name:  "widget-controller-project"
			subjects: [{name: "widget-controller", namespace: "widgets"}]
		}
	}, {
		resource: "widgetpools"
		object: {
			apiVersion: "example.com/v1"
			kind:       "WidgetPool"
			metadata: {name: "default", namespace: "$(project)"}
			spec: size: 1
		}
	}]
	last: [{apiVersion: "example.com/v1", kind: "Widget", resource: "widgets"}]
	list: {
		namespace: "widgets"
		name:      "widget-namespaces"
		key:       "namespaces.yaml"
		field:     "namespaces"
		value: ["/projects/$(project)/roles/owner"]
		released: []
	}
}
```

- `$(project)` is the project's name. An object outside the project's namespace has it in
  its own name.
- Put the `RoleBinding` first. A controller that finds a project on its list without
  its rights cannot work there.
- `last` are the kinds that the controller cleans up after. The `RoleBinding` stays until
  they are gone from a project that is deleted.
- `except` leaves out the projects whose objects Git has.
- `each` makes an object once for each object of a kind that the project has, such as a route for each server. Name the
  kind, a `field` and its `value`, and write `$(name)` for the name. Such an object is outside the project. It comes
  and goes within a minute of the other one.
- `trustBundle` puts the certificates of a `ClusterTrustBundle` in one key of a `ConfigMap` in the project, and keeps
  them current. The `ConfigMap` stays when Git no longer has it.
- The controller has to follow the list without a restart, or `list.restart` names its
  Deployment (below).

### A controller that reads its projects at its start

Some controllers read names with commas between them from an environment variable, and
read it once. ToolHive's operator does. For such a controller, use `names` and `restart`
in the list:

```cue
list: {
	namespace: "widgets"
	name:      "widget-namespaces"
	key:       "WATCH_NAMESPACE"
	names: always: ["widgets"]
	restart: "widget-controller"
}
```

- `always` are the names that stay on the list whatever the projects do. Many
  controllers take an empty list for the whole cluster, so it needs one name.
- A project is on the list only while each of its objects with `hold`, such as its
  `RoleBinding`, is there. When somebody deletes the `RoleBinding`, the program makes it again.
- `restart` is a Deployment in the namespace of the list. When the list changes, the
  program sets the annotation `capabilities.holos.run/list` on its pods, and may change
  nothing else of it. Make sure that a restart does not stop what the projects run.
- The ConfigMap is not in Git, and the controller must start without it. Give it a
  first `envFrom` with a ConfigMap in Git that has the names of `always`, and the
  program's as the second, with `optional: true`. The last one wins.

`#CapabilityKit` in `holos/components/capability-kits.cue` has every field.

## What the program may do

It gives another program its rights in a project, so it is a program apart, in a
namespace of its own that nobody can reach. RBAC lets it bind the roles that the kits name,
and no other. An admission rule for this one user, `capabilities-projects`, lets it write
only the objects that the kits name, only in the namespace of a project or where the kit
says, and with only the subject that the kit names. Both follow from the kits, so a new
kit needs no change to them.

The controller's component needs one more thing: `#KitListRights`, the program's `Role` for
the list's `ConfigMap`, and for the Deployment of `restart`, in the controller's namespace.

## Turn it on

The image is private, so the cluster needs the component `capabilities` and its Quay. Set
`capabilities: projects` in `holos/pins/<cluster>.cue`. The component of the site renders
the program from `Capabilities.projects`.

The pod of the program has the annotation `capabilities.holos.run/kits`, the hash of all
kits. Keep it in the site's component. The program looks at a capability when its
`Capability` or a project changes, and not when the file of the kits does. Argo CD makes a
new `Capability` up to a minute before the kubelet brings the new file, and the program
finds no kit for it then. The hash starts the program again with the new file.

## Check it

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n capabilities-projects logs deploy/capabilities-projects
kubectl get rolebindings -A -l capabilities.holos.run/kit   # the projects with a kit
```

The log has one line for each project that got a kit, each change of a list, and each
project that waits, with the reason.

When no project has the kit of a new capability, and the log does not name it, the
program read its kits too early. Start it again:

```sh
kubectl -n capabilities-projects rollout restart deploy/capabilities-projects
```
