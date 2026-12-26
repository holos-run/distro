---
name: refused-calls
description: Find out why a call to a project's service was refused, and who called. Use it when a call or a page answers 403, shows "Access refused" with a request ID or "RBAC access denied", or when a connection to a service closes at once, and to look up whose network an address is before a person allows it.
---

# Refused calls

The platform writes a line for each call that one of its rules refused, and the line belongs to the project that was called. These
commands read the lines of `my-project`. Who reads the project's logs reads them too. They are kept as long as the other logs, and
a line is there some seconds after the refusal.

**The lines hold addresses of people.** Show the person what they need, and do not copy a line to a place where others can read it.

## Which kind is it?

| The caller saw | Read |
| --- | --- |
| 403 with a request ID, on the page, in the text or in the header `X-Request-Id` | [The refusal with that ID](#one-refusal-by-its-id) |
| 403, and nobody has the ID | [The last refusals](#the-last-refusals) |
| The connection closed or was reset, with no answer | [Closed connections](#closed-connections) |

## One refusal, by its ID

Put the ID in place of `REQUEST-ID`:

```bash
kubectl get --raw "/apis/telemetry.holos.run/v1alpha1/namespaces/my-project/logs/default/query/select/logsql/query?start=7d&query=%22resource.attribute.k8s.container.name%22%3A%3Distio-proxy%20%22REQUEST-ID%22%20%7C%20unpack_json%20fields%20(requestID,%20source,%20caller,%20host,%20method,%20path,%20reason)%20%7C%20fields%20_time,%20requestID,%20source,%20caller,%20host,%20method,%20path,%20reason"
```

The Gateway at the cluster's edge writes the line of a call that it refused, and the project's waypoint, the proxy in front of its
Services, that of its own. No line means that no rule of the platform refused the call, that the refusal is older than `start`, or that
the name belongs to another project. Every answer has an ID, so a 403 of the app itself has one too: look in the app's log.

## The last refusals

The last 20 of one day. `start` takes an age, such as `2h` or `7d`:

```bash
kubectl get --raw "/apis/telemetry.holos.run/v1alpha1/namespaces/my-project/logs/default/query/select/logsql/query?start=1d&query=%22resource.attribute.k8s.container.name%22%3A%3Distio-proxy%20%22requestID%22%20%7C%20unpack_json%20fields%20(requestID,%20source,%20caller,%20host,%20method,%20path,%20reason)%20%7C%20sort%20by%20(_time)%20desc%20limit%2020%20%7C%20fields%20_time,%20requestID,%20source,%20caller,%20host,%20method,%20path,%20reason"
```

| Field | What it is |
| --- | --- |
| `source` | The address that called. For a call from outside it is the client's own, as the Gateway saw it, and not what a caller wrote in a header |
| `caller` | The app that called: `ns/<project>/sa/<ServiceAccount>`. `ns/istio-ingress/sa/ingress-gateway` or nothing is a call from outside |
| `host`, `method`, `path` | What was called. The path has no query, and an upload has none at all |
| `reason` | The rule that refused it, below |

## What the reason means

| `reason` has | It means | What to do |
| --- | --- | --- |
| `policy[none]` | No rule lets this caller do this | If it should, [allow it](#allow-it) |
| `ns[my-project]-policy[NAME]` | The project's own `DENY` with that name. `rule[0]` is its first rule | An owner changes that policy. It wins over each `ALLOW` |
| `policy[platform-denied-...]` | The platform team denies this caller | Ask the platform team |
| `ns[istio-ingress]-policy[project-addresses-...]` | The project's names answer only the blocks of addresses that an owner or the platform team allowed, or the platform team denies this one | [Look the address up](#look-an-address-up), then [allow it](#allow-it) |
| Anything else | A rule of the platform | Give the platform team the request ID |

## Closed connections

A Service that has no waypoint cannot answer a refused call: the connection closes. The caller sees a reset or an empty answer and
has no request ID. These are the last 20 of one day:

```bash
kubectl get --raw "/apis/telemetry.holos.run/v1alpha1/namespaces/my-project/logs/default/query/select/logsql/query?start=1d&query=%22resource.attribute.service.name%22%3A%3Dztunnel%20%7C%20sort%20by%20(_time)%20desc%20limit%2020%20%7C%20fields%20_time,%20_msg"
```

A line names the calling app in `src.identity` and `src.workload`, its address in `src.addr`, and the pod and port that it wanted in
`dst.workload` and `dst.hbone_addr`, or `dst.addr`. There is no path, since nothing read the request. `error` has the reason:

- `allow policies exist, but none allowed`: a project is closed to the others from its start. An owner opens the Service with
  an `ALLOW` (`access-rules`), when it speaks HTTP. Ask the platform team for a database's or a cache's port.
- `explicitly denied by: my-project/NAME`: that policy denies it. `platform-...` and `signin-upstream` are the platform's. An app
  behind the sign-in is called through its sign-in proxy alone.
- No `src.identity`: the caller is outside the mesh, and no policy can name it. Ask the platform team.

A caller from outside whose connection closes with no line here did not reach the project. Ask the platform team.

## Look an address up

Do this before anyone allows an address. **Ask the person first**: the lookup tells Team Cymru, an outside company, which address
calls the project. An address of a private network is not in it: ask the person who runs that network.

```bash
whois -h whois.cymru.com " -v ADDRESS"
```

It prints the network's number (AS), the BGP prefix, the country of the registration and the network's name. For many addresses, or
without `whois`, write one address on each line and send them at once. Team Cymru blocks who sends many single lookups:

```bash
printf 'begin\nverbose\n%s\nend\n' "$(cat addresses.txt)" | netcat whois.cymru.com 43
```

**A prefix can be wide.** Before you propose one:

1. **Whose is it?** The name should be the network that the person expects, such as their company's. A prefix of a cloud, a mobile or a
   home provider holds that provider's other customers too.
2. **How many addresses?** An IPv4 `/24` has 256, a `/20` has 4,096 and a `/16` has 65,536. An `ALLOW` takes a `/20` at most, and a
   `/48` for IPv6, unless the platform team set another limit.
3. **Is less enough?** One address is a `/32`, or a `/128` for IPv6. `whois ADDRESS` alone shows the block that the owner
   registered, which is often smaller than the prefix. A company can name the addresses that its people come from.

Then tell the person the address, the network's name, the block and how many addresses it has, and let an owner decide. An allowed address
never replaces the sign-in.

## Allow it

| What refused it | Change |
| --- | --- |
| The project's own `DENY` with `notRemoteIpBlocks` | Add the block to that list |
| `policy[none]`, for a call from outside | An `ALLOW` that names the Gateway and the block |
| `policy[none]` or a closed connection, for an app of another project | An editor of that project asks with `request_access`, and an owner of `my-project` answers with `approve_access` |
| `project-addresses-...` | An owner allows the block: `request_access` with `addresses`, then `approve_access`. When the answer is that the platform team denies it, ask them |

Both are tools of the organization's connector, and the project's page has the same. Ask the person before you approve. The capability
`access-rules` has an example of each policy. Only owners write them. Then make the call again: a changed rule can need 45 seconds,
and answers can differ from call to call until then.
