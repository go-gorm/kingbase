# Usage

Configure the application's main module using [installation](installation.md)
before building these examples.

## Complete connection program

Save this as `main.go`. It verifies a parameterized query without creating
database objects or making persistent changes.

```go
package main

import (
    "context"
    "fmt"
    "log"
    "os"
    "time"

    kingbase "gorm.io/driver/kingbase"
    "gorm.io/gorm"
)

func main() {
    dsn := os.Getenv("KINGBASE_DSN")
    if dsn == "" {
        log.Fatal("KINGBASE_DSN is required")
    }
    db, err := gorm.Open(kingbase.Open(dsn), &gorm.Config{})
    if err != nil {
        log.Fatal(err)
    }
    pool, err := db.DB()
    if err != nil {
        log.Fatal(err)
    }
    defer pool.Close()
    ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()
    var value int
    if err := db.WithContext(ctx).Raw("SELECT ?", 42).Row().Scan(&value); err != nil {
        log.Fatal(err)
    }
    if value != 42 {
        log.Fatalf("unexpected query value: %d", value)
    }
    mode := db.Dialector.(*kingbase.Dialector).DatabaseMode()
    fmt.Printf("connected mode=%s value=%d\n", mode, value)
}
```

`Open` detects the server mode using `SHOW database_mode`; unsupported modes
return an error. `DatabaseMode()` reports the resolved mode after initialization.

## CRUD demonstration

Add the following type and function to the program above and call
`crudExample(db)` after connecting, checking its returned error. Use a dedicated
test database with DDL privileges. This demonstration rolls back its explicit
transaction, including the fixture table and writes. Application commit policy
is separate from this demonstration.

```go
type Product struct {
    ID   uint   `gorm:"primaryKey"`
    Name string `gorm:"size:64;not null"`
}

func crudExample(db *gorm.DB) error {
    table := fmt.Sprintf("gorm_doc_usage_%d", time.Now().UnixNano())
    tx := db.Begin()
    if tx.Error != nil {
        return tx.Error
    }
    defer tx.Rollback()
    if err := tx.Table(table).AutoMigrate(&Product{}); err != nil {
        return err
    }
    product := Product{Name: "demo"}
    if err := tx.Table(table).Create(&product).Error; err != nil {
        return err
    }
    if product.ID == 0 {
        return fmt.Errorf("generated ID was not returned")
    }
    updated := tx.Table(table).Model(&Product{}).
        Where("id = ?", product.ID).Update("name", "updated")
    if updated.Error != nil {
        return updated.Error
    }
    if updated.RowsAffected != 1 {
        return fmt.Errorf("updated rows: %d", updated.RowsAffected)
    }
    var loaded Product
    if err := tx.Table(table).First(&loaded, product.ID).Error; err != nil {
        return err
    }
    if loaded.Name != "updated" {
        return fmt.Errorf("unexpected stored name: %s", loaded.Name)
    }
    deleted := tx.Table(table).Delete(&loaded)
    if deleted.Error != nil {
        return deleted.Error
    }
    if deleted.RowsAffected != 1 {
        return fmt.Errorf("deleted rows: %d", deleted.RowsAffected)
    }
    fmt.Println("crud create/read/update/delete=ok rollback=true")
    return nil
}
```

Check `Error` before interpreting affected rows or generated fields. Complex
partial RETURNING mappings have [documented limits](compatibility-limitations.md).

## Parameters and PL calls

Ordinary GORM queries accept `?` for both modes; the adapter generates the
mode-specific placeholders. Oracle raw SQL also accepts named parameters:

```go
var result int
if err := db.Raw("SELECT :value + :value", sql.Named("value", 21)).Row().Scan(&result); err != nil {
    log.Fatal(err)
}
```

Import `database/sql` for `sql.Named` and `sql.Out`. Names exclude the colon and
are case-sensitive. Argument order may differ from SQL order; a name can repeat.
Reserve `pN` names for generated parameters. See [PL examples](examples/README.md)
for OUT parameters and multiple result sets. Raw SQL remains database-specific.

## Literal SQL and multiple result sets

For templates containing literal `?` or placeholder-like text inside quoted
strings, identifiers, or comments, use `kingbase.Raw`, `kingbase.Exec`, or
`kingbase.Expr`. GORM parses ordinary `db.Raw` templates before calling the
dialect, so a dialect callback cannot always recover a changed literal.

```go
var literal string
var answer int
err := kingbase.Raw(db, "SELECT '?' AS literal, ? AS answer", 42).
    Row().Scan(&literal, &answer)
```

These helpers preserve the GORM return types and support subsequent `Scan`,
`Rows`, and `Row` calls. If a value contains special characters, bind the whole
value rather than interpolating it into SQL.

For a single `CALL`, `Rows` preserves procedure metadata, OUT values, and empty
result sets in the tested configurations. Fully consume or close the rows
before reading OUT values or issuing another statement on the same transaction.
Check both `Rows.Err()` and errors from `Close()`. Parameter-free batches of
`SELECT`, `VALUES`, and `SHOW` statements execute sequentially on one connection;
see [the documented boundaries](compatibility-limitations.md) for other batches.

## Transactions and errors

Use GORM's `Transaction`, `SavePoint`, and `RollbackTo`, keeping operations on
the callback's `tx`. Fully consume and close a result set before another query
on that transaction. Concurrent work uses separate pool connections. Run
migrations serially.

With `gorm.Config{TranslateError: true}`, supported constraint errors map to
GORM errors such as `gorm.ErrDuplicatedKey` and `gorm.ErrForeignKeyViolated`.
Use `errors.Is` to check them. The adapter also exposes `ErrReturningMapping`
and `ErrEnumLabelConflict`; their meaning and error retention are described in
[the compatibility notes](compatibility-limitations.md).

## Dialector configuration

Use `kingbase.New(kingbase.Config{...})` for these options:

| Field | Default / behavior |
| --- | --- |
| `DSN` | gokb connection string, used when creating the pool |
| `DriverName` | `kingbase`, registered by gokb |
| `Conn` | Optional caller-owned `gorm.ConnPool` |
| `Mode` | `ModeAuto`; explicit `ModeMySQL`/`ModeOracle` bypass detection and require the caller to know the real mode |
| `ModeDetectionTimeout` | Five seconds if unset/non-positive; applies to mode detection |
| `DefaultStringSize` | 4000 for relevant Oracle string mapping; explicit tags still apply |
| `WithoutReturning` | `false`; a compatibility/debugging option affecting generated-value behavior |

Manage pool limits with database/sql APIs and query timeouts with contexts.
To inject a pool, import `database/sql`, check each returned error, and arrange
for the caller to close the pool:

```go
pool, err := sql.Open("kingbase", dsn)
if err != nil {
    log.Fatal(err)
}
defer pool.Close()
db, err := gorm.Open(kingbase.New(kingbase.Config{Conn: pool}), &gorm.Config{})
if err != nil {
    log.Fatal(err)
}
```

The adapter's gokb import registers the driver. With `Conn`, configure compatible
options when constructing the pool: the adapter cannot inspect a DSN hidden
inside a pool. See [connection ownership](compatibility-limitations.md).
