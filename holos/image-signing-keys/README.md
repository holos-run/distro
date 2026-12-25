# The public keys of the image signers

`<cluster>.pub` is the public half of the key with which that cluster's image signer
says that an image may run in a production project (`holos/components/image-signer.cue`).
`retired/<cluster>-<date>.pub` is an old one, whose signatures still count. How to make a
key and how to rotate it is in [docs/production-images.md](../../docs/production-images.md).
