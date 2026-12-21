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

One more path of `keycloak.<domain>` is open, to POST alone:
`/realms/default/clients-registrations/openid-connect`, where Claude registers
itself. The Holos API answers it, not Keycloak: it gives every client the one
public client `holos-api-mcp`, creates nothing, and refuses a redirect address
that is not Claude's callback or the person's own computer.

Every other path answers 404 from outside, among them the sign-in page, the
admin console, the admin API and the master realm. A person's browser opens
the sign-in page on the private network, where both names answer in full.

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
- A firewall or router that can forward by TLS server name and source address.

## 1. Add the names

1. In the Secrets Manager, in the platform's own project, make the Secret
   `cloudflare-api-token` with the token under the key `api-token`.
2. On the private network's resolver, answer the two names, and no others of
   `<domain>`, with `<gateway address>`. A wildcard would also answer the
   certificate's challenge record and stop it from being issued. Make the
   resolver answer every query for the two names itself, and never forward
   one. Otherwise it can cache the public record from a query of another
   type and give it for an address, which sends sign-in out through the
   router, where it is refused. For dnsmasq, each name takes an `address`
   line and a `local` line:

   ```
   address=/keycloak.<domain>/<gateway address>
   local=/keycloak.<domain>/
   ``` CoreDNS
   sends pods' queries for both names to the site's resolvers
   (`dns: forward`), so these must be the resolvers that hold the records.
3. In `holos/clusters.cue`, on the cluster:

   ```cue
   publicNames: {
       domain: "<domain>"
       zone:   "<the Cloudflare zone>"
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
- The Machines service knows an app's creator by issuer and person, so a
  person no longer owns the apps they made before the move. The apps keep
  running. Make them again, or have a platform owner delete them.

Check that the metadata names the new issuer, and that kubectl, Argo CD and
the Holos API each accept a new sign-in:

```bash
curl -sS https://keycloak.<domain>/realms/default/.well-known/openid-configuration | jq -r .issuer
```

## 3. Open it

1. Set `open: true`, render and merge. The cluster makes a second Gateway at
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
3. In public DNS, add an A record for each of the two names, at the router's
   public address. Claude calls over IPv4 alone.

## 4. Check it from outside

From an address that is not Anthropic's, both names refuse the connection:

```bash
curl -sS --max-time 10 https://holos-api.<domain>/mcp
curl -sS --max-time 10 https://keycloak.<domain>/admin/
```

From the private network, the second Gateway serves the paths above and no
other. The first command prints 401 and the second 404:

```bash
curl -sS -o /dev/null -w '%{http_code}\n' --resolve holos-api.<domain>:443:<public gateway address> https://holos-api.<domain>/mcp
curl -sS -o /dev/null -w '%{http_code}\n' --resolve keycloak.<domain>:443:<public gateway address> https://keycloak.<domain>/admin/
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
Then set `open: false`. The names and the issuer can stay.
