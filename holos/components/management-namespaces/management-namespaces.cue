package holos

import "encoding/json"

// management-namespaces is the Secrets Manager's organizations and projects
// that git owns rather than the server (SecretsManager.git): the management
// organization and project (interview Q54), the Namespaces
// seabank-org-platform and seabank-prj-platform (SecretsManager.platform,
// from Brand.slug), with their grants, and the RoleBinding that lets the
// server work with Secrets in the project. Platform secrets are made in
// seabank-prj-platform through the Secrets Manager
// (components/secrets-manager) and copied out by each consumer's
// per-namespace store (#ScopedSecretStore), whose Role and RoleBinding land
// in seabank-prj-platform. So the namespaces are a component of their own,
// right after external-secrets in the registry, rather than part of the
// server's, which comes late: a consumer's sync would otherwise fail on a
// namespace that does not exist yet.
//
// Every resource here is a core or RBAC kind, so the component needs no CRD
// and nothing before it. The RoleBinding names the server's ClusterRole and
// ServiceAccount, which secrets-manager renders later; a binding to either
// before it exists grants nothing until it does.

let SM = SecretsManager

// #Annotations are the grant annotations of one key, share or
// default-share, in the Secrets Manager's format: for each list of grants
// (#ShareGrants) that has one, a JSON list of grants, each a principal and a
// role on the resource.
#Annotations: {
	key:    string
	grants: #ShareGrants
	out: {
		if len(grants.roles) > 0 {"holos.run/\(key)-roles": json.Marshal(grants.roles)}
		if len(grants.users) > 0 {"holos.run/\(key)-users": json.Marshal(grants.users)}
	}
}

// Managed is the label the server selects every namespace it manages by, and
// Keep the annotation that stops Argo CD pruning or deleting one: deleting a
// management namespace deletes every platform secret in it, and none of them
// is in git.
let Managed = {"app.kubernetes.io/managed-by": "holos.run"}
let Keep = {"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"}

holos: spec: tasks: (#ResourcesTasks & {
	resources: {
		// The organizations and projects git owns (SecretsManager.git) are
		// the server's own keys (console/resolver, metadata domain
		// holos.run): a namespace is one when it carries managed-by and
		// resource-type, with the name under the resource's prefix,
		// seabank-org- or seabank-prj- (SecretsManager.namespacePrefix). The
		// keys' domain, holos.run, is the server's --metadata-domain
		// default, kept. The share annotations are a resource's grants, and
		// a project's default-share annotations the grants put on each of
		// its new secrets.
		//
		// Git owns these. The server writes a Namespace only when someone
		// changes an organization or project in the UI, with a full update,
		// so an edit there to a field rendered here, the display name, the
		// description or a grant, shows in Argo CD as out of sync and
		// selfHeal puts git's value back. A grant to a person (share-users,
		// default-share-users) where git renders none is not rendered and
		// stays. From secrets-manager 0.22.0 the admission policies let
		// Argo CD write the share annotations of these Namespaces alone, as
		// the param's platform ServiceAccount in its platformNamespaces
		// (SecretsManager.rbac.platform).
		//
		// Neither is in the mesh: they run nothing.
		//
		// A project is in its organization by its label,
		// holos.run/organization, which the server's project list filters
		// on.
		for O in SM.git.organizations {
			Namespace: (O.namespace): metadata: {
				labels: Managed & {
					"holos.run/resource-type": O.resourceType
					"holos.run/organization":  O.name
				}
				annotations: Keep & {
					"holos.run/display-name": O.displayName
					"holos.run/description":  O.description
				} & (#Annotations & {key: "share", grants: O.grants}).out
			}
		}
		for P in SM.git.projects {
			Namespace: (P.namespace): metadata: {
				labels: Managed & {
					"holos.run/resource-type": P.resourceType
					"holos.run/organization":  P.organization
					"holos.run/project":       P.name
				}
				annotations: Keep & {
					"holos.run/display-name": P.displayName
					"holos.run/description":  P.description
				} & (#Annotations & {key: "share", grants: P.grants}).out & (#Annotations & {key: "default-share", grants: P.defaultGrants}).out
			}
		}

		// In the kubernetes authorization mode (SecretsManager.rbac) the
		// share annotations decide nothing: the API server decides, by
		// RBAC. So there each grant above is also a RoleBinding of a holos
		// role (#GitGrant), which the console shows read-only and never
		// deletes, and Argo CD writes as the platform ServiceAccount, with
		// its wildcard rules, so the escalation check passes. The
		// annotations stay: the render of a Namespace is the same in every
		// mode, so moving back to shadow finds git's grants already in the
		// annotations that decide there, with nothing for migrate --reverse
		// to write of them, and Argo CD prunes the bindings. The
		// default-share annotations still decide in the kubernetes mode,
		// through the controller. A cluster that came through shadow also
		// holds the controller's migration- bindings of these grants, which
		// the controller never deletes in the kubernetes mode: a grant taken
		// out of git there loses its binding here and keeps that one until
		// it is deleted (README.md, Secrets Manager RBAC, Moving the mode).
		if SM.rbac.mode == "kubernetes" {
			for B in SM.git.bindings {
				RoleBinding: "\(B.metadata.namespace)/\(B.metadata.name)": B
			}
		}

		// The server's secrets verbs in each project git owns, and in no
		// other namespace (components/secrets-manager); a project made in the
		// UI gets none until git adds it. Not where the server's rights are
		// the kubernetes mode's (SecretsManager.rbac.consoleRights), where
		// it calls the API as the person and holds nothing on Secrets, nor
		// from 0.23.0 (SecretsManager.rbac.controllerBindsConsole), where
		// the controller binds them in every project Namespace.
		if SM.rbac.serviceAccountWrites && !SM.rbac.controllerBindsConsole {
			for X in SM.git.projects {
				RoleBinding: "\(X.namespace)/\(SM.secretsRole)": {
					metadata: {
						name:      SM.secretsRole
						namespace: X.namespace
					}
					roleRef: {
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "ClusterRole"
						name:     SM.secretsRole
					}
					subjects: [{
						kind:      "ServiceAccount"
						name:      SM.name
						namespace: SM.namespace
					}]
				}
			}
		}
	}
}).tasks
