# 0002. OIDC ID tokens, never access tokens

Status: accepted, 2026-10-27; amended 2026-10-29 (holos-authenticator's audience);
amended 2026-11-02 (the realm is `default`); amended 2026-12-05 (access
tokens of named platform clients)

## Context

Every person on the platform logs in through Keycloak, the realm `default`
at `https://keycloak.treasury.bank.internal/realms/default` (Amendment,
2026-11-02, below; the realm was `holos` when this was decided), and then
presents a
token to the service they use: Argo CD, the Kubernetes API through
`kubectl`, the Secrets Manager, and later Substrate's shim,
holos-authenticator and kagent.
Each service has to decide which of the tokens Keycloak issues it accepts.

The Secrets Manager (holos-run/secrets-manager v0.19.0) showed the cost of
leaving that open. Its SPA sent the OAuth access token as its bearer, and
its server checked that token with go-oidc's ID token verifier, which
requires `aud` to hold the client ID. Keycloak's access tokens in this
realm carry no `aud` at all (found in holos-controller-and-the-realm), so
every call after login would have been refused. The fixes on offer each
bent something to fit the access token: teach the server to accept an
access token whose `azp` is its client, or add an audience mapper to the
client in the realm import or in holos-controller's `Client`, which has no
field for one (interview Q53).

The two tokens are different kinds of thing:

- **The access token is opaque to its client.** OAuth 2.0 defines it as a
  credential for a resource server, a string that is "usually opaque to
  the client" (RFC 6749 §1.4), whose format and claims are the
  authorization server's business. Keycloak happens to issue JWTs, but
  nothing in OAuth says what claims they carry, and here `aud` is absent.
- **The ID token is defined.** OpenID Connect defines it as a JWT with
  specified claims (OIDC Core §2): `iss`, `sub`, `aud`, which must contain
  the client ID of the relying party it was issued to, `exp`, `iat`, and
  `azp` when needed. With the `email` scope it carries `email` and
  `email_verified`; in this realm the `groups` scope, a default, puts each
  person's groups in `groups` by full path (`/platform/owners`).

## Decision

The distribution's services authenticate a person with the OIDC ID token,
never the OAuth access token. A service verifies the ID token's signature against the
issuer's JWKS, its `iss`, its `exp`, and that its `aud` holds the service's
own client ID, and takes the person's identity and groups from its claims.

Jeff McCune, answering Q53:

> "Do not use access tokens.  Use ID tokens.  Record this as a project wide
> decision in the Holos distribution.  Access Tokens are opaque as per the
> OAuth specification, OIDC ID tokens are well defined as JWT encoding with
> specified claim fields, like email when the correct scopes are passed."

A client that needs a claim asks for the scope that puts it in the ID
token: `openid` always, `email` for `email`, `groups` for `groups` (a
default scope in this realm, so present without asking). A missing `aud` is
fixed by sending the ID token, not by an audience mapper.

## Consequences

- **The Secrets Manager** SPA sends the ID token as its bearer, a fix in
  holos-run/secrets-manager; the server's verifier stays as it is. The
  distro pins the release that carries the fix in `SecretsManager.image`
  (`holos/components/secrets-manager.cue`); v0.19.0, which sends the access
  token, has every API call after login refused.
- **substrate-shim, holos-authenticator and kagent's oauth2-proxy** check
  the ID token when they are built: kagent's oauth2-proxy with `aud` its own
  client ID, substrate-shim and holos-authenticator with `aud` `kubectl`,
  since curl carries the token kubectl does (below) and kubectl is
  holos-authenticator's client (Amendment, below). None of them accepts an
  access token, and none needs an audience mapper in the realm.
- **Argo CD and `kubectl`** already use ID tokens: Argo CD's OIDC login
  verifies the ID token for client `argocd`, and kubelogin presents the ID
  token of client `kubectl`, whose `aud` is `kubectl`, the audience
  substrate-shim pins.
- An ID token is meant for the client it was issued to, so a service
  accepts only ID tokens with its own client ID in `aud`; a token issued
  to one client is not replayed at another. A service that calls another on
  a person's behalf needs its own design, token exchange or a service
  identity, and a decision of its own; this one does not cover it.
- ID tokens are not refreshed by the resource server. A browser client
  refreshes them with the refresh token, as the Secrets Manager's SPA does
  with `offline_access`, and a CLI with kubelogin's cache.

## Amendment, 2026-10-29: holos-authenticator accepts the kubectl audience

The consequence above first said holos-authenticator would check `aud`
against a client ID of its own. It checks `kubectl` instead (interview Q61).

holos-authenticator stands in front of the Kubernetes API at
`k8s.treasury.bank.internal`, and the program that calls it is kubectl,
through kubelogin, logging in to the realm's `kubectl` client. The ID token
kubelogin caches for that client already has `aud` `kubectl`, and the
Substrate shim accepts that token for the same reason. With its own client,
a person would log in twice, once per audience, and keep two kubelogin
caches, and the realm would need one more public client with the device
grant for no gain.

The rule this decision states still holds: a service accepts an ID token
only where its `aud` is meant to be accepted. holos-authenticator and the
shim are both services the `kubectl` client is for, a person's command-line
access to the platform, so a `kubectl` token presented to either is not
replayed at a stranger. A token for any other client, such as `argocd`, is
refused by both with 401. The authenticator's verifier is go-oidc's ID
token verifier, which requires `aud` to hold the client ID; Keycloak's
access tokens carry no `aud` in this realm, so an access token is refused
too.

## Amendment, 2026-11-02: the realm is `default`

The realm this record names, `holos`, is renamed `default`, and the issuer
with it: `https://keycloak.treasury.bank.internal/realms/default` on
treasury (Planboard item plumb-the-bank-of-pinky-name). The realm is not
part of the distribution's brand (`Brand`, `holos/brand.cue`): every
distribution built on this repository names its realm `default`, and the
issuer's host, under the distribution's own domain, tells them apart, so a
token's `iss` differs from one vendor's distribution to another's by domain
alone. The Decision's "the distribution's services" was "Holos services";
the quotation above it still reads Holos, as it was said.

Nothing else here changes: every service still verifies the ID token's
`iss`, now the `default` realm's, and the `aud` rules above and in the
2026-10-29 amendment stand. The rename lands with a rebuild of treasury, so
no token from the old issuer outlives it.

## Amendment, 2026-12-05: access tokens of named platform clients

Two adapted exceptions let a service accept an OAuth access token where a
machine, not a person, calls it. Each holds for its one service and its
named clients alone; the Decision stands for a person's token everywhere.

- **Temporal** (Temporal planning project, interview Q16). A
  client-credentials grant returns only an access token, so every Temporal
  caller, its workers' `temporal-worker-<claim>` clients and people alike,
  sends an access token whose `aud` is `temporal` alone, from the audience
  mapper the controller's `Client` has (`spec.audiences`), with full scope
  off. Temporal is not a Holos service, and the Decision is not changed for
  Holos's own.
- **machines-api's creator client**, superseded on 2026-12-23, when
  machines-api and this client were removed from the platform
  (Preview_Environments planning project, interview Q25, the item
  the-previews-worker-creator). A persistence layer
  belongs to the platform's workflow, which runs longer than a person's
  token lasts, so machines-api accepts one named platform client,
  `previews-worker`, as a creator: the confidential `Client` with a service
  account, the client credentials grant, full scope off and the audience
  `machines-api` alone, rendered only in the namespace of the workflows'
  static claim `previews` on the cluster that runs Temporal, where the
  controller delivers its secret (`MachinesAPI.creatorClient`,
  `components/machines-api.cue`). That claim gives its owners and editors
  `ownerAccess: view`, which the render checks, so the platform's
  controllers and the claim's own workloads, synced by Argo CD from its
  manifests, are all that read the secret; its people read none of the
  workers' Secrets. machines-api checks the token's signature against the
  issuing realm's JWKS, its `iss`, its `exp`, that it is an access token
  (`typ` Bearer), that its `aud` is `machines-api` alone and that its
  `azp` is `previews-worker`;
  a person's token carries `azp` `machines-api`, the login client's, so the
  two are told apart by `azp` and neither passes as the other. The client
  creates records only of the kinds whose `AppKind` names it in `creators`,
  and a person none of those; it owns what it creates, and a person is
  refused its apps, "`<app>` is deployed by the layer workflow". This also
  adapts app-writers' person-only create: machines-api is still the only
  writer of a record, but its creator may be the client.

  The realm that issues the client's token is shipyard's, where Temporal
  and the workflows run, and the layers are on marina, so marina's
  machines-api trusts shipyard's realm for this client alone, with
  shipyard's private root (`ClusterRoots`, `cluster-roots.cue`), and
  marina's `app-record` admission takes a record whose creator is the
  client's service account user of that realm, with the label machines-api
  sets on the client's records, and only of a kind whose `creators` name
  the client.
