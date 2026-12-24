# GORM regression suite

[Testing guide](../../docs/testing.md) · [Compatibility notes](../../docs/compatibility-limitations.md)

The suite runs GORM's core and database tests against a dedicated KingbaseES test database. It creates and drops objects. Configure the SDK and `KINGBASE_DSN` first. From the driver root, run the command for your server mode.

```sh
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash integration/upstream/run-official-gorm-tests.sh mysql -p=1 -parallel=1
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash integration/upstream/run-official-gorm-tests.sh oracle -p=1 -parallel=1
```

The mode argument checks the connection before fixture setup. Omit it to use automatic detection. The runner verifies the [manifest](gorm-baseline.json) against `go.mod` and the archive checksum, extracts a temporary copy, then applies the test patches. It checks the Go test output for missing or incomplete results, including the `gorm.io/gorm/tests` package.

The [upstream archive](https://codeload.github.com/go-gorm/gorm/tar.gz/refs/tags/v1.31.2) contains the unmodified GORM v1.31.2 source under the [MIT license](LICENSE).
