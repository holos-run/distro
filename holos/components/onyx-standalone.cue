package holos

import "list"

// OnyxStandalone is the onyx-standalone-v2 kind of app (the
// Preview_Environments planning project, the item the-onyx-standalone-kind):
// an Onyx preview that holds its own data, deployed with the holos-run fork
// of fly from the holos-run/onyx-foss fork's
// deployment/fly/compose.standalone.yaml. It follows Onyx's onyx-lite mode:
// no vector database, the file store and the cache in PostgreSQL, and the
// api's own poller in place of Celery, so it needs no model server, Valkey,
// object store or OpenSearch.
//
// It is the kind's second version (the Bigger changes to the preview
// environments demo planning project, the item
// the-onyx-standalone-kind-uses-fly-mpg, interview Q12 and Q17). The first,
// onyx-standalone, ran a CloudNativePG Cluster in the app's namespace; the
// item remove-the-old-onyx-graph-versions removed it once no app of it was
// left. The second keeps its name: machines-api names a kind's credentials by
// the kind's name (ate-secret://machines.holos.run/<kind>/<name>), so a live
// app whose kind changed name would lose the Anthropic key until its next
// deploy.
//
// An onyx-standalone-v2 app runs no database of its own. A person gets one
// as a Fly.io customer does, with fly launch's stock --db=mpg: launch makes
// a ManagedPostgres on the basic plan (DataServices,
// components/data-services.cue), waits for it, reads fly-user's password and
// sets DATABASE_URL, postgresql://fly-user:<password>@<host>/fly-db. At the
// deploy, machines-api finds the service's host in the secret, attaches it
// and sets DATABASE_CA_PEM (secrets-are-attachments), from which the
// holos-run/onyx-foss fork adds the TLS settings the URL lacks. Onyx runs as
// fly-user, the database's owner, as one fly mpg attach gives a Fly app.
//
// Its record, an OnyxStandaloneV2, is a root beside App (KRO.app.others):
// KRO expands it into the Claim and the MachinesAPI an App nests, the same
// two compositions (components/project/app.cue), and the resources of its
// own, which components/project/onyx_standalone.cue renders: the app's fly
// secrets that are no database's alone (flySecrets), written by External
// Secrets into the app's one Secret, MachinesAPI.appSecret, which
// machines-api hands every container at boot, so nobody sets them by hand:
// Onyx's USER_AUTH_SECRET from a Password generator, and WEB_DOMAIN, the
// app's own URL.
//
// The kind's AppKind (AppKinds, components/app-kinds.cue) lists the
// Anthropic credential, which the egress gateway puts into the Machines'
// requests to api.anthropic.com (MachinesAPI.credentials).
//
// enabled is where a cluster can run it: the managed data services
// (DataServices.enabled), a machines-api that writes records of a kind
// (appKinds.writesRecords), copies images (imageCopy) and resolves
// credentials (credentials), and a cluster that holds the Anthropic key
// (providers.machinesAPI.apps.platformSecrets). Nothing of it renders
// anywhere else: no AppKind, no definition, no grant and no guard entry.
OnyxStandalone: {
	enabled: *false | bool
	if DataServices.enabled {
		let MA = MachinesAPI
		enabled: MA.appKinds.writesRecords && MA.imageCopy.enabled && MA.credentials.enabled && list.Contains(Cluster.providers.machinesAPI.apps.platformSecrets, credential.secret)
	}

	// The kind's name, and the record: its kind, its plural and its
	// definition, in KRO.app's group and version.
	name:       "onyx-standalone-v2"
	kind:       "OnyxStandaloneV2"
	plural:     "onyxstandalonev2s"
	definition: "onyx-standalone-v2"

	// credential is the Anthropic key the kind's Machines are given, by the
	// egress gateway, in x-api-key on their requests to api.anthropic.com.
	credential: {
		name:   "anthropic"
		host:   "api.anthropic.com"
		header: "x-api-key"
		secret: "anthropic-api-key"
	}

	// userAuth is the Secret a Password generator writes Onyx's
	// USER_AUTH_SECRET to, once, in the app's namespace: a Secret of its
	// own, so that a refresh of flySecrets copies the value and never
	// generates another, which would sign every person out.
	userAuth: "onyx-user-auth"

	// reader is the ServiceAccount, Role and RoleBinding of the store
	// flySecrets reads through, which may get userAuth in the app's own
	// namespace and nothing else (#ScopedSecretStore, with the app's
	// namespace as its source). store is the SecretStore.
	reader: "onyx-secrets-reader"
	store:  "onyx-secrets"

	// flySecrets is the ExternalSecret that writes the fly secrets into the
	// app's one Secret, creationPolicy Merge, so the keys the person sets
	// with fly secrets set stay. Its template holds the keys and no
	// metadata of its own, so none of KRO's labels reach the Secret, which
	// keeps the MachinesAPI's. External Secrets (v2.14.0) adds its own all
	// the same: the label reconcile.external-secrets.io/managed: "true" and
	// the annotation reconcile.external-secrets.io/data-hash. With them it
	// watches the Secret, so a key of its own that a person changes or
	// removes is put back at once, not at the next refresh.
	flySecrets: "onyx-fly-secrets"
}
