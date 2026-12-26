---
name: access-rules
description: Say who may call the services of a project with Istio's AuthorizationPolicy. Use it when a person wants an app of another project, or a block of addresses, to reach a service, or wants to refuse a caller. To find out why a call was refused, use refused-calls.
---

# Access rules

A project is closed to every other project from its start. Its own apps can call each other. An owner opens a
service to a caller with Istio's own `AuthorizationPolicy`
(https://istio.io/latest/docs/reference/config/security/authorization-policy/), within the limits below.

Only the **owners** of a project write these policies. An editor can read them.

**No policy is needed for the two usual cases.** An editor of the calling project asks with `request_access`, and an owner of the
called project approves with `approve_access`, or on the project's page. The platform then writes the policy, named
`platform-approved-...`, and takes it away when the calling project is released. Both tools are of the organization's connector.
`approve_access` also allows a block of addresses, which closes the project's names to every other one. Write one yourself for a `DENY`.

## What do you want?

| You want | Write |
| --- | --- |
| Let an app of another project call a service, or one path of it | An `ALLOW` that names the app ([example](#let-an-app-of-another-project-in)) |
| Let a block of addresses in from outside | An `ALLOW` that names the ingress Gateway and the block ([example](#let-a-block-of-addresses-in)) |
| Keep a caller, a path or an address out | A `DENY` ([example](#keep-somebody-out)) |

**An `ALLOW` opens, and never closes.** Istio adds every `ALLOW` together, and the project's own apps are always let in. To
close something, write a `DENY`, which wins over each `ALLOW`. So put what
belongs together in one rule.

## Before you write one

1. **The Service speaks HTTP**, and says so: its port has a name that starts with `http`, `http2` or `grpc`, or an `appProtocol`.
   A policy at another port does nothing. Ask the platform team when an app of another project has to reach a
   database.
2. **The caller has a `ServiceAccount` of its own**, and its pods name it in `serviceAccountName`. Pods that name none share
   `default`, which a policy may not allow. Ask the owner of the calling project for the names of the project and the
   `ServiceAccount`:

   ```bash
   kubectl -n billing get deployment invoices -o jsonpath='{.spec.template.spec.serviceAccountName}{"\n"}'
   ```

3. An app that runs as a `Workload` cannot be a caller here: the mesh sees the apps of all projects on Agent Substrate as
   one caller.

Ask the person before you write an `ALLOW` or approve. It gives another team's app a way in.

## Let an app of another project in

The app `invoices` of the project `billing` may read one path of the Service `web`:

```yaml
apiVersion: security.istio.io/v1
kind: AuthorizationPolicy
metadata:
  name: allow-billing-invoices
  namespace: my-project
spec:
  targetRefs:
    - group: ""
      kind: Service
      name: web
  action: ALLOW
  rules:
    - from:
        - source:
            principals: ["cluster.local/ns/billing/sa/invoices"]
      to:
        - operation:
            methods: ["GET"]
            paths: ["/api/orders", "/api/orders/*"]
```

The app calls `http://web.my-project.svc.cluster.local`. Leave `to` out to let it call every path.

## Let a block of addresses in

A call from outside comes in through the ingress Gateway, which carries everybody. So the policy names the Gateway together
with the addresses. Ask the person for the block of their network:

```yaml
apiVersion: security.istio.io/v1
kind: AuthorizationPolicy
metadata:
  name: allow-office
  namespace: my-project
spec:
  targetRefs:
    - group: ""
      kind: Service
      name: web
  action: ALLOW
  rules:
    - from:
        - source:
            principals: ["cluster.local/ns/istio-ingress/sa/ingress-gateway"]
            remoteIpBlocks: ["<the office's block>"]
```

The platform team makes the way from outside to the Service. An app
behind the platform's sign-in is open to the Gateway already, so keep addresses out of it with a `DENY`.

## Keep somebody out

The app behind the sign-in answers one block of addresses, and no other. The Service is `signin`, the sign-in proxy:

```yaml
apiVersion: security.istio.io/v1
kind: AuthorizationPolicy
metadata:
  name: only-the-office
  namespace: my-project
spec:
  targetRefs:
    - group: ""
      kind: Service
      name: signin
  action: DENY
  rules:
    - from:
        - source:
            principals: ["cluster.local/ns/istio-ingress/sa/ingress-gateway"]
            notRemoteIpBlocks: ["<the office's block>"]
```

## See that it holds

The first policy makes the project's waypoint, a proxy of the mesh in front of the Service. **The policy starts to hold when the
waypoint is ready**, some 30 seconds later. Until then the project stays as it was: closed to other projects, and
a `DENY` does not hold yet.

```bash
kubectl get namespace my-project -o jsonpath='{.metadata.annotations.holos\.run/waypoint}{"\n"}'
kubectl -n my-project get authorizationpolicy allow-billing-invoices -o jsonpath='{.status.conditions}{"\n"}'
```

| The annotation says | What it means |
| --- | --- |
| nothing | No Service with an HTTP port has a policy. Look at the port's name, and at the name in `targetRefs` |
| `Starting: ...` | Wait |
| `Ready: web` | The policies at `web` hold |
| `NotReady: ...` | The waypoint does not answer, so no call reaches the Services that it names. Tell the platform team |

The `status` of the policy says whether Istio found the Service.

Then make a call as the caller. A refused call answers `403` with `RBAC: access denied`, or closes the connection when the
Service has no waypoint. Try one that must be refused too. A **changed** policy can need 45 seconds, and answers can differ from
call to call until then. The capability `refused-calls` shows who called and which rule refused it.

## What an owner may write

| Field | Rule |
| --- | --- |
| `targetRefs` | Required. A Service of the project (`group: ""`, `kind: Service`), or its waypoint (`group: gateway.networking.k8s.io`, `kind: Gateway`, `name: waypoint`), which stands for each Service that speaks HTTP. No `selector` |
| `action` | `ALLOW` or `DENY`. Without it, it is `ALLOW` |
| `rules[].from[].source` | `principals`, `notPrincipals`, `namespaces`, `notNamespaces`, `remoteIpBlocks`, `notRemoteIpBlocks`. Not `ipBlocks`, which sees the address of a proxy |
| `rules[].to[].operation` | Free: `paths`, `methods`, `hosts`, `ports` and their `not` forms. A port is the Service's |
| `rules[].when[].key` | `request.headers[<name>]` alone. The caller writes its headers, so they prove nothing |

And in an `ALLOW`:

- Each rule has a `from`, and each source has `principals`: the project and the `ServiceAccount` in full, with no `*`, and not
  `default`.
- `remoteIpBlocks` goes with the ingress Gateway as the one principal, and the Gateway goes with `remoteIpBlocks`. A pod can write any
  address in a header, so a block says nothing about another caller.
- A block is at most a `/20` for IPv4 and a `/48` for IPv6, or what the platform team set. A refusal says the limit.
- A service behind the platform's sign-in does not open to another project, and neither does the waypoint of such a project. Make
  a second Service for the calls of apps, with other pods.

A `DENY` has none of these limits.

Names that begin with `platform-`, and `refuse-other-projects`, `signin` and `signin-upstream`, are the platform's. Nobody in
the project changes or deletes those policies.

A refusal says what to write instead. Tell the person, and do not look for a way around it.

## Keep it in Git

The project's repository can hold a policy, under the same rules. In a production project it is the only way.

## Take one away

```bash
kubectl -n my-project delete authorizationpolicy allow-billing-invoices
```

The caller is out within 45 seconds. Delete an `ALLOW` that you wrote when the calling project
ends: another team could claim a project with the same name later.
