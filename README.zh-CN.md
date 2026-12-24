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

## 使用指南

- [安装与 SDK 版本](docs/installation.zh-CN.md)
- [查询、事务与连接配置](docs/usage.zh-CN.md)
- [可运行示例](docs/examples/README.zh-CN.md)
- [兼容性与使用限制](docs/compatibility-limitations.zh-CN.md)
- [常见问题](docs/troubleshooting.zh-CN.md)
- [测试说明](docs/testing.zh-CN.md)与[贡献指南](CONTRIBUTING.zh-CN.md)

## 许可证

本驱动采用 [MIT 许可证](LICENSE)。gokb SDK 需另行向金仓获取，并遵守金仓的授权条款。
