# Executable examples

From the adapter checkout, configure the matching [SDK](../installation.md)
in the main `go.mod` and set `KINGBASE_DSN`. The read-only connection probe needs
no expected-mode argument:

```sh
go run ./cmd/autodetect
```

The examples below additionally assert an expected mode for development validation,
for example `go run ./docs/examples/connection-session -mode mysql -case connection-ok`.
Use `-mode oracle` when validating Oracle. This assertion is not required by the
application API, which uses `Open(dsn)` and automatic detection. Run write/DDL
examples sequentially on dedicated test databases.

## Case matrix

Run one case per command. Exit 1 is intentional only for the listed negative
examples, after validating the expected cause and cleanup.

| Command directory | Exit 0 cases | Intentional exit 1 cases | Database use |
| --- | --- | --- | --- |
| `connection-session` | `connection-ok`, `session-ok` | `connection-error`, `session-error` | Read-only; connection-error rejects an invalid mode before connecting |
| `model-mapping` | `parse-ok`, `mapping-ok` | `parse-error`, `mapping-error` | Parse cases are offline; mapping cases create transactional fixtures |
| `sql-building` | `sql-ok` | `sql-error` | Real connection and transactional fixtures |
| `data-results` | `data-ok`, `result-ok` | `data-error`, `result-error` | Transactional CRUD/result/error checks |
| `migration-metadata` | `migration-ok`, `metadata-ok` | `migration-error`, `metadata-error` | Transactional DDL and metadata fixtures |
| `transaction-management` | `transaction-ok`, `checks` | `transaction-error` | Commit/rollback and separate-connection visibility checks, followed by cleanup |
| `association-management` | `association-ok`, `checks` | `association-error` | Transactional association fixtures |
| `pl-calls` | `out`, `multi` | None | Transactional procedure/schema fixtures |

Model parse cases need neither `-mode` nor a DSN. All other cases take the
corresponding mode argument. Use `-h` to inspect flags. Invalid arguments exit
with status 2 in the program. `go run` generally returns its own nonzero status
and prints `exit status N`; build an executable to inspect the program's exact
status code.

## Expected negative results

- `connection-error`: invalid configured mode.
- `session-error`: canceled context, followed by a successful recovery query.
- `parse-error`: unsupported model field.
- `mapping-error`: undefined explicit database type, SQLSTATE 42704.
- `sql-error`: deliberately invalid predicate, SQLSTATE 42601.
- `data-error`: duplicate unique value, translated to `gorm.ErrDuplicatedKey`.
- `result-error`: incompatible scan destination, a client-side conversion error.
- `migration-error`: deliberately unsupported index method.
- `metadata-error`: canceled metadata context; the table existed beforehand.
- `transaction-error`: business-validation error with no committed rejected row.
- `association-error`: unsupported association with the existing graph unchanged.

The `checks` cases include internal positive and negative assertions but exit
0 when those assertions hold. A panic, unexpected connection/mode failure, or
failed fixture cleanup is not an acceptable negative-example result.

## PL calls

```sh
GOWORK=off go run ./docs/examples/pl-calls -mode mysql -case out
GOWORK=off go run ./docs/examples/pl-calls -mode mysql -case multi
```

The example checks the actual mode, prints server/build context, validates OUT
values or both result sets, then reuses the same transaction connection. Ports,
database names, and SDK directory names are user-selected. See the
[SDK matrix](../installation.md).

Examples that created fixtures report cleanup checks; inspect those checks even
when a deliberately failed operation exits with status 1.
