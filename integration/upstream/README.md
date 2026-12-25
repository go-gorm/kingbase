# Upstream GORM regression

[Dialect testing](../../docs/testing.md) · [Validation results](../../docs/release-validation.md#adapted-upstream-gorm-regression) · [Compatibility](../../docs/compatibility-limitations.md)

## Coverage

This suite runs tests from GORM v1.31.2 to check how GORM behaves on KingbaseES. Use `go test ./integration` for routine dialect testing. Run this suite separately when upgrading GORM, changing the dialect or investigating differences between databases.

| Scope | What it checks |
| --- | --- |
| GORM core and helper packages | Framework behavior such as model parsing, statement building and callbacks |
| `gorm.io/gorm/tests` | CRUD, associations, transactions and migrations on a live database through the KingbaseES dialect and the gokb driver |

The runner checks the GORM dependency version and the SHA-256 of the [upstream archive](https://codeload.github.com/go-gorm/gorm/tar.gz/refs/tags/v1.31.2) against the [manifest](gorm-baseline.json). It extracts the archive into a temporary directory and applies test patches for the KingbaseES connection and database-specific assertions. The GORM core implementation and the gokb driver stay unchanged. The archive is distributed under the [MIT license](LICENSE).

## Run the suite

Check the [test prerequisites](../../docs/testing.md#upstream-gorm-regression). [Configure gokb in the dialect checkout](../../docs/installation.md#build-the-dialect-from-source). Point `KINGBASE_DSN` at a disposable test database. The suite creates and drops database objects. Confirm the target and run the command for your server mode from the dialect repository root.

```sh
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash integration/upstream/run-official-gorm-tests.sh mysql -p=1 -parallel=1
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash integration/upstream/run-official-gorm-tests.sh oracle -p=1 -parallel=1
```

The mode argument checks the connection before fixture setup. Omit it for automatic detection. To save individual results, set `KINGBASE_TEST_SUMMARY` to a writable JSON file path. Choose a separate file for each run.

## Interpret results

The summary counts top-level passes, failures and skips. It lists skipped subtests separately. Check the exit status and failing test names. `Verified test outcomes` means the result stream is complete and may still include failed tests. `INVALID` indicates missing or incomplete results, for example if the database package ran no tests.

Oracle mode converts empty strings to NULL by default. To compare behavior, record the default result first. Then set `ora_input_emptystr_isnull=off` on the test connection only and rerun. Report both results separately.
