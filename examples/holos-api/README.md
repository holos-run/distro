# The Holos API in a fork

The files that add the Holos API to a fork of the distro with no site directory. The
steps are in [Packages](../../docs/packages.md#add-the-holos-api-to-a-fork).

```
holos-api/
  README.md                this file
  holos/                   copy it over holos/ of the fork
    holos-api.cue          names the component that the fork adds
    components/holos-api/  the call of the package
    cue.mod/
      module.cue           holos/cue.mod/module.cue, with the package's version
      holos.keys           the public key that signs the package
      holos.sum            what holos module check verified
```

With a site directory, the same files go in its `cue/`, and the fork stays as it is.

The package, `packages.holos.run/api`, is not in this repository. It has a commercial
license, `LicenseRef-Holos-Commercial`, whose text is in the package's `LICENSE`. The
render gets it from `quay.io/holos-run`.

The rendertest `TestHolosAPIExample` (`holos/rendertest/holos_api_example_test.go`)
renders the example cluster with these files and no Quay.
