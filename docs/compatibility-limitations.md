# Compatibility and limitations

[Usage examples](usage.md) · [Tested gokb drivers](installation.md)

These notes apply to GORM v1.31.2 and the listed KingbaseES versions. Check each operation's error before using generated values, result rows or affected counts.

## Conflicts and generated values

For a batch with `DoNothing` and a partial `RETURNING` list, the dialect matches returned rows to inputs by the complete primary key. A skipped input retains its values. Scalar integer, string and composite keys are supported. A single-row batch, including the last batch of `CreateInBatches`, can use the only returned row directly. Allocating missing integer IDs can leave gaps in a sequence.

- For struct slices, explicit `RETURNING *` with `DoNothing` returns the rows actually written. For map slices, the dialect retains the original length, order and map references, including skipped entries.
- Use `map[string]any`, `[]map[string]any` or pointers to those types. Named map or slice types, arrays of maps, `[]map[string]string` and slices of map pointers are unsupported for generated inserts.
- For batched upserts of maps or conditional `DoUpdates` with `Where`, supply a model and explicit `OnConflict.Columns` when returned values must map to inputs. Use a complete, non-NULL, unique key for each row in the batch. Do not update the matching columns. A constraint name alone cannot identify the input columns.
- A skipped parent does not automatically receive the existing row's ID. Resolve its key before writing dependent records.

If inputs cannot be matched safely, `errors.Is(err, kingbase.ErrReturningMapping)` reports the mapping failure. Ambiguity can arise from duplicate input keys, server-generated expressions, triggers that change keys, missing model metadata or prebuilt batch SQL. A scalar `driver.Valuer` key can be matched if it stays stable. Check `MapColumns` too, since a returned ID may target a different field.

Deduplicate inputs using your business rules or scan returned rows into a separate destination. If ordinary explicit IDs are already known and no other value must be populated, request only the primary key.

```go
result := db.Clauses(
    clause.OnConflict{DoNothing: true},
    clause.Returning{Columns: []clause.Column{{Name: "id"}}},
).Create(&input)
if result.Error != nil {
    return result.Error
}
```

A mapping error can occur during scanning, after the write. Handle rollback yourself if you manage the transaction or disable default transactions. With `TranslateError`, the mapping error and underlying cause remain available to `errors.Is` and `errors.As`.

### Affected rows and default values

A slice `Save` requests `UpdateAll`. When only the primary key is selected, GORM can reduce this to `DoNothing`. For IDs 11 and 12 with 11 already present, a successful insert then affects one row. Updating one existing row and inserting one new row affects two. For this `UpdateAll` example with `RETURNING`, `gorm.WithResult()` aggregates the batches within one generic `CreateInBatches` call. For ordinary batch inserts, use `RowsAffected` on the result of the traditional `db.CreateInBatches` API.

A batch with multiple inputs and no insertable columns returns `gorm.ErrInvalidData` before the insert. This includes empty maps and cases where `Select` or `Omit` excludes all columns. To insert default-only rows, use `CreateInBatches(input, 1)`.

## Concurrency and transactions

Share the root pool and use [independent sessions and inputs](usage.md#concurrent-writes). Each goroutine needs its own records, associated slices and update values. For concurrent changes to one business key, use atomic SQL or transaction-level coordination.

In Oracle mode, an ordinary `DoUpdates` clause can infer one unambiguous key from the model. Specify `Columns` or an appropriate `OnConstraint` if the model has multiple candidates. Partial, expression and prefix indexes do not establish full-column uniqueness. Ensure the corresponding database key exists.

Run migrations serially, with coordination across application instances. Concurrent `AutoMigrate` calls on the same model can write to shared GORM index metadata. Within a transaction, finish reading and close each result set before issuing another query. Interleaving reads on one connection can cause protocol errors such as `unexpected Parse response`. Use separate pool connections for independent parallel work.

## Schema changes

`AutoMigrate` can leave completed DDL in place if a later step fails. For transactional changes, return the migration error from the callback and test rollback with your database objects.

```go
err := db.Transaction(func(tx *gorm.DB) error {
    return tx.AutoMigrate(&User{}, &Order{})
})
```

### Object ownership

Qualify the table for cross-schema DDL. For example, use `db.Migrator().RenameIndex("tenant.orders", "idx_code", "idx_new")`. Keep the schema on the table, and pass unqualified index names. Index deletion and renaming fail if the index belongs to a different table or schema.

For these operations and removal of a model's unique constraint, an unqualified table resolves to `CURRENT_SCHEMA()`. The dialect acquires a `SHARE UPDATE EXCLUSIVE` table lock, checks the catalog and executes the DDL in the same transaction. Finish outer transactions promptly. `DryRun` can still read metadata but skips this lock and the change itself.

For an association's foreign key, the parent schema qualifies the referenced table. An unqualified child or join table uses its own default schema.

### Constraints and indexes

- Foreign keys must reference a primary or unique key. Referencing only `id` in a key on `(id, locale)` can fail with SQLSTATE `42830`. Use the whole key or enforce uniqueness on `id` if your data model allows it. `DisableForeignKeyConstraintWhenMigrating` affects new constraints and leaves existing ones in place.
- A matching ordinary unique index can back a foreign key through `UNIQUE USING INDEX`. The columns must match in name, order and count. Predicates, expressions and prefix lengths prevent reuse. Declaring `uniqueIndex` alone does not request conversion to a constraint.
- When adding `unique` to an existing column, the dialect can reuse a single-column unique constraint or attach an eligible index. If a new constraint's name is occupied, migration returns an error. Removing `unique` only drops a single-column unique constraint with the expected GORM name on that column. Use `DropConstraint` explicitly for custom names.
- `GetIndexes` returns names, ordered keys, primary and unique flags. `Option()` reports saved storage parameters. Query the catalogs for predicates, comments, sort direction and index methods before reconstructing DDL.

### String lengths in MySQL mode

For new untyped strings without an explicit size, `uniqueIndex` and `index:,unique` both yield `varchar(191)`, including named and composite indexes. Use an explicit size such as `gorm:"size:320;uniqueIndex"` for longer values. Depending on server settings, oversized input can be truncated with a warning.

`AutoMigrate` preserves an existing `longtext` column for an unsized `uniqueIndex` string. Explicit types, sizes or direct `AlterColumn` calls can change the definition. Check existing values and uniqueness before shortening a column.

```sql
SELECT MAX(CHAR_LENGTH(email)) AS max_chars,
       COUNT(CASE WHEN CHAR_LENGTH(email) > 191 THEN 1 END) AS over_limit
FROM tenant.accounts;
```

### Column and index comments

For an existing column without a comment, `ColumnType.Comment()` returns `("", true)`. Changing only the comment on a non-primary-key column uses `COMMENT ON COLUMN`. Removing the tag clears it. Repeating the same migration leaves the comment unchanged.

With `DryRun`, `CreateIndex` generates a separate comment statement for Oracle and an inline comment for MySQL. The Oracle statements run in one transaction during execution.

## Database-specific values

### Oracle empty strings

With `ora_input_emptystr_isnull=on`, an empty string becomes NULL. Use pointers or `sql.NullString` for nullable values and `IS NULL` in predicates. This affects defaults, comparisons, uniqueness, associations and serialization. In catalog comparisons, an unquoted `NULL` default differs from the string `'NULL'`.

If the application must distinguish empty strings from NULL, test `ora_input_emptystr_isnull=off` in the Oracle DSN. Apply it consistently to new pool connections. A single `SET` or `SHOW` affects or checks only one physical connection. See the [KingbaseES Oracle parameter reference](https://help.kingbase.com.cn/v9/development/sql-plsql/compatibility-parameter/compatible-Oracle.html).

### MySQL ENUM labels

With `enable_ci=on`, labels that differ only in case, such as `Alpha` and `alpha`, can conflict in the catalog. Check `errors.Is(err, kingbase.ErrEnumLabelConflict)` and inspect the underlying gokb error. Verify the server configuration with your vendor before changing the model.

## Query construction

### Generic queries and connection pools

Use a struct type with `gorm.G[User](db)`. For `Row` and `Rows`, a pointer type such as `gorm.G[*User]` can produce `gorm.ErrInvalidValue` in GORM v1.31.2. Set a dynamic table name on the generic chain itself. Use a column alias or `MapColumns` if SQL results differ from destination field names.

```go
var result struct{ Name string }
err := db.MapColumns(map[string]string{"display_value": "name"}).
    Raw("SELECT 'value' AS display_value").Scan(&result).Error
```

If you supply `Config.Conn`, the pool remains yours to close, including after an automatic ping failure. The dialect performs the initial ping unless disabled and prevents GORM from repeating it. Pass a fresh `gorm.Config` to each `gorm.Open`.

### Placeholders and errors

Use `kingbase.Raw`, `kingbase.Exec` and `kingbase.Expr` for templates with placeholder-like text in quoted strings, identifiers or comments. The helpers recognize doubled quotes, escape strings, q-quoted and dollar-quoted strings, line comments and nested block comments. SQL syntax still depends on the chosen server. Prefer single quotes for text and backticks for MySQL identifiers.

- Bind complete input values. Ordinary GORM templates can be changed before reaching the dialect. Unsafe hint or executable-comment bindings, ambiguous quoted identifiers and unterminated quotes or comments can produce `kingbase.ErrSQLCompatibility`.
- A new template retains the model, table, context and transaction. An existing session error is preserved. Start again from an error-free session after correcting the arguments.
- Empty templates, missing arguments, out-of-range positions, extra positional values and invalid subqueries return errors. A nil scalar may represent NULL. A nil subquery or expression pointer is invalid.
- Check `Row().Scan` or `Row().Err()`, the second return from `Rows`, or `.Error` on operations such as `Scan`, `Find` and `Exec`. In `DryRun` inspect the built statement and error. An expression in `Where` is evaluated when the query is built.
- A local construction error prevents execution. After a server error, roll back the transaction or restore a savepoint as appropriate. Avoid retrying writes with an unknown outcome.

### MySQL session variables

An unquoted `@name` binds when a matching named value is supplied, even when that value is nil. Otherwise it denotes a session variable. `@@version` and `@@session.xxx` retain their system-variable meaning. A missing `:name` is still an error.

Use the same physical connection for related operations. Initialize variables explicitly and do not depend on rollback to clear them. Variable-only statements use direct execution even with `PrepareStmt` enabled. Mixing a native variable with bindings, as in `SET @v = ?`, or using an unbound native variable in a `CALL` that requires prepared result handling returns `kingbase.ErrSQLCompatibility`. Read the variable separately and bind the value in a later query. Never concatenate user input into SQL.

## Multiple statements

For parameter-free batches of `SELECT`, `VALUES` or `SHOW`, the dialect executes statements in sequence, preserving empty result sets and their column metadata. It uses the current transaction or starts one to keep a single connection. Closing early still processes the remaining queries. `Row().Scan` and `Scan` read only the first result set. Check scan, iteration and close errors.

Only empty fragments and ordinary comments can be skipped. A standalone number, string, hint or executable comment causes the original batch to be sent to KingbaseES for validation. For example, `SELECT 1; 123; SELECT 2` fails with SQLSTATE `42601` in both modes.

Batches with bindings, `WITH`, procedural blocks, transaction control and mixed DDL or DML bypass this splitting logic. A query can have side effects. Avoid automatic retries.

## Procedure output and result sets

The dialect uses a prepared query for a single `CALL` that returns rows. Consume or close all result sets before reading OUT values or reusing the connection. The dialect drains the current result before switching, including when the first result set is empty.

Pure OUT targets of type `sql.NullInt64`, `sql.NullString`, `sql.NullBool` and `sql.NullFloat64` use a fresh receiver for each call. Results are copied after a successful `Exec` or successful result-stream closure. INOUT values, shared OUT/INOUT receivers and other destinations follow the behavior of the gokb driver.

Direct gokb calls bypass these safeguards. When reading directly, call `Next` until it returns false before `NextResultSet`. Check `Rows.Err()` and `Rows.Close()`. See [native diagnostics](testing.md#native-gokb-diagnostics) and [procedure examples](examples/README.md#procedure-calls).
