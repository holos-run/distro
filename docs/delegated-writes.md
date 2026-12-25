# Delegated writes: bindings, the report and the runbook

This page is for a platform team whose cluster takes delegated writes from
the Holos Console. It covers what a role bound to a person does to
delegated writes, how to answer "who made this", and which side owns each
way delegated writes can stop.

A delegated write goes like this:

1. A person asks the console for one object.
2. The console signs a delegation record that names the person and the
   object.
3. The platform broker presents the record to the cluster's authenticator.
4. The authenticator verifies the record and impersonates the person.
5. The API server checks the write as that person, and its audit log names
   both the authenticator's account and the person.

`holos/README.md`, section "Delegated writes", is the reference for the
parts. [The platform broker](platform-broker.md) says how to install,
operate and uninstall the broker.

## Roles bound to a person

Kubernetes RBAC lets you bind a role to a user, such as
`User oidc:jane@example.com`, and Holos does not stop you. Know what such a
binding does to delegated writes.

A delegated write is made as the person, with the one group of the project
the record is for. RBAC adds up every role bound to the person or the group.
So a role bound directly to the person applies to every delegated write
made as them, in every project, as well as to their own kubectl. The
admission policies still pair the person with the project and bind the
record to one object. The role, though, reaches whatever else it grants.

To keep a delegated write limited to its project, bind roles to groups.

The broker can report bindings to a person. holos-authenticator's Go
package `go.holos.run/authenticator/delegated` has `ListUserBindings`, which
lists every binding with a `User` subject named `oidc:<email>`. It only
reports them. To list them by hand:

```bash
kubectl get clusterrolebindings,rolebindings -A -o json \
  | jq -r '.items[] | select(any(.subjects[]?; .kind == "User" and (.name | startswith("oidc:")))) | "\(.kind) \(.metadata.namespace // "") \(.metadata.name)"'
```

## Who made this

Every object a delegated write applies carries the annotation
`delegated.holos.run/request-id`, the id of the request the person made in
the console.

1. Read the annotation:

   ```bash
   kubectl -n <project> get <kind> <name> -o jsonpath='{.metadata.annotations.delegated\.holos\.run/request-id}{"\n"}'
   ```

2. Find the API server's audit events with that id. On Talos the audit log
   is `/var/log/audit/kube/` on each control plane node, read with
   `talosctl read`. In each event:
   - `user` is one of the impersonator accounts:
     `system:serviceaccount:seabank-authenticator:delegated-writes` for a
     contract write or delete, `delegated-first-write` for the claim of a
     project, `delegated-form-writes` for a change that the person filled in in
     a form of the console or an object that they deleted there, or
     `delegated-site-writes` for a static site that they shared or deleted;
   - `impersonatedUser.username` is the person, `oidc:<email>`;
   - `impersonatedUser.extra` holds the record's project, kind, name and
     request id. For the two form accounts it holds the purpose too:
     `form-write` or `object-delete`.
3. Ask the console's staff for the request by its id. The console keeps
   every request, the person who made it, and the cluster's answer. The
   console's runbook, section 13, shows the query.

Talos keeps about 1 GiB of rotated audit files on each control plane node.
On a busy cluster that is days, not weeks. If "who made this" must be
answerable weeks later, ship the audit logs off the cluster.

A change of a form leaves an annotation only on an object that it made,
`console.holos.run/request-id`. For every other one, find the audit events of the
object with `user` one of the two form accounts.

## Changes that people make with a form

An owner or an editor of a project can change what a capability made with a form
of the console, such as sharing a static site. The platform team decides which
forms there are: they are in the `Capability` objects of the cluster
(`providers.holosAPI.capabilities`).

- The broker takes a change only when the cluster's own `Capability` has the
  form, and the form has the field.
- An admission policy, `delegated-form-writers`, refuses it when the person is no
  longer an owner or an editor of the project.
- Whether the project may use the capability is for the kind's own admission rule
  to say, as for
  every other write ([Capabilities of a project](project-capabilities.md)).
- The person needs the right to write the kind in their project, as with
  `kubectl`.
- A form creates and changes objects. It never deletes one.

## Objects that people delete in the console

An owner or an editor of a project can delete one object of a capability in the
console, such as a database. An owner who turns a capability off can delete what
still runs with it in the same step. A capability that is off does not stop a
delete: only a new object and a change need it on.

- The record has a purpose of its own, `object-delete`, and names one object. The
  same two Backends take it. An admission policy, `delegated-form-writes`, lets it
  delete that object and do nothing else, and lets the record of a form delete
  nothing. There is no delete of every object of a kind.
- The broker deletes the object with the UID that the person saw. An object of the
  same name that was made since stays.
- The person needs the right to delete the kind in their project, as with
  `kubectl`. The broker has no such right of its own.
- The kinds are those that the list of a capability shows in the console
  (`PlatformAuthenticator.formChanges.deletes`,
  `holos/components/holos-authenticator.cue`). An owner alone deletes a contract
  kind, such as a Postgres `Cluster`, a `TemporalNamespace` or a
  `PreviewRepository`. A tool server is not there yet, since a project's people
  have no right to write one.
- The console offers no delete of an object that Argo CD or another object makes
  again. It names the Git repository or the object to change.
- In a project that is [production](production.md) the console offers none.

This needs holos-broker 0.31.0 or later, and for a static site `deletes: true` in
the pin of the Holos API.

## When delegated writes stop

Two sides run delegated writes, and neither can see the other's. Each
symptom below names the side that owns it.

**The platform team's**

| Symptom | Cause | What to do |
| --- | --- | --- |
| A Backend shows `Programmed=False`, reason `DiscoveryFailed`, and every record is refused at its host | The authenticator's pods cannot reach the console's host on 443 | Allow egress from the authenticator's namespace to the console's host on 443 |
| Every record is refused, and the authenticator logs `wrong_audience` | The cluster's `delegatedWrites.audience` is not the identifier the console issued for the cluster | Set it to the identifier the console's Cluster page shows, `organizations/<organization>/clusters/<cluster>` |
| kubectl and the Secrets Manager stop too | The authenticator is down, and every Backend with it | Bring the authenticator back. Its Deployment is in `seabank-authenticator` |
| The console offers no delete of a kind that its list shows | The broker is older than 0.31.0, or for a static site the Holos API's pin does not set `deletes` | Move the pins of both |
| The console says that the cluster's broker takes no changes from forms | The broker is older than 0.26.0, or the Holos API's pin does not set `forms` | Move the pins of both |
| Records are refused as `token_expired` or not yet valid, though fresh | A node's clock is off by minutes | Fix the node's time sync. A record lives 10 minutes, with a minute of skew |

The authenticator logs each refusal at its default level as
`denying request: token refused`, with the host and a `reason`. It logs
one line per host every 5 seconds, and the next line counts any it left out
as `suppressed`:

```bash
kubectl -n seabank-authenticator logs deploy/seabank-authenticator | grep 'token refused'
```

**Holos's**

| Symptom | Cause | Who acts |
| --- | --- | --- |
| New requests are refused with a message that the cluster is full | The broker's bucket on the hub is full of pending requests | Holos: the broker answers, or staff cancel requests |
| Records signed by a new key are refused for up to a minute | The console's signing key rotated, and the authenticator has not fetched the new key set yet | No one: it fetches again within a minute of the first record that names the new key |
| Every outstanding request stops at once, and resumes when the console is back | The console was down for longer than a record's 10 minutes, so every record expired | Holos: bring the console back. It signs every pending record again |

## Testing a Backend

To test the cluster's Backends without waiting for a real request, ask
Holos staff for a test record. They sign one for a named test project, for
the cluster's identifier, with the console's staff command
`console delegation sign`. The record is a bearer token for that one object
for 10 minutes, so treat it as a secret until it expires.

Present it from a pod in the broker's namespace, `holos-broker`, labelled
`app.kubernetes.io/name: holos-broker`. The Backends' NetworkPolicies
admit no other pod. Use holos-authenticator's `present-record`:

```bash
present-record --issuer https://console.holos.build \
  --audience organizations/<organization>/clusters/<cluster> \
  --writes https://k8s-delegated-writes.seabank-authenticator.svc \
  --first-write https://k8s-delegated-first-write.seabank-authenticator.svc \
  --ca /etc/private-ca/ca.crt \
  --kind console.holos.run/v1alpha1/ProjectRoot/projectroots/cluster \
  --record record.jwt --instance root.json
```

It prints the answer, `APPLIED` or a refusal with its reason. A first-write
record for the test project creates its root. Delete the root afterwards,
which deletes its namespace.
