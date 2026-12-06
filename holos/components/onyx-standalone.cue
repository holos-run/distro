package holos

import "list"

// OnyxStandalone is the onyx-standalone kind of app (the Preview_Environments
// planning project, the item the-onyx-standalone-kind): an Onyx preview that
// holds its own data, deployed with the holos-run fork of fly from the
// holos-run/onyx-foss fork's deployment/fly/compose.standalone.yaml. It
// follows Onyx's onyx-lite mode: no vector database, the file store and the
// cache in PostgreSQL, and the api's own poller in place of Celery, so it
// needs no model server, Valkey, object store or OpenSearch.
//
// Its record, an OnyxStandalone, is a root beside App (KRO.app.others): KRO
// expands it into the Claim and the MachinesAPI an App nests, the same two
// compositions (components/project/app.cue), and the resources of its own
// below, which components/project/onyx_standalone.cue renders:
//
//   - database, one CloudNativePG Cluster of a single instance in the Claim's
//     namespace, whose server certificate CNPG makes for its -rw Service.
//     inheritedMetadata puts MachinesAPI.dataServices.label on the
//     Services CNPG makes, so machines-api writes the tls_passthrough rule
//     to <database>-rw.<app>.svc.cluster.local:5432 into the app's actors'
//     egress policies, and the -r and -ro Services, which one instance does
//     not need, are not made, so they get no rule.
//   - the app's fly secrets the compose reads (flySecrets), written by
//     External Secrets into the app's one Secret, MachinesAPI.appSecret,
//     which machines-api hands every container at boot, so nobody sets
//     them by hand: the database's host, user, password and name from CNPG's
//     app Secret, its CA from CNPG's CA Secret, Onyx's USER_AUTH_SECRET from
//     a Password generator, and WEB_DOMAIN, the app's own URL.
//
// The kind's AppKind (AppKinds, components/app-kinds.cue) lists the
// Anthropic credential, which the egress gateway puts into the Machines'
// requests to api.anthropic.com (MachinesAPI.credentials).
//
// enabled is where a cluster can run it: the app-definition component, a
// machines-api that writes records of a kind (appKinds.writesRecords),
// copies images (imageCopy), writes data-service rules (dataServices) and
// resolves credentials (credentials), a cluster that holds the Anthropic
// key (providers.machinesAPI.apps.platformSecrets), and the PostgreSQL image the kind's
// database runs, the cluster's pins.machinesAPI.postgresql. Nothing of it
// renders anywhere else: no AppKind, no definition, no grant and no guard
// entry.
OnyxStandalone: {
	enabled: *false | bool
	if KRO.app.enabled && Cluster.pins.machinesAPI.postgresql != _|_ {
		let MA = MachinesAPI
		enabled: MA.appKinds.writesRecords && MA.imageCopy.enabled && MA.dataServices.enabled && MA.credentials.enabled && list.Contains(Cluster.providers.machinesAPI.apps.platformSecrets, credential.secret)
	}

	// The record: the kind, its plural and its definition, in KRO.app's
	// group and version.
	kind:       "OnyxStandalone"
	plural:     "onyxstandalones"
	definition: "onyx-standalone"

	// credential is the Anthropic key the kind's Machines are given, by the
	// egress gateway, in x-api-key on their requests to api.anthropic.com.
	credential: {
		name:   "anthropic"
		host:   "api.anthropic.com"
		header: "x-api-key"
		secret: "anthropic-api-key"
	}

	// database is the app's own PostgreSQL, a CloudNativePG Cluster. name
	// is the Cluster's, and so of the Secrets and the Service CNPG makes
	// for it: <name>-app, the app user's login, <name>-ca, the CA of its
	// server certificate, and <name>-rw, the primary. database and owner
	// are what initdb makes.
	database: {
		name:     "db"
		database: "onyx"
		owner:    "onyx"
		// extensions are the ones Onyx's alembic migrations create.
		extensions: ["pgcrypto", "pg_trgm"]
		if Cluster.pins.machinesAPI.postgresql != _|_ {
			image: "ghcr.io/cloudnative-pg/postgresql:\(Cluster.pins.machinesAPI.postgresql)"
		}
		storage: "5Gi"
		// The instance's resources, which the Claim's quota holds (quota,
		// AppKinds). CNPG gives its bootstrap Job the same.
		resources: {
			requests: {cpu: "250m", memory: "512Mi"}
			limits: memory: "1Gi"
		}
		appSecret: "\(name)-app"
		caSecret:  "\(name)-ca"
		service:   "\(name)-rw"
	}

	// userAuth is the Secret a Password generator writes Onyx's
	// USER_AUTH_SECRET to, once, in the app's namespace: a Secret of its
	// own, so that a refresh of flySecrets copies the value and never
	// generates another, which would sign every person out.
	userAuth: "onyx-user-auth"

	// reader is the ServiceAccount, Role and RoleBinding of the store
	// flySecrets reads through, which may get the three Secrets above in
	// the app's own namespace and nothing else (#ScopedSecretStore, with
	// the app's namespace as its source). store is the SecretStore.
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
