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
//   - shipyard: marina's machines-api checks the token of the creator
//     client previews-worker, which shipyard's realm issues, against the
//     realm's keys, fetched over shipyard's ingress
//     (MachinesAPI.creatorClient). Valid until 2036-11-28.
ClusterRoots: [string]: =~"^-----BEGIN CERTIFICATE-----\n"
ClusterRoots: shipyard: """
	-----BEGIN CERTIFICATE-----
	MIICpTCCAkygAwIBAgIUA5pmQ6a2SbAEs2LZ+c6HJYGGVGEwCgYIKoZIzj0EAwIw
	dDEfMB0GA1UEChMWQmFuayBvZiB0aGUgU2FsaXNoIFNlYTEfMB0GA1UECxMWc2hp
	cHlhcmQuYmFuay5pbnRlcm5hbDEwMC4GA1UEAxMnQmFuayBvZiB0aGUgU2FsaXNo
	IFNlYSBzaGlweWFyZCByb290IENBMB4XDTI2MTIwMTA0MzA0MloXDTM2MTEyODA0
	MzA0MlowdDEfMB0GA1UEChMWQmFuayBvZiB0aGUgU2FsaXNoIFNlYTEfMB0GA1UE
	CxMWc2hpcHlhcmQuYmFuay5pbnRlcm5hbDEwMC4GA1UEAxMnQmFuayBvZiB0aGUg
	U2FsaXNoIFNlYSBzaGlweWFyZCByb290IENBMFkwEwYHKoZIzj0CAQYIKoZIzj0D
	AQcDQgAERzzbLCrxdOBt2X9SMNI+/JLVmWsdY6CPaHpKoBmJhYU6L6Q3/3/fXYEH
	uwnMS5Myoz4Hnxa5gSbUbh2BqC+LLaOBuzCBuDAOBgNVHQ8BAf8EBAMCAqQwDwYD
	VR0TAQH/BAUwAwEB/zAdBgNVHQ4EFgQUC0ptssqfVvmBU+HSqbNEYxtgdOswdgYD
	VR0eAQH/BGwwaqA2MBiCFnNoaXB5YXJkLmJhbmsuaW50ZXJuYWwwBYIDc3ZjMBOC
	EXN2Yy5jbHVzdGVyLmxvY2FsoTAwCocIAAAAAAAAAAAwIocgAAAAAAAAAAAAAAAA
	AAAAAAAAAAAAAAAAAAAAAAAAAAAwCgYIKoZIzj0EAwIDRwAwRAIgbM/adJEgCcOt
	Aem4/yxvzMSsw1oEHIconILbAKPggfgCIGSJ8Gp2AVwPSvDZV49BQBxKtKeBhbvB
	SpZ73w7cc0O9
	-----END CERTIFICATE-----
	"""
