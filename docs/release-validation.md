# KingbaseES dialect validation report

[Testing guide](testing.md) · [Upstream GORM suite](../integration/upstream/README.md) · [Compatibility notes](compatibility-limitations.md)

## Linux validation on December 25, 2026

The run used dialect revision `e127db2` on Linux/amd64 with Go 1.26.2 and GORM v1.31.2. Each dedicated database used its matching gokb driver. Both the Go process and the database session used UTC, with `GOWORK=off`.

| Compatibility mode | KingbaseES version | gokb driver version |
| --- | --- | --- |
| MySQL | `V009R003C018PS008` | `V009R003C018B0003` |
| Oracle | `V009R002C016PS003` | `V009R002C016B0006` |

### Dialect unit and integration tests

Both modes passed `go mod verify`, `go build ./...` and `go vet ./...`. Counts are passed / failed / skipped. Top-level and leaf counts describe the same runs.

| Check | MySQL | Oracle |
| --- | ---: | ---: |
| Unit tests, top-level | 74 / 0 / 0 | 74 / 0 / 0 |
| Unit tests, leaf | 546 / 0 / 0 | 546 / 0 / 0 |
| Database integration tests, top-level | 132 / 0 / 0 | 132 / 0 / 0 |
| Database integration tests, leaf | 1882 / 0 / 10 | 1770 / 0 / 7 |

Both suites ran with `-race -count=1`. Each mode skipped three optional [direct gokb diagnostics](testing.md#native-gokb-diagnostics). The other skips were mode-specific. The dialect tests for OUT parameters and multiple result sets passed.

A separate application obtained the dialect from a local Go module proxy. Only the gokb driver used a local directory. The quick start and usage examples passed `go mod tidy`, connection, parameter binding and CRUD rollback checks in both modes. All 26 [example cases](examples/README.md) per mode matched expectations, including exit codes for error cases and applicable cleanup checks.

## Adapted upstream GORM regression

On December 25, 2026, the runner in `integration/upstream` executed the GORM v1.31.2 core and helper tests and the adapted database tests. It verified the archive and applied patches to the test setup and database-specific assertions in a temporary copy. All three result streams were complete and included `gorm.io/gorm/tests`. These top-level counts are separate from the dialect tests above.

| Connection | Core and helper passes | Database passes | Database failures | Database skips | Total passed / failed / skipped | Exit |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| MySQL default | 101 | 380 | 0 | 32 | 481 / 0 / 32 | 0 |
| Oracle default | 101 | 373 | 7 | 32 | 474 / 7 / 32 | 1 |
| Oracle preserving empty strings on this connection | 101 | 380 | 0 | 32 | 481 / 0 / 32 | 0 |

Each run covered 513 top-level tests. All 101 core and helper tests passed. Of the 412 database tests, 32 were skipped for behavior specific to other databases, selected SQL and migration assertions and unsupported foreign-key shapes.

With the Oracle default `ora_input_emptystr_isnull=on`, conversion of empty strings to NULL affected seven tests.

- `TestFullSaveAssociations`
- `TestDefaultValue`
- `TestUseDBInHooks`
- `TestUniqueColumn`
- `TestSerializer`
- `TestSerializerZeroValue`
- `TestSerializerAssignFirstOrCreate`

All seven passed after setting `ora_input_emptystr_isnull=off` on the test connection alone. The server default stayed in place. All 513 outcomes per configuration matched the December 23 runs. The initial December 7 runs also had the same totals for each configuration.

## Linux dialect tests on December 7, 2026

| Check | MySQL driver and database | Oracle driver and database |
| --- | --- | --- |
| Build all packages and examples | Passed | Passed |
| `go vet ./...` and `go mod verify` | Passed | Passed |
| Root unit tests, `-race -count=1` | 62 top-level tests passed, 389 leaves passed | 62 top-level tests passed, 389 leaves passed |
| Integration, `-race -count=1` | 108 top-level tests passed, 1,617 leaves passed, 10 skipped | 108 top-level tests passed, 1,531 leaves passed, 7 skipped |
| Module setup, connection and CRUD rollback in a new application | Passed | Passed |
| Executable example cases | 26/26 matched expected exit, result, and cleanup | 26/26 matched expected exit, result, and cleanup |

Top-level and leaf counts are separate views of the same runs and must not be
added together. Skips do not count as passes. Three skipped leaf cases per mode
are direct gokb diagnostics described below and the remaining skips are documented
mode-specific cases. The dialect's ordinary/prepared procedure regressions,
including NULL OUT resets and empty-result-set transitions, execute normally.

The example matrix includes intentional exit-1 cases. Each negative case was
checked for its expected error marker and, where applicable, fixture cleanup.

Formatting, shell syntax and all 13 regression result checks passed.

### Direct gokb diagnostics

The diagnostic command in [testing](testing.md#native-gokb-diagnostics) was run
with `KINGBASE_TEST_SDK_DIAGNOSTICS=yes`. Each gokb driver produced three failing leaf
assertions. Two ordinary/prepared `database/sql` NULL OUT controls retained
stale receiver values, and one prepared-CALL control lost the second empty
result set when switching before calling `Next`.

These controls bypass the dialect. Their corresponding dialect tests pass.
The correctness assertions remain intact and fail when explicitly enabled.
Default dialect integration runs report these native controls as skipped. See the compatibility
notes for [NULL OUT and result-set behavior](compatibility-limitations.md).

## Windows dialect regression

The Windows run tested commit `d5480498c33e093afc42be7e37ad580ce008e07b` natively on
Windows/amd64 with Go 1.26.2 and MinGW-w64 GCC 16.2.0 for race detection.
The Windows client connected through SSH forwarding to the matching
KingbaseES instances running in Ubuntu on VMware. Each mode used its
matching original gokb driver and a separate temporary database. Mode
autodetection verified each connection before the integration suite ran.
The Windows host used China Standard Time (UTC+08:00) and both
database sessions used UTC. Oracle used its default
`ora_input_emptystr_isnull=on`.

Test counts are passed / failed / skipped.

| Windows check | MySQL mode | Oracle mode |
| --- | --- | --- |
| KingbaseES server / gokb driver | `V009R003C018PS008` / `V009R003C018B0003` | `V009R002C016PS003` / `V009R002C016B0006` |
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
the three opt-in direct gokb diagnostics per mode and the mode-specific
cases described above.

The first MySQL attempt was interrupted when the VM address changed
and the SSH tunnel reset. The table uses the complete rerun.


The Windows results cover the dialect build, unit tests and database integration tests. The upstream suite and example results above come from Linux. For CI setup see [Contributing](../CONTRIBUTING.md).
