# Build ingredients

No upstream release notes: golang-port is its own upstream; its notes are its own.

golang-port bakes in no ingredients. Its version is semver: the newest `v<x.y.z>` tag stepped by the
release's committed `release-notes/<tag>/kind`, and `UPSTREAM_VERSION` must say that number. It declares
no release state, which matches the golang lines, which adopt declared state together or not at all
(spec "Out of scope").

## Versioning

- semver

## Trust

The overlay also reads format 3 host denials from golang-port 4.0.0.

- trust: mavergreen-trust 1 and 2: overlay/src/crypto/tls/compiledtrust_table_test.go

## Conformance deviations

- pkg-builder-library: holds the Go lines' pkg builder; its own release publishes only the port tarball
