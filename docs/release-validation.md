# Upstream contribution validation — 2026-12-07

This report covers the current `gorm.io/driver/kingbase` contribution, exported
from the development source and tested in isolated checkouts. It does not imply
upstream acceptance or a published release. No GORM implementation or vendor SDK
was modified. The original development directory was preserved.

## Environment

- Linux/amd64, Go 1.26.2; `gorm.io/gorm v1.31.2`.
- MySQL mode: KingbaseES `V009R003C018PS008`, SDK
  `KingbaseES_V009R003C018B0003_GOLANG.zip`.
- Oracle mode: KingbaseES `V009R002C016PS003`, SDK
  `KingbaseES_V009R002C016B0006_GOLANG.zip`.
- Each build selected its matching original `kingbase.com/gokb` SDK using a
  local replacement in the isolated main module. SDK files, local replacements,
  connection credentials, installers, and server licenses are not in the PR.
- Tests ran with `TZ=UTC` and `GOWORK=off`, using cached dependencies. Upstream
  database tests use the database session's time zone for Go `time.Local`.

## Adapter and documentation results

| Check | MySQL SDK/database | Oracle SDK/database |
| --- | --- | --- |
| Build all packages and examples | Passed | Passed |
| `go vet ./...` and `go mod verify` | Passed | Passed |
| Root unit tests, `-race -count=1` | 62 top-level tests passed; 389 leaves passed | 62 top-level tests passed; 389 leaves passed |
| Integration, `-race -count=1` | 108 top-level tests passed; 1,617 leaves passed, 10 skipped | 108 top-level tests passed; 1,531 leaves passed, 7 skipped |
| Fresh consumer: module setup, connection, CRUD with rollback | Passed | Passed |
| Executable example cases | 26/26 matched expected exit, result, and cleanup | 26/26 matched expected exit, result, and cleanup |

Top-level and leaf counts are separate views of the same runs and must not be
added together. Skips do not count as passes. Three skipped leaf cases per mode
are native SDK diagnostics described below; the remaining skips are documented
mode-specific cases. The adapter's ordinary/prepared procedure regressions,
including NULL OUT resets and empty-result-set transitions, execute normally.

The example matrix includes intentional exit-1 cases. Each negative case was
checked for its expected error marker and, where applicable, fixture cleanup;
a nonzero exit by itself was not treated as success.

Source formatting, shell syntax, and the regression result gate's 13 Python
tests passed. Building and using the Go package does not require Python.

## Native SDK diagnostics

The diagnostic command in [testing](testing.md#native-gokb-diagnostics) was run
with `KINGBASE_TEST_SDK_DIAGNOSTICS=yes`. Each SDK produced three failing leaf
assertions: two ordinary/prepared `database/sql` NULL OUT controls retained
stale receiver values, and one prepared-CALL control lost the second empty
result set when switching before calling `Next`.

These controls bypass the adapter; their corresponding adapter tests pass.
The correctness assertions remain intact and fail when explicitly enabled.
Default adapter integration runs report these native controls as skipped,
rather than treating incorrect SDK behavior as a pass. See the compatibility
notes for [NULL OUT and result-set behavior](compatibility-limitations.md).

## Adapted upstream GORM regression

The runner verified and extracted the pinned, unmodified GORM v1.31.2 archive,
then applied the checked-in test integration and assertion patches with no fuzz.
The core implementation and SDKs were unchanged. The diagnostic SQL patch was
not enabled. All Go JSON streams passed the completion gate and included
execution of `gorm.io/gorm/tests`.

| Connection configuration | Passed | Failed | Skipped | Exit |
| --- | ---: | ---: | ---: | ---: |
| MySQL, default | 481 | 0 | 32 | 0 |
| Oracle, default `ora_input_emptystr_isnull=on` | 474 | 7 | 32 | 1 |
| Oracle, connection-only `ora_input_emptystr_isnull=off` | 481 | 0 | 32 | 0 |

Each run contains 513 top-level entries: 101 core/helper tests and 412 database
tests. The 101 core/helper entries all pass. Upstream runs did not use `-race`;
the adapter unit and integration runs did.

The seven default-Oracle failures remain:

- `TestFullSaveAssociations`
- `TestDefaultValue`
- `TestUseDBInHooks`
- `TestUniqueColumn`
- `TestSerializer`
- `TestSerializerZeroValue`
- `TestSerializerAssignFirstOrCreate`

The connection-only comparison eliminates these failures without source or SDK
changes. It does not replace the default-Oracle result, and the database's
instance default was not changed. Applications must choose their intended
empty-string/NULL semantics; see [compatibility notes](compatibility-limitations.md).

Reproduce after configuring the matching SDK in the main `go.mod` and the
dedicated database's `KINGBASE_DSN`:

```sh
TZ=UTC go test -race -count=1 .
TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes go test -race -count=1 ./integration
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash scripts/run-official-gorm-tests.sh -p=1 -parallel=1
```

Upstream skips cover database-specific drivers, SQL/migration assertions, and
unsupported foreign-key shapes. The adapted assertion patches are part of the
review; passing the adapted suite does not establish every upstream feature.

## Windows adapter regression

The Windows run tested commit `d5480498c33e093afc42be7e37ad580ce008e07b` natively on
Windows/amd64 with Go 1.26.2 and MinGW-w64 GCC 16.2.0 for race detection.
The Windows client connected through SSH forwarding to the matching
KingbaseES instances running in Ubuntu on VMware. Each mode used its
matching original gokb SDK and a separate temporary database. Mode
autodetection verified each connection before the integration suite ran.
The Windows host used China Standard Time (UTC+08:00) and both
database sessions used UTC. Oracle used its default
`ora_input_emptystr_isnull=on`.

Test counts are passed / failed / skipped.

| Windows check | MySQL mode | Oracle mode |
| --- | --- | --- |
| KingbaseES server / gokb SDK | `V009R003C018PS008` / `V009R003C018B0003` | `V009R002C016PS003` / `V009R002C016B0006` |
| `go build -mod=readonly ./...` | Passed | Passed |
| `go vet -mod=readonly ./...` and `go mod verify` | Passed | Passed |
| Unit tests, top-level | 62 / 0 / 0 | 62 / 0 / 0 |
| Unit tests, leaf | 389 / 0 / 0 | 389 / 0 / 0 |
| Real-database integration, top-level | 108 / 0 / 0 | 108 / 0 / 0 |
| Real-database integration, leaf | 1617 / 0 / 10 | 1531 / 0 / 7 |

The test commands were `go test -mod=readonly -race -count=1 -json .`
and `go test -mod=readonly -race -count=1 -json ./integration`.
The integration suite required a live DSN through
`KINGBASE_TEST_REQUIRE_DSN=yes`. Skips include
the three opt-in native SDK diagnostics per mode and the mode-specific
cases described above.

The first MySQL attempt was interrupted when the VM address changed
and the SSH tunnel reset. The table uses the complete rerun.

## Scope

The Windows run covers the adapter build, unit tests, and integration tests.
The adapted upstream GORM regression and example execution results above are
from Linux. The declared minimum Go 1.22, other operating systems, other
server/SDK combinations, and installation through a published release tag
remain outside this validation. Hosted GitHub checks validate source only.
Licensed SDK/database CI requires separate runner setup as documented in
[contributing](../CONTRIBUTING.md).
