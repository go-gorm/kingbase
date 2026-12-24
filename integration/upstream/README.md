# Pinned GORM regression baseline

`gorm-v1.31.2.tar.gz` is an unmodified GORM source archive from
<https://codeload.github.com/go-gorm/gorm/tar.gz/refs/tags/v1.31.2>.
The archive includes GORM's MIT license. It contains no gokb SDK.

The source URL, archive root, version, and SHA-256 checksum are recorded in
[`scripts/gorm-baseline.json`](../../scripts/gorm-baseline.json). The preparation
script verifies the version and checksum before extracting into a fresh
directory. Regression patches are applied only to that temporary copy.

After configuring the SDK in the main `go.mod` and the dedicated `KINGBASE_DSN`, the optional runner
executes GORM core and database tests for the selected mode:

```sh
KINGBASE_TEST_ALLOW_DDL=yes bash scripts/run-official-gorm-tests.sh -p=1 -parallel=1
```

The runner requires Bash, Python 3, `patch`, and a Go toolchain satisfying the
upstream modules' own requirements. It creates and drops test objects. Review
the [compatibility limitations](../../docs/compatibility-limitations.md) when
interpreting results; in particular, Oracle empty-string semantics can differ
from the upstream tests' assumptions.
