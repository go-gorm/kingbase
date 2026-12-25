# Contributing

Keep KingbaseES-specific behavior in `gorm.io/driver/kingbase`. The dialect uses `gorm.io/gorm v1.31.2`. Obtain the [matching gokb driver](docs/installation.md) separately. Leave gokb source and archives, local paths and credentials out of commits.

## Before opening a pull request

Follow the [testing guide](docs/testing.md) with each server and gokb driver combination. Include a regression test for changes in behavior. Report the commands, versions, failures and skipped cases, including any differences between compatibility modes.

## Continuous integration

`tests.yml` checks formatting, patch whitespace, shell syntax and regression result handling on pushes and pull requests. These source checks run without the gokb driver.

The manually triggered `sdk-tests.yml` workflow runs on a trusted, self-hosted Linux runner labelled `kingbase`. Install a C compiler, Bash and both licensed versions of the gokb driver on the runner. Use dedicated test databases and dispatch only reviewed revisions. Configure the following repository variables and secrets.

| Setting | Kind | Value |
| --- | --- | --- |
| `KINGBASE_MYSQL_GOKB_DIR` | Variable | gokb module directory for MySQL mode |
| `KINGBASE_ORACLE_GOKB_DIR` | Variable | gokb module directory for Oracle mode |
| `KINGBASE_MYSQL_DSN` | Secret | MySQL test connection |
| `KINGBASE_ORACLE_DSN` | Secret | Oracle test connection |

The jobs run sequentially. Each builds the dialect, runs `go vet` and race-enabled unit tests, verifies the server mode, then runs the integration tests with race detection enabled.
