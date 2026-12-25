# GORM v2 dialect for KingbaseES

[简体中文](README.zh-CN.md)

`gorm.io/driver/kingbase` is the GORM v2 dialect for KingbaseES in MySQL and Oracle compatibility modes. The dialect generates SQL and handles differences between modes. It connects through the Kingbase Go driver, `kingbase.com/gokb`.

## Connect to KingbaseES

Follow the [installation guide](docs/installation.md) to configure the gokb driver for your server. The dialect detects the mode when it connects, so the same code works in both modes.

Save the example as `main.go` and set the port, user, password and database name for your local test database.

```go
package main

import (
    "fmt"
    "log"

    "gorm.io/driver/kingbase"
    "gorm.io/gorm"
)

func main() {
    dsn := "host=127.0.0.1 port=54321 user=USER password=PASSWORD dbname=test sslmode=disable TimeZone=UTC"
    db, err := gorm.Open(kingbase.Open(dsn), &gorm.Config{})
    if err != nil {
        log.Fatal(err)
    }
    pool, err := db.DB()
    if err != nil {
        log.Fatal(err)
    }
    defer pool.Close()
    fmt.Println("connected to", db.Dialector.Name())
}
```

Run `go mod tidy` and `go run .` in the application module. A successful connection prints `connected to kingbase`. The example uses `sslmode=disable` for local testing only. For deployment, configure TLS and [read the DSN from the environment](docs/usage.md#connect-and-query) to keep credentials out of source code.

## Test from source

Run these commands **from the dialect repository root**. Use a disposable test database. The integration tests create and drop tables and the fixed schemas `gorm_kb_accept_scope_a` and `gorm_kb_accept_scope_b`.

Replace the gokb driver path and connection placeholders and configure TLS for your environment. This local example uses MySQL mode. For Oracle mode, change `mysql` to `oracle`. The last command runs a read-only connection check.

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/gokb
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

### Upstream GORM regression

`go test ./integration` checks this dialect. To exercise GORM features such as models, queries, associations and migrations on KingbaseES, run the [upstream GORM suite](integration/upstream/README.md) separately. It runs the GORM v1.31.2 core tests and the adapted database tests through this dialect on a disposable database. The [validation report](docs/release-validation.md#adapted-upstream-gorm-regression) counts top-level tests separately.

## Guides

- [Installation and driver versions](docs/installation.md)
- [Queries, transactions and configuration](docs/usage.md)
- [Runnable examples](docs/examples/README.md)
- [Compatibility and limitations](docs/compatibility-limitations.md)
- [Troubleshooting](docs/troubleshooting.md)
- [Testing](docs/testing.md) and [contributing](CONTRIBUTING.md)

## License

The dialect is available under the [MIT license](LICENSE).
Obtain the gokb driver separately under Kingbase's terms.
