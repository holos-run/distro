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
//   - marina: the layer workflows' worker on shipyard calls marina's
//     machines-api as the creator client, and deploys with fly through it
//     (MachinesAPI.creatorClient.worker). Valid until 2036-11-22.
//   - treasury: the same worker calls treasury's machines-api, since the
//     demo's layer and previews moved there (MachinesAPI.creatorClient.worker
//     target). Valid until 2036-12-09.
//   - ate1: the render worker on shipyard pushes to ate1's Quay and
//     promotes into it (RenderWorker.targets, components/render-worker.cue),
//     whose certificate this root issues. Valid until 2036-12-05.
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
ClusterRoots: marina: """
	-----BEGIN CERTIFICATE-----
	MIICnDCCAkKgAwIBAgIUEUh6clY5Tb1Xu77jrpzMQ0ayIjUwCgYIKoZIzj0EAwIw
	cDEfMB0GA1UEChMWQmFuayBvZiB0aGUgU2FsaXNoIFNlYTEdMBsGA1UECxMUbWFy
	aW5hLmJhbmsuaW50ZXJuYWwxLjAsBgNVBAMTJUJhbmsgb2YgdGhlIFNhbGlzaCBT
	ZWEgbWFyaW5hIHJvb3QgQ0EwHhcNMjYxMTI1MTUzMzQ2WhcNMzYxMTIyMTUzMzQ2
	WjBwMR8wHQYDVQQKExZCYW5rIG9mIHRoZSBTYWxpc2ggU2VhMR0wGwYDVQQLExRt
	YXJpbmEuYmFuay5pbnRlcm5hbDEuMCwGA1UEAxMlQmFuayBvZiB0aGUgU2FsaXNo
	IFNlYSBtYXJpbmEgcm9vdCBDQTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABAzI
	Xyq7AnpOfGZm/Xu7WEark1HFE84a6tLRy2tyh+T3I3+LzK2bxDl9jp/+lTfWKaMJ
	MDLksiK5eMjYnRm00UqjgbkwgbYwDgYDVR0PAQH/BAQDAgKkMA8GA1UdEwEB/wQF
	MAMBAf8wHQYDVR0OBBYEFHJKAm+KxL3RXbK//yz/hkuvHLy5MHQGA1UdHgEB/wRq
	MGigNDAWghRtYXJpbmEuYmFuay5pbnRlcm5hbDAFggNzdmMwE4IRc3ZjLmNsdXN0
	ZXIubG9jYWyhMDAKhwgAAAAAAAAAADAihyAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
	AAAAAAAAAAAAADAKBggqhkjOPQQDAgNIADBFAiBe6t2O2CsUjoGuqFD2rbnxQvqz
	lcuSrEMOwwkEpnfaRgIhALKwNKWpBFmX/MhAnl1aeKu7C6TlOoPRk7TdKIPesw/G
	-----END CERTIFICATE-----
	"""
ClusterRoots: treasury: """
	-----BEGIN CERTIFICATE-----
	MIICpjCCAkygAwIBAgIUCDBLuS27VTqRm3AGc6UsDHpWJoAwCgYIKoZIzj0EAwIw
	dDEfMB0GA1UEChMWQmFuayBvZiB0aGUgU2FsaXNoIFNlYTEfMB0GA1UECxMWdHJl
	YXN1cnkuYmFuay5pbnRlcm5hbDEwMC4GA1UEAxMnQmFuayBvZiB0aGUgU2FsaXNo
	IFNlYSB0cmVhc3VyeSByb290IENBMB4XDTI2MTIxMjA2MzQ0NVoXDTM2MTIwOTA2
	MzQ0NVowdDEfMB0GA1UEChMWQmFuayBvZiB0aGUgU2FsaXNoIFNlYTEfMB0GA1UE
	CxMWdHJlYXN1cnkuYmFuay5pbnRlcm5hbDEwMC4GA1UEAxMnQmFuayBvZiB0aGUg
	U2FsaXNoIFNlYSB0cmVhc3VyeSByb290IENBMFkwEwYHKoZIzj0CAQYIKoZIzj0D
	AQcDQgAE6VGLipej86Aqt0StVE1viR4DjzSD+oqFB9p8x3M97GDydMVeRgHVu2st
	Y4UdRwhj4w00qbaVkGO7Zesb3WHMMaOBuzCBuDAOBgNVHQ8BAf8EBAMCAqQwDwYD
	VR0TAQH/BAUwAwEB/zAdBgNVHQ4EFgQUYZIIwqiqrzfDJDmF7EmvRD23xNwwdgYD
	VR0eAQH/BGwwaqA2MBiCFnRyZWFzdXJ5LmJhbmsuaW50ZXJuYWwwBYIDc3ZjMBOC
	EXN2Yy5jbHVzdGVyLmxvY2FsoTAwCocIAAAAAAAAAAAwIocgAAAAAAAAAAAAAAAA
	AAAAAAAAAAAAAAAAAAAAAAAAAAAwCgYIKoZIzj0EAwIDSAAwRQIhAN+qoA5Emw9/
	CAHQT5YZR6v3Zt7LQlB9aJz7lZmAUjWmAiA6V9rlEt2qRhN5GqESeZ2GiTvvAwVX
	mlrlQurWTM1WCw==
	-----END CERTIFICATE-----
	"""
ClusterRoots: ate1: """
	-----BEGIN CERTIFICATE-----
	MIICkzCCAjigAwIBAgIUeDcoTGM1Nc+vhlO7lVabeZDyCZQwCgYIKoZIzj0EAwIw
	bDEfMB0GA1UEChMWQmFuayBvZiB0aGUgU2FsaXNoIFNlYTEbMBkGA1UECxMSYXRl
	MS5iYW5rLmludGVybmFsMSwwKgYDVQQDEyNCYW5rIG9mIHRoZSBTYWxpc2ggU2Vh
	IGF0ZTEgcm9vdCBDQTAeFw0yNjEyMDgwNjQwNDdaFw0zNjEyMDUwNjQwNDdaMGwx
	HzAdBgNVBAoTFkJhbmsgb2YgdGhlIFNhbGlzaCBTZWExGzAZBgNVBAsTEmF0ZTEu
	YmFuay5pbnRlcm5hbDEsMCoGA1UEAxMjQmFuayBvZiB0aGUgU2FsaXNoIFNlYSBh
	dGUxIHJvb3QgQ0EwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAR0LTSW6tF1fG4t
	Zdbr4BYuAs1Spo++o4NqSiY0nWZ8ZnHyJMeQcLPDuDATM7j79Do0FxLqEdFWtZhq
	mrsiQnn9o4G3MIG0MA4GA1UdDwEB/wQEAwICpDAPBgNVHRMBAf8EBTADAQH/MB0G
	A1UdDgQWBBRxBNfBAgui0wmb6ZU1pTQfWCuFKDByBgNVHR4BAf8EaDBmoDIwFIIS
	YXRlMS5iYW5rLmludGVybmFsMAWCA3N2YzATghFzdmMuY2x1c3Rlci5sb2NhbKEw
	MAqHCAAAAAAAAAAAMCKHIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
	MAoGCCqGSM49BAMCA0kAMEYCIQCg6Pnz+yF28xF4RnI8djh5EThAhrFhAE+VP2aq
	N4+NsQIhAKJdZ7UaWUvBnv/WKfcyFhyE4WgPfjgqDDaiq8Hcq73A
	-----END CERTIFICATE-----
	"""
