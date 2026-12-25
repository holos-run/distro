---
# A maintainer page: kept off holos.run (the docsite contract).
docsite: false
---

# Let Claude reach a private cluster

This page is for a platform owner. Cowork and Claude Desktop call a connector
from Anthropic's servers, not from the person's computer, so a cluster whose
names are private is out of their reach. This page gives the Holos API and
Keycloak names on the internet, open to Anthropic's connector addresses
alone. Claude Code on a computer in the private network needs none of it.

It also gives the cluster an upload name. Claude publishes a static site by
running a program that sends the files to a single-use URL at that name. The
program runs where Claude runs code: on the person's computer, or in
Anthropic's cloud, whose addresses Anthropic does not list on their own.

`<domain>` is the cluster's public domain, `<gateway address>` its ingress
Gateway's address, and `<public gateway address>` the address after it.

## Two ways

| | Public names, this page | An MCP tunnel |
| --- | --- | --- |
| Inbound port | 443, from Anthropic's connector addresses | None: a client in the network connects out |
| Who offers it | You | Anthropic, on Claude Enterprise; it turns it on for each organization |
| Certificate | Let's Encrypt | The tunnel's own CA |
| Sign-in | Each person, with Keycloak | Each person; Claude's enterprise-managed sign-in does not work through a tunnel |

Choose the tunnel if no inbound port may open. Read
[Anthropic's page](https://platform.claude.com/docs/en/agents-and-tools/mcp-tunnels/overview)
first. It has not been tried with the distro.

## What becomes reachable

| Name | Paths, matched whole |
| --- | --- |
| `keycloak.<domain>` | `/.well-known/oauth-authorization-server/realms/default`, `/realms/default/.well-known/openid-configuration`, `/realms/default/protocol/openid-connect/token` |
| `holos-api.<domain>` | `/mcp`, `/.well-known/oauth-protected-resource/mcp` |

| `upload.<domain>` | Every path under `/upload/`, to POST alone |

One more path of `keycloak.<domain>` is open, to POST alone:
`/realms/default/clients-registrations/openid-connect`, where Claude registers
itself. The Holos API answers it, not Keycloak: it gives every client the one
public client `holos-api-mcp`, creates nothing, and refuses a redirect address
that is not Claude's callback or the person's own computer.

Every other path answers 404 from outside, among them the sign-in page, the
admin console, the admin API and the master realm. A person's browser opens
the sign-in page on the private network, where both names answer in full.

An upload URL holds a secret of 128 random bits, and is the only credential of
an upload. A person gets one through the connector, after they sign in and the
cluster checks that they may publish the site. It publishes to that one site,
once, as that person, within ten minutes. The Holos API refuses any other
secret before it reads the files.

All of Anthropic's customers share its connector addresses. The address rule
makes the exposure smaller and identifies nobody. The person's token does.

A cluster has one Keycloak issuer. A client refuses metadata whose issuer is
not the URL it read it from, so the issuer has to be the public name.
Choose that name before people use the cluster if you can: a later move signs
everyone out.

## Before you start

- A DNS zone at Cloudflare that holds `<domain>`, and an API token that may
  edit that zone. The token can change every record of the zone, so use a zone
  that holds nothing else where you can.
- An ingress block (`ingress: loadBalancer`) with a free address after
  `<gateway address>`.
- A firewall or router that can forward by TLS server name and source address,
  and that sends the PROXY protocol header, if you add the upload name. The
  cluster takes a client's own address from that header.

## 1. Add the names

1. In the Secrets Manager, in the platform's own project, make the Secret
   `cloudflare-api-token` with the token under the key `api-token`.
2. On the private network's resolver, answer the names, and no others of
   `<domain>`, with `<gateway address>`. A wildcard would also answer the
   certificate's challenge record and stop it from being issued. Make the
   resolver answer every query for the names itself, and never forward
   one. Otherwise it can cache the public record from a query of another
   type and give it for an address, which sends sign-in out through the
   router, where it is refused. For dnsmasq, each name takes an `address`
   line and a `local` line:

   ```
   address=/keycloak.<domain>/<gateway address>
   local=/keycloak.<domain>/
   ```

   CoreDNS sends pods' queries for the names to the site's resolvers
   (`dns: forward`), so these must be the resolvers that hold the records.
3. In `holos/clusters.cue`, on the cluster:

   ```cue
   publicNames: {
       domain: "<domain>"
       zone:   "<the Cloudflare zone>"
       upload: {} // the upload name; leave it out for no static sites
   }
   ```

4. Render, merge and let the cluster sync. Then check the certificate and both
   names from the private network, with no private root:

   ```bash
   kubectl -n istio-ingress get certificate public-wildcard
   curl -sS -o /dev/null -w '%{http_code}\n' https://keycloak.<domain>/realms/default
   curl -sS -o /dev/null -w '%{http_code}\n' https://holos-api.<domain>/healthz
   ```

   The certificate is Ready and both answer 200. Then check that a pod gets
   the same address, `<gateway address>`:

   ```bash
   kubectl run names --rm -i --restart=Never --image=docker.io/library/busybox:1.37 -- nslookup keycloak.<domain>
   ```

   Do not go on before all of these hold: the next step makes every sign-in
   depend on them.

This step also turns on the realm's lockout after repeated wrong passwords,
and takes the password grant from the built-in client `admin-cli`. Check that
the token path refuses a password, before anything outside can reach it. The
command prints `unauthorized_client`:

```bash
curl -sS https://keycloak.<domain>/realms/default/protocol/openid-connect/token -d grant_type=password -d client_id=admin-cli -d username=nobody -d password=nothing | jq -r .error
```

## 2. Move the issuer

Set `issuer: true` under `publicNames`, render and merge. In one sync, every
client on the cluster follows Keycloak to its new URL.

- Each person signs in again, everywhere.
- Each kubeconfig that names the old issuer needs the new one:
  `https://keycloak.<domain>/realms/default`.
- A connector added at the old Holos API URL is added again at
  `https://holos-api.<domain>/mcp`.

Check that the metadata names the new issuer, and that kubectl, Argo CD and
the Holos API each accept a new sign-in:

```bash
curl -sS https://keycloak.<domain>/realms/default/.well-known/openid-configuration | jq -r .issuer
```

## 3. Open it

1. Set `open: true`, and with an upload name `proxyProtocol: true` too, render
   and merge. The cluster makes a second Gateway at
   `<public gateway address>`, and Claude's callback,
   `https://claude.ai/api/mcp/auth_callback`, joins the redirect addresses of
   the client `holos-api-mcp`. Nothing outside reaches the Gateway yet.
2. On the router, forward port 443 to `<public gateway address>`, only for
   the two names and only from Anthropic's connector ranges. Take the ranges
   from [Anthropic's page](https://platform.claude.com/docs/en/api/ip-addresses),
   under the outbound addresses for connectors. On 2026-12-21 they were
   `160.79.104.0/21` and `153.61.216.0/21`. For HAProxy:

   ```
   acl claude_name  req_ssl_sni -i keycloak.<domain> holos-api.<domain>
   acl claude_src   src 160.79.104.0/21 153.61.216.0/21
   use_backend claude_back if claude_name claude_src
   ```

   Make sure that no other rule, and no default backend, takes the two names.
3. With an upload name, forward it too, from any address. The next section
   makes that smaller. With `proxyProtocol: true` every connection to
   `<public gateway address>` must carry the header, so send it for all three
   names:

   ```
   use_backend claude_back if { req_ssl_sni -i upload.<domain> }

   backend claude_back
       server cluster <public gateway address>:443 check send-proxy
   ```

   The Gateway believes the header. Let nothing but the router connect to
   `<public gateway address>`, or a client can choose the address that the log
   shows and the policy checks.
4. In public DNS, add an A record for each name, at the router's public
   address. Claude calls over IPv4 alone.

If you add `proxyProtocol: true` to a cluster that is open already, change the
router at the same time. The connector fails until both have changed.

## 4. Choose who may upload

`sources` lists the address blocks that may use the upload name from outside.
Without it, any address may, and the single-use URL is the protection.

```cue
publicNames: {
    proxyProtocol: true
    upload: sources: ["<address block>", "<address block>"]
}
```

The second Gateway then answers 403 to an upload from any other address, before
the request reaches the Holos API. This is an Istio `AuthorizationPolicy`,
`public-upload-sources` in `istio-ingress`. The other two names do not change.
You can also put the same list on the router.

| Where Claude runs the upload | The address you see |
| --- | --- |
| Claude Code, or Cowork that runs on the person's computer | Your own network's public address, or none when the private resolver answers the name |
| Cowork or Claude in Anthropic's cloud | On 2026-12-22, two uploads from Cowork came from 160.79.106.0/24, which is inside the connector range `160.79.104.0/21`. Anthropic does not promise this for code that Claude runs, so check your own log |

So a list of your own networks alone stops uploads from Anthropic's cloud. To
allow the cloud, use both outbound blocks on
[Anthropic's page](https://platform.claude.com/docs/en/api/ip-addresses). On
2026-12-22 they were:

```cue
upload: sources: ["160.79.104.0/21", "153.61.208.0/20"]
```

- The page gives ranges for connectors and for file downloads, and does not
  name the code that Claude runs. The two blocks hold every outbound IPv4 range
  on the page.
- Every customer of Anthropic shares these addresses. The list keeps out the
  rest of the internet, and the single-use URL is still what protects an upload.
- The page can change. If uploads start to get 403, read it again.
- Claude Code on a computer outside your private network gets 403. Add that
  network's address block, or upload from the private network.

To find what else to allow, leave `sources` out, publish once from each place
your people use, and read the request log.

## 5. Read the request log

The second Gateway writes one line of JSON for each request, with the client's
address in `source`:

```bash
kubectl -n istio-ingress logs -l gateway.networking.k8s.io/gateway-name=public --tail=-1 --prefix=false | grep '"host":"upload\.'
```

The ingress Gateway has a log of the same form, with the requests that a policy
refused and no other.

`status` is the answer. `reason` starts with `rbac_access_denied` when `sources`
refused the request. `requestID` is also on the Holos API's own line of the
upload, which names the site and the person:

```bash
kubectl -n holos-api logs deploy/holos-api | grep 'static site upload used'
```

The answer to a refused request has the same ID in the header `X-Request-Id` and in
its text, so a person can quote it. The log has the path of a request without its
query. It leaves out the path of an upload, which holds the upload's secret. Keep
that out of any log that you add in front of the cluster. The log is on the
pod, so it goes when the pod does: collect it with your own log system to keep
it.

Look up the network of an address with
[Team Cymru's IP to ASN service](https://www.team-cymru.com/ip-asn-mapping).
It prints the network's number, the BGP prefix, the country and the name:

```bash
whois -h whois.cymru.com " -v <source address>"
```

Use the BGP prefix in `sources`, after you make sure that the network is one you
expect. A prefix of a cloud provider also holds the provider's other customers.

## 6. Let Claude reach the upload name

Claude runs the upload where its own network rules apply. An Owner of the
Claude organization opens **Organization settings > Capabilities** and, under
the settings for code execution and network access, adds `*.<domain>`, or
`upload.<domain>` alone, to the allowed domains. A conversation that is already
open keeps its old rules, so start a new one.

A person needs nothing else. They ask Claude to publish a page, Claude gets the
URL with the connector, and a program sends the files. The files never pass
through the model, so a site of 10 MiB takes seconds. A site has at most 1000
files and 10 MiB in all, and an `index.html`. The program can send them as one
zip file.

If an upload fails, look at what Claude's program printed:

| What it printed | What to do |
| --- | --- |
| The connection or the proxy is refused, with no line in the request log | Add the name to Claude's allowed domains, then start a new conversation |
| 403, with a line in the request log | The address is not in `sources` |
| 404 `UPLOAD_NOT_FOUND` | The URL was used or has expired. Ask Claude to publish again |
| 400 `INVALID_ARGUMENT` | The message names the file or the limit |

## 7. Check it from outside

From an address that is not Anthropic's, both names refuse the connection:

```bash
curl -sS --max-time 10 https://holos-api.<domain>/mcp
curl -sS --max-time 10 https://keycloak.<domain>/admin/
```

The upload name answers from any address in `sources`. An unknown secret gets
404 `UPLOAD_NOT_FOUND` from the Holos API, and any other path 404 from the
Gateway:

```bash
curl -sS -X POST -H 'Content-Type: application/json' -d '{}' https://upload.<domain>/upload/none/holos.api.v1.StaticSiteUploadService/UploadStaticSite
curl -sS -o /dev/null -w '%{http_code}\n' https://upload.<domain>/mcp
```

From the private network, the second Gateway serves the paths above and no
other. The first command prints 401 and the second 404. Leave out
`--haproxy-protocol` on a cluster without `proxyProtocol: true`:

```bash
curl -sS -o /dev/null -w '%{http_code}\n' --haproxy-protocol --resolve holos-api.<domain>:443:<public gateway address> https://holos-api.<domain>/mcp
curl -sS -o /dev/null -w '%{http_code}\n' --haproxy-protocol --resolve keycloak.<domain>:443:<public gateway address> https://keycloak.<domain>/admin/
```

Then an Owner of the Claude organization adds the connector once, with the URL
`https://holos-api.<domain>/mcp`. Claude finds the sign-in by itself: leave the
OAuth client at automatic registration (DCR). It names the connector
`Holos API (<cluster> cluster)`. Each person connects it with their own account, in a browser on the
private network. Claude then stays signed in until 30 days pass without a
use, Keycloak's default for an offline session. To end it sooner for one
person, sign them out in Keycloak's admin console.

## Close it

Remove the router's rule first: that stops all traffic from outside at once.
Then set `open: false`. The names and the issuer can stay. To close the uploads
alone, remove the router's rule for the upload name, then `upload`. The Holos API
then gives out upload URLs at its own name, which work on the private network.
