# GORM v2 金仓方言

[English](README.md)

`gorm.io/driver/kingbase` 是 GORM v2 的 KingbaseES 方言，支持 MySQL 和 Oracle 兼容模式。方言负责生成 SQL 和处理数据库差异，通过金仓 Go 驱动 `kingbase.com/gokb` 连接数据库。

## 连接金仓数据库

按[安装说明](docs/installation.zh-CN.md)为应用配置与实例配套的 gokb 驱动。两种兼容模式使用相同的连接代码，方言在建连时自动识别模式。

将以下示例保存为 `main.go`，根据本地测试库修改端口、用户名、密码和库名。

```go
package main

import (
    "fmt"
    "log"

    "gorm.io/driver/kingbase"
    "gorm.io/gorm"
)

func main() {
    dsn := "host=127.0.0.1 port=54321 user=USER password=PASSWORD dbname=test sslmode=disable TimeZone=UTC"
    db, err := gorm.Open(kingbase.Open(dsn), &gorm.Config{})
    if err != nil {
        log.Fatal(err)
    }
    pool, err := db.DB()
    if err != nil {
        log.Fatal(err)
    }
    defer pool.Close()
    fmt.Println("connected to", db.Dialector.Name())
}
```

在应用模块目录执行 `go mod tidy` 和 `go run .`。连接成功时输出 `connected to kingbase`。示例中的 `sslmode=disable` 仅用于本地测试。部署时请按要求配置 TLS，并从[环境变量读取连接串](docs/usage.zh-CN.md#连接并查询)，避免将真实凭据写入源码。

## 从源码自测

请在**方言源码根目录**执行以下命令。使用可清理的专用测试库，集成测试会创建和删除表以及固定模式 `gorm_kb_accept_scope_a`、`gorm_kb_accept_scope_b`。

先替换 gokb 驱动路径和连接串中的占位符，按部署要求配置 TLS。下例用于本地 MySQL 模式，测试 Oracle 模式时将 `mysql` 改为 `oracle`。最后一条命令只读检查连接。

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/gokb
go mod tidy
export KINGBASE_DSN='host=HOST port=PORT user=USER password=PASSWORD dbname=TEST_DB sslmode=disable TimeZone=UTC'
export TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes
KINGBASE_TEST_EXPECT_MODE=mysql go test -count=1 -v -run '^TestDatabaseMode$' ./integration
```

- `TZ` 设置 Go 进程的本地时区，连接串中的 `TimeZone` 设置数据库会话时区。两者可独立设置，示例中的 `UTC` 也可换成 `Asia/Shanghai`。检查输出中的 `session_timezone` 可确认会话时区。
- `KINGBASE_TEST_REQUIRE_DSN=yes` 让缺少连接配置的测试明确报错，避免整组跳过。
- 常规自测**无需设置** `KINGBASE_TEST_SDK_DIAGNOSTICS`，默认输出 `sdk_diagnostics=false`。只有小写 `yes` 会启用三项[直连 gokb 诊断](docs/testing.zh-CN.md#gokb-原生诊断)，其中任一项失败都会使整个测试包显示 `FAIL`。若已启用，可执行 `unset KINGBASE_TEST_SDK_DIAGNOSTICS` 后重新检查。

只读检查通过，且确认 `mode`、`database` 和 `schema` 都符合预期后，再运行单元测试和实库集成测试。

```sh
go test -count=1 . && go test -count=1 -v ./integration
```

两条命令都应返回 `ok`。如出现 `FAIL`，请按[排错指南](docs/troubleshooting.zh-CN.md#集成测试最后显示-fail)定位失败子测试。

### GORM 上游回归

`go test ./integration` 检查本方言的行为。要验证 GORM 自身的模型、查询、关联和迁移等功能在金仓上的表现，可另行运行 [GORM 上游回归](integration/upstream/README.zh-CN.md)。它执行 GORM v1.31.2 的核心测试，并通过本方言在专用库中运行适配后的数据库测试。结果按顶层测试单独统计，见[验证记录](docs/release-validation.zh-CN.md#上游-gorm-回归)。

## 使用指南

- [安装与驱动版本](docs/installation.zh-CN.md)
- [查询、事务与连接配置](docs/usage.zh-CN.md)
- [可运行示例](docs/examples/README.zh-CN.md)
- [兼容性与使用限制](docs/compatibility-limitations.zh-CN.md)
- [常见问题](docs/troubleshooting.zh-CN.md)
- [测试说明](docs/testing.zh-CN.md)与[贡献指南](CONTRIBUTING.zh-CN.md)

## 许可证

本方言采用 [MIT 许可证](LICENSE)。gokb 驱动由金仓另行提供，使用时请遵守其授权条款。
