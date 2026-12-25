# 使用指南

[安装说明](installation.zh-CN.md) · [示例](examples/README.zh-CN.md) · [兼容性说明](compatibility-limitations.zh-CN.md)

## 连接并查询

先按[安装说明](installation.zh-CN.md)在应用模块中配置 gokb 驱动。示例使用与[首页](../README.zh-CN.md#连接金仓数据库)相同的金仓方言，从环境变量读取连接串，并通过只读查询检查参数绑定。

请按本地测试库修改连接参数。生产环境请按部署要求配置 TLS，并通过安全的配置渠道提供凭据。

```sh
export KINGBASE_DSN='host=127.0.0.1 port=54321 user=USER password=PASSWORD dbname=test sslmode=disable TimeZone=UTC'
```

将以下程序保存为 `main.go`。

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

执行以下命令。连接成功时，程序会输出 `connected mode=mysql value=42` 或 `connected mode=oracle value=42`。

```sh
go mod tidy
go run .
```

`Open` 在初始化时执行 `SHOW database_mode`。连接到不支持的模式时会返回错误。示例中的五秒超时用于限制查询时间。

## 增删改查

请使用允许建表的专用测试库。将下方代码追加到 `main.go`，连接成功后调用 `crudExample(db)` 并检查返回的错误。示例使用独立表名，在事务中创建表、检查读写结果，最后回滚。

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

读取 `RowsAffected` 或回填字段前先检查 `Error`。事务回滚后，影响行数仍可能包含已撤销的写入。使用 `Transaction` 时，回调内的操作都应通过 `tx` 执行，返回错误以触发回滚。

## 绑定参数

两种模式的普通 GORM 查询都可使用 `?`。Oracle 原始 SQL 可使用 `sql.Named`，需导入 `database/sql`。名称区分大小写，传参时省略冒号。参数名可以重复，传参顺序可以调整。请将 `pN` 留给自动生成的参数。

```go
var result int
if err := db.Raw("SELECT :value + :value", sql.Named("value", 21)).Row().Scan(&result); err != nil {
    log.Fatal(err)
}
```

字符串、标识符或注释中含有类似占位符的文本时，请使用 `kingbase.Raw`、`kingbase.Exec` 或 `kingbase.Expr`。普通 `db.Raw` 中的这类字符可能在进入方言前就被 GORM 解析。外部输入应作为参数绑定。

```go
var literal string
var answer int
err := kingbase.Raw(db, "SELECT '?' AS literal, ? AS answer", 42).
    Row().Scan(&literal, &answer)
if err != nil {
    log.Fatal(err)
}
```

执行单条 `CALL` 时，请先读完或关闭结果集，再读取 OUT 参数或复用事务。检查 `Rows.Err()` 和 `Rows.Close()` 的错误。参见[存储过程示例](examples/README.zh-CN.md#存储过程调用)和[多语句查询](compatibility-limitations.zh-CN.md#多语句查询)。

## 并发写入

多个 goroutine 可共享根 `*gorm.DB`。每次调用应创建独立会话，使用各自的记录和参数。
此例假定 `code` 列有唯一键，并已导入 `gorm.io/gorm/clause`。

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

不要并发调用 `Create(&sameRow)`、共享可变的 map 或切片，也不要在同一事务上并行读写。
启动并发请求前应串行执行迁移。参见[冲突处理与回填](compatibility-limitations.zh-CN.md#冲突处理与回填)。

## 连接选项

使用 `kingbase.New(kingbase.Config{...})` 自定义初始化参数。

| 字段 | 含义 |
| --- | --- |
| `DSN` | 创建连接池时使用的连接串 |
| `DriverName` | 默认值为 gokb 驱动注册的 `kingbase` |
| `Conn` | 由调用方管理的 `gorm.ConnPool` |
| `Mode` | 默认 `ModeAuto`。显式设置 `ModeMySQL` 或 `ModeOracle` 会跳过探测，必须与实例一致 |
| `ModeDetectionTimeout` | 非正值采用默认的五秒超时，仅用于识别模式 |
| `DefaultStringSize` | Oracle 模式下未显式指定长度的字符串默认长度为 4000 |
| `WithoutReturning` | 默认 `false`，开启后会影响数据库生成值的回填 |

传入已有连接池时，请在创建连接池时配置连接参数，并由调用方负责关闭。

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

开启 `gorm.Config{TranslateError: true}` 后，可用 `errors.Is` 判断 `gorm.ErrDuplicatedKey` 和 `gorm.ErrForeignKeyViolated`。方言特有的错误见[兼容性说明](compatibility-limitations.zh-CN.md)。
