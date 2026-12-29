# The Holos packages in a fork

The files that add the packages of `packages.holos.run/artifacts` to a fork of the distro
with no site directory: the Holos API, `actors`, the static sites and the broker. The
steps are in [Install and upgrade the Holos packages](../../docs/install-packages.md).

```
artifacts/
  README.md                 this file
  holos/                    copy it over holos/ of the fork
    packages.cue            the components that the fork adds, and what the cluster offers
    components/
      artifacts.cue         the one call of the packages
      holos-api/            one directory for each package, which takes its part of the call
      actors/
      static-sites/
      holos-broker/
    cue.mod/
      module.cue            holos/cue.mod/module.cue, with the versions of the packages
      holos.keys            the public key that signs the packages
      holos.sum             what holos module check verified
```

The packages are not in this repository. They have a commercial license,
`LicenseRef-Holos-Commercial`, whose text is in the file `LICENSE` of each. The render gets
them from `quay.io/holos-run`.

The rendertest `TestPackageOff` (`holos/rendertest/package_off_test.go`) renders
`tidepool-large` with these files.
