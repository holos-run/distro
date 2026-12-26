package holos

// ClusterRoots are the private roots of the clusters another cluster
// trusts, by cluster name, in PEM: each cluster's private CA root
// (components/private-ca.cue), which the cluster makes itself and which is
// public. The cluster's own root is read in the cluster, from the bundle
// trust-manager writes (PrivateCA.bundle); this list is only for a root a
// cluster must trust from another, copied here from the other cluster's
// providers/talos state, trusted-roots.yaml, which talosvm trust read from
// it. It holds the root until it expires, so a rebuild of the cluster that
// makes a new root must copy the new one here.
//
// A render worker pushes to each other cluster's Quay and promotes into the
// cluster (RenderWorker.targets, render-targets.cue), and trusts the root that
// issues that Quay's certificate. The garage's roots are in its site directory
// (docs/sites.md), beside the targets.
ClusterRoots: [string]: =~"^-----BEGIN CERTIFICATE-----\n"
