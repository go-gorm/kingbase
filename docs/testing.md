# Testing

[Installation](installation.md) · [Example cases](examples/README.md) · [Contributing](../CONTRIBUTING.md)

Run the commands from the dialect checkout with the gokb driver for the selected server. Use a dedicated, disposable database. The integration tests create and drop objects, including the fixed schemas `gorm_kb_accept_scope_a` and `gorm_kb_accept_scope_b`. Reserve both names for the tests. Run one suite at a time per database.

## Build and unit tests

The root package tests use test doubles. Race detection requires a supported system and C compiler.

```sh
go build -mod=readonly ./...
go vet -mod=readonly ./...
TZ=UTC go test -mod=readonly -race -count=1 .
```

## Integration tests

Follow the [source testing steps](../README.md#test-from-source) to configure the gokb driver and `KINGBASE_DSN` for the test database. The read-only check runs first. The regular suite runs with race detection only if the server matches the expected mode. For Oracle mode, replace `mysql` with `oracle`.

`KINGBASE_TEST_SDK_DIAGNOSTICS` is off by default. You can leave it unset. The subshell below sets it to `no` to override any diagnostics enabled in the parent shell.

```sh
(
  export TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_SDK_DIAGNOSTICS=no
  KINGBASE_TEST_EXPECT_MODE=mysql go test -count=1 -v -run '^TestDatabaseMode$' ./integration &&
    go test -race -count=1 -v ./integration
)
```

The required-DSN flag prevents missing connection settings from turning the entire suite into skips. Review the output for mode-specific skips. To switch modes, update the gokb driver path and DSN and rerun the checks.

`KINGBASE_DSN` takes precedence. With it unset, the harness also accepts `KINGBASE_MYSQL_DSN` and `KINGBASE_ORACLE_DSN`. Required mode then checks that both are present. Filter subtests using `-run='/^mysql$'` or `-run='/^oracle$'` to match the selected gokb driver.

### Check the time zone

The read-only check reports the database session time zone as `session_timezone`. The `TZ` variable sets the Go process's local time zone. To use UTC for both, set `TimeZone=UTC` in a keyword-value `KINGBASE_DSN`. You can also keep `Asia/Shanghai` as the session time zone. Neither option requires changing the server default.

Two values can represent the same instant in different time zones. For columns that store a date and clock time, the tests compare the individual fields at the column's precision.

| Column type | MySQL mode | Oracle mode |
| --- | --- | --- |
| Default `time.Time` | `DATETIME`, date and clock time | `TIMESTAMPTZ`, instant |
| `TIMESTAMP` | Instant | Date and clock time |
| `TIMESTAMPTZ` | Instant | Instant |
| `DATETIME` | Date and clock time | Date and clock time |
| `DATE` | Date only | Date and clock time to the second |
| `TIME` | Clock time including fractional seconds | Clock time including fractional seconds |

## Native gokb diagnostics

`KINGBASE_TEST_SDK_DIAGNOSTICS` is an optional integration test environment variable. Only lowercase `yes` enables three additional checks that call gokb directly through `database/sql`. With the variable unset, empty or set to `no`, the read-only check reports `sdk_diagnostics=false`. The regular suite still tests OUT parameters and multiple result sets through the dialect.

Enable diagnostics just for the following command. It checks whether a reused OUT parameter resets to NULL with and without a prepared statement, and whether skipping an empty first result set exposes the next one.

```sh
TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_SDK_DIAGNOSTICS=yes \
  go test -count=1 -v -run='^(TestNullableProcedureOUT|TestSDKResultSetControl)$/^(mysql|oracle)$/^(sdk-exec|jump-empty-first)$' ./integration
```

The [tested versions of gokb](installation.md) fail all three checks, so `go test` exits with a nonzero status. Record these results separately. If you set `KINGBASE_TEST_SDK_DIAGNOSTICS=yes` for the full suite, any failed diagnostic causes the package to report `FAIL`.

## Upstream GORM regression

The [upstream suite](../integration/upstream/README.md) requires Go 1.24 or later for the GORM test module, Bash, Python 3 and `patch`. Its DDL opt-in applies only to that runner. The regular integration tests above also write data.

Oracle's default empty-string handling affects some upstream assertions. Report default and connection-specific results separately. Keep the Go, gokb and server versions, compatibility mode, command, actual passes, failures and skips with each run. See the [compatibility notes](compatibility-limitations.md) and [validation results](release-validation.md).
