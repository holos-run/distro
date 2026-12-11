package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// The private CA (interview Q10): a self-signed bootstrap Issuer signs a
// root, stored as a Secret, and the ClusterIssuer issues from it. cert-manager
// generates the root's key in the cluster, so nothing secret is rendered.
// Names are in PrivateCA (private-ca.cue).
//
// Also the CertificateRequestPolicies that approver-policy approves every
// CertificateRequest in the cluster by, beside the issuers they guard, and
// the RBAC that binds them (README.md, "The private CA"). A policy applies
// to a request when its selector matches the request's issuer and namespace
// and the requester may use it; the request is approved if one policy that
// applies allows everything it asks for, and denied otherwise:
//
//   - private-ca-root: the bootstrap Issuer signs the root, its exact
//     subject and a CA, and nothing else.
//   - trust-manager-webhook: trust-manager's self-signed Issuer signs its
//     webhook's serving certificate, its names and common name.
//   - private-ca-<namespace>: the ClusterIssuer signs, for one namespace in
//     PrivateCA.requesters (components/private-ca.cue), exactly the names,
//     usages and common name its Certificates list, and no CA.
//   - project-<name>, which is not rendered here: each ProjectClaim renders
//     its own, for its one wildcard on the Substrate shim (components/project).
//   - deny-all: applies to every request from anyone, and allows nothing,
//     so a request no other policy applies to is denied rather than left
//     unprocessed.
//
// The platform policies are bound only to cert-manager's controller, which
// creates the request for every Certificate, whatever its namespace. A
// request made by hand, even in a platform namespace, is bound only to
// deny-all and is denied.
//
// Applied once cert-manager's CRDs are established and its controller is
// running, and approver-policy's CRD is.

let Site = Cluster.site

let CertManager = PrivateCA.certManager

// RootSubject is the root's common name and subject, which the root's
// Certificate asks for and its policy allows.
let RootSubject = {
	commonName: "\(Brand.name) \(Cluster.name) root CA"
	subject: {
		organizations: [Brand.name]
		organizationalUnits: ["\(Cluster.name).\(Site.privateDomain)"]
	}
}

// TrustManager is trust-manager's webhook: its Service, and its
// self-signed Issuer and the Certificate the chart issues from it, both
// named after the release (components/trust-manager).
let TrustManager = {name: "trust-manager", namespace: PrivateCA.namespace}

holos: spec: artifacts: [(#ResourcesArtifact & {
	resources: {
		// Namespaced, not a ClusterIssuer, so nothing outside cert-manager's
		// namespace can mint a self-signed certificate from it.
		Issuer: (PrivateCA.bootstrapIssuer): {
			metadata: namespace: PrivateCA.namespace
			spec: selfSigned: {}
		}

		// The root. Ten years, so it outlives any garage cluster. The key never
		// rotates: with cert-manager's default (Always), any reissue, a spec
		// edit or a manual renew, would make a new root that every certificate
		// already issued stops verifying against.
		//
		// A wave after the policies, so every policy that approves it
		// exists before its request does. approver-policy is the
		// sole approver from a cluster's first sync, and it denies a request
		// reviewed before private-ca-root is in its cache by deny-all, for
		// good; cert-manager then backs off for an hour and the bootstrap
		// stalls.
		Certificate: (PrivateCA.root): {
			metadata: {
				namespace: PrivateCA.namespace
				annotations: "argocd.argoproj.io/sync-wave": "1"
			}
			spec: {
				RootSubject
				isCA:       true
				duration:   "87600h"
				secretName: PrivateCA.root
				privateKey: {
					algorithm:      "ECDSA"
					size:           256
					rotationPolicy: "Never"
				}
				issuerRef: {
					group: "cert-manager.io"
					kind:  "Issuer"
					name:  PrivateCA.bootstrapIssuer
				}

				// The root's name constraints, so the laptop, the claude VM and
				// every pod that trusts it accept a certificate it signed only for
				// this cluster's names: a leaked root key or a mis-issued
				// certificate cannot pass for another cluster's host, or for
				// one outside the garage.
				//
				// Permitted are the DNS subtrees in PrivateCA.permittedDNSDomains
				// (components/private-ca.cue): the cluster's ingressDomain, svc
				// and svc.<dnsDomain>. Every name in PrivateCA.requesters is
				// checked to be within one at render. Every IP address, v4 and
				// v6, is excluded: no certificate the issuer signs has an IP
				// SAN, and a name constraint with no IP subtree would leave IPs
				// unconstrained. A certificate with an email or URI SAN is
				// unconstrained by these, but approver-policy denies any request
				// carrying one, since no policy lists them. Critical, so a
				// client that processes the extension but cannot enforce it
				// refuses the root's certificates rather than trust them
				// unconstrained. Some verifiers ignore a trust anchor's own
				// extensions (RFC 5937); Go, OpenSSL and BoringSSL enforce
				// them.
				//
				// approver-policy cannot pin these: its allowed fields have no
				// name constraints, and it does not look at the extension, so
				// private-ca-root approves the root's request whatever it asks
				// for here. Only this Certificate, from git, sets them.
				//
				// cert-manager does not reissue a certificate whose only change
				// is its name constraints, so a change here reaches a running
				// cluster only with a manual renew (cmctl renew), which, with
				// the key kept, makes a new root certificate the laptop and the
				// claude VM must trust in place of the old one (README.md, "The
				// private CA"). A new cluster's first root has them from the
				// start.
				nameConstraints: {
					critical: true
					permitted: dnsDomains: PrivateCA.permittedDNSDomains
					excluded: ipRanges: ["0.0.0.0/0", "::/0"]
				}
			}
		}

		// A wave after the root's: the issuer reports Ready=False, which
		// Argo CD reads as Degraded, until the root's Secret exists. Before
		// the root's wave it held that wave back, so on a new cluster the
		// root was never issued; after it, the root's Certificate is Ready,
		// so its Secret exists, and the issuer is Ready when it is applied.
		ClusterIssuer: (PrivateCA.issuer): {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "2"
			spec: ca: secretName:                                  PrivateCA.root
		}

		// The root's request, in cert-manager's namespace, from the
		// bootstrap Issuer: the root's common name and subject, and a CA.
		// A request that asks for no subject is denied too, as is one with
		// a DNS name, which this policy does not list.
		CertificateRequestPolicy: (PrivateCA.root): spec: {
			allowed: {
				commonName: {
					required: true
					value:    RootSubject.commonName
				}
				subject: {
					organizations: (#Exactly & {names: RootSubject.subject.organizations}).out
					organizationalUnits: (#Exactly & {names: RootSubject.subject.organizationalUnits}).out
				}
				isCA: true
			}
			selector: {
				issuerRef: {
					group: "cert-manager.io"
					kind:  "Issuer"
					name:  PrivateCA.bootstrapIssuer
				}
				namespace: matchNames: [PrivateCA.namespace]
			}
		}

		// trust-manager's webhook certificate, from its own self-signed
		// Issuer, in cert-manager's namespace: the chart's common name and
		// DNS name, both the Service's cluster name.
		CertificateRequestPolicy: "trust-manager-webhook": spec: {
			let SVC = "\(TrustManager.name).\(TrustManager.namespace).svc"
			allowed: {
				commonName: {
					required: true
					value:    SVC
				}
				dnsNames: (#Exactly & {names: [SVC]}).out
				isCA: false
			}
			selector: {
				issuerRef: {
					group: "cert-manager.io"
					kind:  "Issuer"
					name:  TrustManager.name
				}
				namespace: matchNames: [TrustManager.namespace]
			}
		}

		// A persistence layer's Valkey (PersistenceLayer.valkey,
		// components/persistence-layer.cue): its CA, from the self-signed
		// Issuer of its own namespace, and its server certificate, from the
		// CA Issuer of the same namespace, for the valkey Service's full name
		// in that namespace alone. Only in a namespace of a persistence
		// layer, which the platform alone labels with its root kind
		// (KRO.app.claim.rootKindLabel), and only from those two Issuers,
		// which are namespaced: a CA of the layer's own, which nothing but
		// the layer's members trust, through REDIS_CA_PEM.
		if PersistenceLayer.enabled {
			let V = PersistenceLayer.valkey
			let Selector = {
				group:     "cert-manager.io"
				kind:      "Issuer"
				namespace: matchLabels: (KRO.app.claim.rootKindLabel): PersistenceLayer.layer.kind
			}
			CertificateRequestPolicy: (V.policies.ca): spec: {
				allowed: {
					commonName: {
						required: true
						value:    V.ca.commonName
					}
					isCA: true
				}
				selector: {
					issuerRef: {
						group: Selector.group
						kind:  Selector.kind
						name:  V.selfSigned
					}
					namespace: Selector.namespace
				}
			}
			CertificateRequestPolicy: (V.policies.server): spec: {
				allowed: {
					dnsNames: {
						required: true
						values: ["\(V.name).*.svc.\(Cluster.network.dnsDomain)"]
						validations: [{
							rule:    "self == '\(V.name).' + cr.namespace + '.svc.\(Cluster.network.dnsDomain)'"
							message: "must be the \(V.name) Service's full name in the request's own namespace"
						}]
					}
					usages: ["digital signature", "key encipherment", "server auth"]
					isCA: false
				}
				selector: {
					issuerRef: {
						group: Selector.group
						kind:  Selector.kind
						name:  V.ca.issuer
					}
					namespace: Selector.namespace
				}
			}
		}

		// A managed data service's CA and server certificate (DataServices,
		// components/data-services.cue): the CA from the self-signed Issuer
		// of the service's own namespace, by its common name, and the server
		// certificate from the CA Issuer of the same namespace, for the data
		// Service's full name in that namespace alone. Only in a namespace of
		// the kind, labelled with its product and with the instance kind KRO
		// stamps on the Namespace a record of the kind made, which no
		// definition can set and Argo CD may not write (app-argocd-guard),
		// and only from those two namespaced Issuers. The CA's name
		// constraints, which permit the service's host alone, are the
		// definition's: approver-policy has no allowed field for them
		// (above), so only the Certificate the definition renders sets
		// them.
		if DataServices.enabled {
			for _, K in DataServices.kinds {
				let D = DataServices[K.product]
				let Selector = {
					group: "cert-manager.io"
					kind:  "Issuer"
					namespace: matchLabels: {
						(DataServices.label):  K.product
						(KRO.instanceKindLabel): K.record.kind
					}
				}
				CertificateRequestPolicy: (D.policies.ca): spec: {
					allowed: {
						commonName: {
							required: true
							value:    D.commonName
						}
						isCA: true
					}
					selector: {
						issuerRef: {
							group: Selector.group
							kind:  Selector.kind
							name:  D.issuers.selfSigned
						}
						namespace: Selector.namespace
					}
				}
				CertificateRequestPolicy: (D.policies.server): spec: {
					allowed: {
						dnsNames: {
							required: true
							values: ["\(D.service).*.svc.\(Cluster.network.dnsDomain)"]
							validations: [{
								rule:    "self == '\(D.service).' + cr.namespace + '.svc.\(Cluster.network.dnsDomain)'"
								message: "must be the \(D.service) Service's full name in the request's own namespace"
							}]
						}
						usages: ["digital signature", "key encipherment", "server auth"]
						isCA: false
					}
					selector: {
						issuerRef: {
							group: Selector.group
							kind:  Selector.kind
							name:  D.issuers.ca
						}
						namespace: Selector.namespace
					}
				}
			}
		}

		// One policy per namespace in PrivateCA.requesters with an entry this
		// cluster renders, from the ClusterIssuer: every name, usage and
		// common name those entries list, and no CA. A field the policy leaves
		// out, such as usages for a namespace whose Certificates set none, is
		// one a request may not carry at all.
		for NS, Entries in PrivateCA.requesters
		let Certificates = [for C in Entries if C._rendered {C}]
		if len(Certificates) > 0 {
			let DNSNames = list.SortStrings(list.FlattenN([for C in Certificates {C.dnsNames}], 1))
			let Usages = list.SortStrings(list.FlattenN([for C in Certificates if C.usages != _|_ {C.usages}], 1))
			let CommonNames = list.SortStrings([for C in Certificates if C.commonName != _|_ {C.commonName}])

			CertificateRequestPolicy: "\(PrivateCA.issuer)-\(NS)": spec: {
				allowed: {
					dnsNames: (#Exactly & {names: DNSNames}).out
					if len(Usages) > 0 {
						usages: Usages
					}

					// A common name is a string, not a list, so a CEL rule
					// lists the ones allowed, with no wildcard.
					if len(CommonNames) > 0 {
						commonName: validations: [{
							rule:    "self in \(json.Marshal(CommonNames))"
							message: "must be one of \(strings.Join(CommonNames, ", "))"
						}]
					}
					isCA: false
				}
				selector: {
					issuerRef: PrivateCA.issuerRef
					namespace: matchNames: [NS]
				}
			}
		}

		// The policy that applies to every request, by every issuer, in
		// every namespace, from anyone, and allows nothing: it requires a
		// DNS name from an empty list. With no policy that applies,
		// approver-policy leaves a request unprocessed, pending forever with
		// no condition; with this one it is denied, with a message naming
		// every policy that applied and why each refused. A request another
		// policy allows is still approved: one allowing policy is enough.
		CertificateRequestPolicy: "deny-all": spec: {
			allowed: dnsNames: {
				required: true
				values: []
			}
			selector: issuerRef: {}
		}

		// cert-manager's controller may use the platform policies, wherever
		// the request is. A RoleBinding could grant one in a namespace, but
		// RBAC refuses a binding to a permission its author does not hold,
		// so a project owner cannot grant themselves one.
		let Platform = "approver-policy:platform"
		ClusterRole: (Platform): rules: [{
			apiGroups: ["policy.cert-manager.io"]
			resources: ["certificaterequestpolicies"]
			verbs: ["use"]
			resourceNames: list.SortStrings([
				for K, P in CertificateRequestPolicy if K != "deny-all" {P.metadata.name},
			])
		}]
		ClusterRoleBinding: (Platform): {
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     Platform
			}
			subjects: [{
				kind:      "ServiceAccount"
				name:      CertManager.name
				namespace: CertManager.namespace
			}]
		}

		// Everyone may use deny-all. A request with no user would match no
		// group and stay unprocessed, but cert-manager's webhook, which fails
		// closed, stamps every request (components/cert-manager,
		// disableAutoApproval).
		let DenyAll = "approver-policy:deny-all"
		ClusterRole: (DenyAll): rules: [{
			apiGroups: ["policy.cert-manager.io"]
			resources: ["certificaterequestpolicies"]
			verbs: ["use"]
			resourceNames: [CertificateRequestPolicy["deny-all"].metadata.name]
		}]
		ClusterRoleBinding: (DenyAll): {
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "ClusterRole"
				name:     DenyAll
			}
			subjects: [{
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Group"
				name:     "system:authenticated"
			}]
		}
	}
}).artifact]
