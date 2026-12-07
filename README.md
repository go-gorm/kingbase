# GORM Kingbase Driver

[中文说明](README.zh-CN.md)

A GORM v2 dialector for KingbaseES MySQL and Oracle compatibility modes, using
original vendor-supplied `kingbase.com/gokb`. GORM is pinned to `v1.31.2`.
Obtain the matching gokb SDK separately from Kingbase; this repository does not distribute it.

## Quick Start

After [configuring the SDK and module](docs/installation.md), use the same
GORM entry point for either compatibility mode:

```go
import (
  "gorm.io/driver/kingbase"
  "gorm.io/gorm"
)

db, err := gorm.Open(kingbase.Open(dsn), &gorm.Config{})
```

`Open` detects the mode using `SHOW database_mode`. The package implements
GORM's `Dialector` and `Migrator` interfaces without modifying GORM or gokb.

## Configure one go.mod

The adapter declares Go 1.22; also satisfy the SDK's toolchain requirements.
Building and using the adapter requires neither Python nor configuration scripts.
In the adapter checkout, use the SDK directory containing its `go.mod`:

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
go mod tidy
go build ./...
```

Keep one main `go.mod` and its `go.sum`. To select another SDK, update the same
replacement and rebuild. Both vendor SDKs declare `kingbase.com/gokb`; automatic
server-mode detection does not replace the SDK compiled into an application.
See [installation](docs/installation.md) for tested versions and consumer setup.

## Connect using one DSN

```sh
export KINGBASE_DSN='host=YOUR_HOST port=YOUR_PORT user=YOUR_USER password=YOUR_PASSWORD dbname=YOUR_DATABASE sslmode=disable'
go run ./cmd/autodetect
```

The probe is read-only. Application code uses the same connection entry:

```go
db, err := gorm.Open(kingbase.Open(dsn), &gorm.Config{})
```

Here `kingbase` aliases this module. `Open(dsn)` detects the actual mode using
`SHOW database_mode`; callers need not choose mysql or oracle. See the
[complete connection program](docs/usage.md#complete-connection-program).

For a local source review, the application's main `go.mod` must replace both
the adapter and gokb. Dependency-module replacements do not propagate. A published
adapter version can be used only after that version actually exists.

## Test and explore

After configuring the SDK, run from the adapter checkout:

```sh
TZ=UTC go test -race -count=1 .
# Set KINGBASE_DSN to a dedicated test database; fixtures are created and dropped.
TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes go test -race -count=1 -v ./integration
```

Integration tests detect the mode from the common DSN. Python tools and
`testdata/upstream/` are optional development materials, not application dependencies.

- [Installation and SDK configuration](docs/installation.md)
- [Connection, CRUD, parameters, and configuration](docs/usage.md)
- [Executable examples and expected exit statuses](docs/examples/README.md)
- [Testing, optional scripts, and reproducible validation](docs/testing.md)
- [Recorded public-source validation](docs/release-validation.md)
- [Troubleshooting](docs/troubleshooting.md)
- [Compatibility details and known limitations](docs/compatibility-limitations.md)

Source code and unit tests live at the module root. `integration/` contains
database tests; `cmd/autodetect` is a read-only connection probe; `docs/examples/`
contains runnable examples. See [contributing](CONTRIBUTING.md) for CI setup.

## License

The adapter uses the [MIT license](LICENSE). Obtain and use the vendor SDK
separately under the vendor's terms.
