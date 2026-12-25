# Using the KingbaseES dialect

[Installation](installation.md) · [Examples](examples/README.md) · [Compatibility](compatibility-limitations.md)

## Connect and query

Configure the gokb driver in the application module as described in [Installation](installation.md). This example uses the same KingbaseES dialect as the [quick start](../README.md#connect-to-kingbasees). It reads the DSN from the environment and checks parameter binding with a read-only query.

Set the connection details for your local test database. For production, configure TLS and supply credentials through a secure configuration mechanism.

```sh
export KINGBASE_DSN='host=127.0.0.1 port=54321 user=USER password=PASSWORD dbname=test sslmode=disable TimeZone=UTC'
```

Save the following program as `main.go`.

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

Run the following commands. A successful connection prints `connected mode=mysql value=42` or `connected mode=oracle value=42`.

```sh
go mod tidy
go run .
```

`Open` runs `SHOW database_mode` during initialization. Unsupported modes return an error. The five-second context in this example limits the query.

## Create, read, update and delete

Use a dedicated test database with DDL privileges. Append this code to `main.go` and call `crudExample(db)` after connecting. Check its returned error. The function creates a table with a unique name and rolls the transaction back after checking the results.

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
    rolledBack := false
    defer func() {
        if !rolledBack {
            tx.Rollback()
        }
    }()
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
    if err := tx.Rollback().Error; err != nil {
        return err
    }
    rolledBack = true
    fmt.Println("crud create/read/update/delete=ok rollback=true")
    return nil
}
```

Always check `Error` before reading `RowsAffected` or generated values. Affected rows can include writes later rolled back. In a `Transaction` callback, use the supplied `tx` for all operations and return errors to roll back.

## Bind parameters

Use `?` in ordinary GORM queries in both modes. For Oracle SQL, import `database/sql` and use `sql.Named` with case-sensitive names, omitting the leading colon. Names can repeat and arguments can be in any order. Reserve `pN` for generated names.

```go
var result int
if err := db.Raw("SELECT :value + :value", sql.Named("value", 21)).Row().Scan(&result); err != nil {
    log.Fatal(err)
}
```

Use `kingbase.Raw`, `kingbase.Exec` and `kingbase.Expr` when quoted text, identifiers or comments contain placeholder-like text. GORM may parse those characters before an ordinary `db.Raw` call reaches the dialect. Bind user input as values.

```go
var literal string
var answer int
err := kingbase.Raw(db, "SELECT '?' AS literal, ? AS answer", 42).
    Row().Scan(&literal, &answer)
if err != nil {
    log.Fatal(err)
}
```

For a single `CALL`, consume or close the result sets before inspecting OUT values or reusing the transaction. Check both `Rows.Err()` and `Rows.Close()`. See [procedure examples](examples/README.md#procedure-calls) and [multiple statements](compatibility-limitations.md#multiple-statements).

## Concurrent writes

Share the root `*gorm.DB`. Give each goroutine a new session and its own record and arguments. This example assumes a unique key on `code` and imports `gorm.io/gorm/clause`.

```go
type Entry struct {
    Code    string `gorm:"uniqueIndex"`
    Payload string
}

func upsertEntry(db *gorm.DB, code, payload string) error {
    row := Entry{Code: code, Payload: payload}
    return db.Session(&gorm.Session{}).Clauses(clause.OnConflict{
        Columns:   []clause.Column{{Name: "code"}},
        DoUpdates: clause.AssignmentColumns([]string{"payload"}),
    }).Create(&row).Error
}
```

Do not call `Create(&sameRow)` concurrently, share mutable maps or slices, or run concurrent queries on one transaction. Run migrations serially before serving requests. See [conflict handling](compatibility-limitations.md#conflicts-and-generated-values).

## Connection options

Use `kingbase.New(kingbase.Config{...})` to customize initialization.

| Field | Behavior |
| --- | --- |
| `DSN` | Connection string used to create a pool |
| `DriverName` | Defaults to `kingbase`, registered by the gokb driver |
| `Conn` | Accepts a caller-owned `gorm.ConnPool` |
| `Mode` | Defaults to `ModeAuto`. `ModeMySQL` and `ModeOracle` bypass detection and must match the server |
| `ModeDetectionTimeout` | Five seconds for zero or negative values, limited to mode detection |
| `DefaultStringSize` | Defaults to 4000 for Oracle strings without an explicit size |
| `WithoutReturning` | Defaults to `false`. Enabling it changes how generated fields are populated |

When providing a pool, set its DSN options yourself and close it when finished.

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

With `gorm.Config{TranslateError: true}`, use `errors.Is` to check for `gorm.ErrDuplicatedKey` and `gorm.ErrForeignKeyViolated`. See [compatibility notes](compatibility-limitations.md) for dialect-specific errors.
