# Contributing

The module is `gorm.io/driver/kingbase`, with GORM fixed at `v1.31.2`.
Keep database-specific behavior in this driver. Do not modify or redistribute
the vendor's gokb SDK. Follow the [installation guide](docs/installation.md)
to obtain the matching SDK and configure its local replacement.

## Local validation

```sh
go build ./...
go vet ./...
TZ=UTC go test -race -count=1 .
# Configure KINGBASE_DSN for a dedicated, disposable test database.
TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes go test -race -count=1 ./integration
```

Run each compatibility mode with its matching SDK. Include the server and SDK
versions, commands, failures and skips in the PR description. Do not commit
local `replace` paths, connection credentials, vendor binaries, or SDK sources.
See [testing](docs/testing.md) for upstream regression and known differences.

## GitHub Actions

`tests.yml` runs source checks on pushes and pull requests. These checks do not
compile the adapter or claim real-database coverage: even offline Go unit tests
need the separately obtained gokb SDK.

`sdk-tests.yml` is an optional, manually dispatched workflow for a trusted
self-hosted Linux runner labelled `kingbase`. It has no pull-request trigger.
The runner must have a C compiler, Bash, Python 3, and both SDKs installed under
their vendor terms. Administrators configure these repository variables and
secrets before dispatching a reviewed ref:

| Setting | Kind | Meaning |
| --- | --- | --- |
| `KINGBASE_MYSQL_GOKB_DIR` | Variable | MySQL-mode SDK module directory on the runner |
| `KINGBASE_ORACLE_GOKB_DIR` | Variable | Oracle-mode SDK module directory on the runner |
| `KINGBASE_MYSQL_DSN` | Secret | Dedicated MySQL-mode test database |
| `KINGBASE_ORACLE_DSN` | Secret | Dedicated Oracle-mode test database |

Each job builds, vets, and runs race-enabled unit and integration tests. The
jobs run sequentially and do not upload SDK files or database logs as artifacts.
Maintainers may use their own licensed CI environment instead.
