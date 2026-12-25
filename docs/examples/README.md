# Runnable examples

[Installation](../installation.md) · [Usage](../usage.md)

Configure the gokb driver in the dialect checkout and set `KINGBASE_DSN` to a dedicated test database. Run the following command from the repository root to check a MySQL-mode connection without modifying data.

```sh
go run ./docs/examples/connection-session -mode mysql -case connection-ok
```

For Oracle, use `-mode oracle`. This flag checks the detected mode. A mismatch ends the example. Run one case at a time. Only `parse-ok` and `parse-error` can omit the DSN and `-mode`.

## Cases

Substitute the directory and case name in the command above. The examples that create objects check cleanup and print `fixture_cleanup_count=0`.

| Directory | Expected exit 0 | Expected exit 1 | Database use |
| --- | --- | --- | --- |
| `connection-session` | `connection-ok`, `session-ok` | `connection-error`, `session-error` | Read-only. Invalid modes fail before connecting |
| `model-mapping` | `parse-ok`, `mapping-ok` | `parse-error`, `mapping-error` | Offline parsing or transactional mapping |
| `sql-building` | `sql-ok` | `sql-error` | Real connection and transactional fixtures |
| `data-results` | `data-ok`, `result-ok` | `data-error`, `result-error` | Transactional CRUD/result/error checks |
| `migration-metadata` | `migration-ok`, `metadata-ok` | `migration-error`, `metadata-error` | Transactional DDL and metadata fixtures |
| `transaction-management` | `transaction-ok`, `checks` | `transaction-error` | Commit/rollback and separate-connection visibility checks, followed by cleanup |
| `association-management` | `association-ok`, `checks` | `association-error` | Transactional association fixtures |
| `pl-calls` | `out`, `multi` | None | Transactional procedure/schema fixtures |

## Check the expected error

Build the example with `go build` to inspect the program's exact exit code. `go run` prints the program's exit status and may return a different code. The `checks` cases validate both success and failure paths internally.

| Case | Expected reason for exit 1 |
| --- | --- |
| `connection-error` | Invalid configured mode |
| `session-error` | Canceled context followed by a successful recovery query |
| `parse-error` | Unsupported model field |
| `mapping-error` | Undefined database type, SQLSTATE `42704` |
| `sql-error` | Invalid predicate, SQLSTATE `42601` |
| `data-error` | Duplicate key translated to `gorm.ErrDuplicatedKey` |
| `result-error` | Value incompatible with the scan destination |
| `migration-error` | Unsupported index method |
| `metadata-error` | Canceled metadata query on an existing table |
| `transaction-error` | Business validation rejected the write and the rejected row was rolled back |
| `association-error` | Unsupported association left existing records unchanged |

A panic, unexpected connection error or cleanup failure indicates a failed check.

## Procedure calls

```sh
go run ./docs/examples/pl-calls -mode mysql -case out
go run ./docs/examples/pl-calls -mode mysql -case multi
```

The first case checks OUT values. The second checks both result sets. Both reuse the transaction connection after the call.
