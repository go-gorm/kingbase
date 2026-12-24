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
