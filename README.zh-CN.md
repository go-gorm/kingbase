# GORM 金仓数据库驱动

[English](README.md)

本驱动支持通过 GORM v2 访问金仓数据库 KingbaseES 的 MySQL 和 Oracle 兼容模式。
驱动依赖 `gorm.io/gorm v1.31.2` 和金仓提供的 `kingbase.com/gokb` SDK。

## 连接金仓数据库

根据[数据库版本选择配套 SDK](docs/installation.zh-CN.md)，解压到项目目录之外。
在应用的模块根目录执行以下命令。第一条路径指向含有 `go.mod` 的 SDK 目录，
第二条路径指向本地的金仓方言源码目录。

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
go mod edit -replace=gorm.io/driver/kingbase=/path/to/kingbase
```

两种兼容模式使用相同的连接方式。

```go
import (
    "gorm.io/driver/kingbase"
    "gorm.io/gorm"
)

func connect(dsn string) (*gorm.DB, error) {
    return gorm.Open(kingbase.Open(dsn), &gorm.Config{})
}
```

将[完整示例](docs/usage.zh-CN.md#连接并查询)保存为 `main.go`，用环境变量
`KINGBASE_DSN` 设置连接串，再依次执行 `go mod tidy` 和 `go run .`。
程序会输出当前兼容模式和一条只读查询的结果。

驱动在连接时通过 `SHOW database_mode` 识别兼容模式。
两套 SDK 使用相同的 Go 模块路径，切换 SDK 后需重新编译应用。

## 从源码自测

请在**方言源码根目录**执行以下命令。使用可清理的专用测试库，集成测试会创建和删除表以及固定模式 `gorm_kb_accept_scope_a`、`gorm_kb_accept_scope_b`。

先替换 SDK 路径和连接串中的占位符，按部署要求配置 TLS。下例用于本地 MySQL 模式，测试 Oracle 模式时将 `mysql` 改为 `oracle`。最后一条命令只读检查连接。

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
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

## 使用指南

- [安装与 SDK 版本](docs/installation.zh-CN.md)
- [查询、事务与连接配置](docs/usage.zh-CN.md)
- [可运行示例](docs/examples/README.zh-CN.md)
- [兼容性与使用限制](docs/compatibility-limitations.zh-CN.md)
- [常见问题](docs/troubleshooting.zh-CN.md)
- [测试说明](docs/testing.zh-CN.md)与[贡献指南](CONTRIBUTING.zh-CN.md)

## 许可证

本驱动采用 [MIT 许可证](LICENSE)。gokb SDK 需另行向金仓获取，并遵守金仓的授权条款。
