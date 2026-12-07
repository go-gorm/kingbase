# Testing and validation

Follow [installation](installation.md) to configure the matching SDK in the main
`go.mod`. Run from the adapter checkout; no mode-specific module files are used.

## Build and unit tests

```sh
go build ./...
TZ=UTC go test -race -count=1 .
```

The root Go package uses test doubles and does not connect to a real server.
The race detector needs a supported platform and C compiler. The adapter declares
Go 1.22; the optional upstream GORM tests submodule declares Go 1.24. Also satisfy
the selected SDK's toolchain requirements.

## Real-database integration tests

Prepare dedicated databases/instances in the two documented modes. The test user
needs permissions for the fixtures' schemas, tables, indexes, constraints, and
other tested objects. Obtain and initialize the database and SDK through vendor
channels; this source repository does not install servers or distribute SDKs.

Set `KINGBASE_DSN` to one dedicated test database, then run:

```sh
TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes go test -race -count=1 -v ./integration
```

The harness opens the common DSN with `Open(dsn)`, detects the actual mode, and
runs its corresponding subtests. No mode filter or second DSN is required.
`KINGBASE_DSN` takes precedence over the older two-DSN matrix configuration.
To test the other database, update the SDK replacement in the same `go.mod`,
update `KINGBASE_DSN`, and repeat the commands. Run suites sequentially per database.

For existing development matrices only, unset `KINGBASE_DSN` and set both
`KINGBASE_MYSQL_DSN` and `KINGBASE_ORACLE_DSN`; the old required-DSN gate still
checks both. Filter with `-run='/^mysql$'` or `-run='/^oracle$'` to match the selected SDK.

Without DSNs the integration tests skip. A successful package exit with all
cases skipped is not real-database validation. Inspect executed and skipped
cases using `-v` or `-json`. The required-DSN flag catches missing configuration;
individual mode-specific cases may still legitimately skip.

The tests create/drop reserved fixture objects. Use dedicated test databases
rather than shared business schemas. Oracle's default empty-string-to-NULL
semantics are part of the test conditions, not silently changed by the adapter.

## Native gokb diagnostics

The adapter's procedure tests cover both ordinary and prepared execution,
including NULL OUT resets and switching past empty result sets. Separate
database/sql + gokb controls bypass those adapter fixes. The matched SDKs retain
stale NULL OUT values and lose a subsequent result set when switching before
calling `Next`. Those native controls are opt-in:

```sh
TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_SDK_DIAGNOSTICS=yes \
  go test -count=1 -v ./integration -run='^(TestNullableProcedureOUT|TestSDKResultSetControl)$'
```

This diagnostic run is expected to fail with the documented SDK versions. It
retains the correctness assertions and does not accept the wrong SDK result as
success. Regular integration runs report these three native-only subtests as
skipped; all corresponding adapter regression tests still run. Report native
diagnostics separately from the adapter results.

## Examples and expected failures

Follow the [case matrix](examples/README.md). Negative examples intentionally
exit with status 1 after checking a specific failure. Verify the error cause
and fixture cleanup rather than accepting any nonzero status. `PASS` is printed
only for examples whose process succeeds.

## Optional upstream GORM regression

The [upstream baseline](../testdata/upstream/README.md) contains the source URL,
checksum, extraction tool, and regression patches. The runner applies patches
to a temporary copy and executes upstream core and database tests:

```sh
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash scripts/run-official-gorm-tests.sh -p=1 -parallel=1
```

The runner uses the same main `go.mod` and common `KINGBASE_DSN`, and detects
the server mode before fixture DDL. An optional mysql/oracle argument asserts the
expected mode. It requires
the selected DSN and explicit DDL opt-in. Its result gate validates the Go JSON
stream and required database-test package. Report actual failures; use
[the compatibility notes](compatibility-limitations.md) to distinguish semantic
differences from defects. Default Oracle empty-string semantics can affect
upstream assertions.

## Optional development materials

These are not needed to compile, use, or deploy the dialect:

| Material | Purpose |
| --- | --- |
| `scripts/prepare-official-gorm.py` | Verify and extract the pinned GORM baseline |
| `scripts/run-official-gorm-tests.sh` | Run upstream regression in a temporary copy |
| `scripts/summarize-test-json.py` | Validate and summarize Go test JSON streams |
| `scripts/test_summarize_test_json.py` | Test the summary tool |
| `testdata/upstream/` | Store the GORM source archive for optional regression |

The optional runner needs Bash, Python 3, and `patch`; the Go adapter does not.
Python-tool tests can be run separately with
`PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_*.py'`.
Keep the baseline archive if using the runner; it contains no gokb SDK.

## Reproducible reports

Record the adapter source version/hash, Go/GORM versions, server versions/modes,
SDK archive names, commands, executed/pass/fail/skip counts, and relevant settings.
Keep credentials, local SDK source, and machine-specific paths out of public
reports and build artifacts. A documentation smoke test does not substitute for
the full upstream regression needed for a release decision.

See [public-source validation](release-validation.md) for the complete upstream
results and known differences. Earlier validation reports describe their own
source snapshots and are not substituted for a run of the current source.
