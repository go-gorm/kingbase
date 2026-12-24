# GORM driver for KingbaseES

[简体中文](README.zh-CN.md)

Use GORM v2 with KingbaseES in MySQL or Oracle compatibility mode.
The driver uses `gorm.io/gorm v1.31.2` and the `kingbase.com/gokb` SDK supplied by Kingbase.

## Connect to KingbaseES

Choose the [SDK for your server](docs/installation.md) and extract it outside the
project. In your application's module, point Go to the directory containing
the SDK's `go.mod`. For a local checkout of this driver, set both paths.

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
go mod edit -replace=gorm.io/driver/kingbase=/path/to/kingbase
```

Use the same connection code for both modes.

```go
import (
    "gorm.io/driver/kingbase"
    "gorm.io/gorm"
)

func connect(dsn string) (*gorm.DB, error) {
    return gorm.Open(kingbase.Open(dsn), &gorm.Config{})
}
```

Save the [complete program](docs/usage.md#connect-and-query) as `main.go`,
set `KINGBASE_DSN` to your connection string, then run `go mod tidy` and
`go run .`. The program reports the detected mode and the result of a read-only query.

The driver runs `SHOW database_mode` when it connects. Both SDKs use the same
Go module path, so switching SDKs requires a rebuild.

## Test from source

Run these commands **from the driver repository root**. Use a disposable test database. The integration tests create and drop tables and the fixed schemas `gorm_kb_accept_scope_a` and `gorm_kb_accept_scope_b`.

Replace the SDK path and connection placeholders and configure TLS for your environment. This local example uses MySQL mode. For Oracle mode, change `mysql` to `oracle`. The last command runs a read-only connection check.

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
go mod tidy
export KINGBASE_DSN='host=HOST port=PORT user=USER password=PASSWORD dbname=TEST_DB sslmode=disable TimeZone=UTC'
export TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes
KINGBASE_TEST_EXPECT_MODE=mysql go test -count=1 -v -run '^TestDatabaseMode$' ./integration
```

- `TZ` sets the Go process's local time zone. `TimeZone` in the DSN sets the database session time zone. You can replace either `UTC` value with `Asia/Shanghai` independently. Check `session_timezone` in the output to verify the session setting.
- `KINGBASE_TEST_REQUIRE_DSN=yes` makes missing connection settings fail the tests instead of skipping the suite.
- **Leave `KINGBASE_TEST_SDK_DIAGNOSTICS` unset** for regular tests. The default output is `sdk_diagnostics=false`. Only lowercase `yes` enables three additional [direct gokb diagnostics](docs/testing.md#native-gokb-diagnostics). Any failed diagnostic makes the package report `FAIL`. If diagnostics are enabled, run `unset KINGBASE_TEST_SDK_DIAGNOSTICS` and repeat the check.

Once the check passes and you have verified `mode`, `database` and `schema`, run the unit and integration tests.

```sh
go test -count=1 . && go test -count=1 -v ./integration
```

Both commands should report `ok`. If you see `FAIL`, use the [troubleshooting guide](docs/troubleshooting.md#the-integration-package-reports-fail) to identify the failing subtest.

## Guides

- [Installation and SDK versions](docs/installation.md)
- [Queries, transactions and configuration](docs/usage.md)
- [Runnable examples](docs/examples/README.md)
- [Compatibility and limitations](docs/compatibility-limitations.md)
- [Troubleshooting](docs/troubleshooting.md)
- [Testing](docs/testing.md) and [contributing](CONTRIBUTING.md)

## License

The driver is available under the [MIT license](LICENSE).
Obtain the gokb SDK separately under Kingbase's terms.
