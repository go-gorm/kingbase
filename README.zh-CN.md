# GORM KingbaseES 适配器

[English](README.md)

使用金仓原始 `kingbase.com/gokb` 驱动，适配 KingbaseES 的 MySQL、Oracle 两种兼容模式，
依赖 `gorm.io/gorm v1.31.2`。仓库提供方言包、测试、示例和文档，不分发 gokb SDK。

## 版本与 SDK

| 模式 | 数据库版本 | SDK 压缩包 |
| --- | --- | --- |
| MySQL | `V009R003C018PS008` | `KingbaseES_V009R003C018B0003_GOLANG.zip` |
| Oracle | `V009R002C016PS003` | `KingbaseES_V009R002C016B0006_GOLANG.zip` |

两套 SDK 都声明 `module kingbase.com/gokb`，每次编译选择一套；不能由现有结果推断任一
SDK 均兼容两个数据库版本。适配器声明 Go 1.22，还需满足所选 SDK 的要求。
**业务编译、运行无需 Python、配置脚本或多份 mod 文件。**

## 本地源码配置

从金仓取得配套 SDK，路径指向 SDK 内含 `go.mod` 的模块根目录。
在方言包根目录直接配置主 `go.mod`：

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
go mod tidy
go build ./...
```

切换 SDK 时更新同一个 `replace` 并重新构建，不生成 `mysql.mod/oracle.mod`。
具体步骤及应用接入方式见[安装说明](docs/installation.md)。

## 统一连接入口

```sh
export KINGBASE_DSN='host=YOUR_HOST port=YOUR_PORT user=YOUR_USER password=YOUR_PASSWORD dbname=YOUR_DATABASE sslmode=disable'
go run ./cmd/autodetect
```

探针只读。业务代码同样只需一条连接串：

```go
db, err := gorm.Open(kingbase.Open(dsn), &gorm.Config{})
```

其中 `kingbase` 为本方言包的导入别名。`Open(dsn)` 在初始化时通过 `SHOW database_mode`
自动识别数据库兼容模式并选择 SQL 适配逻辑，无需业务指定 mysql/oracle。
模式识别不会替换编译时选定的 SDK。完整程序见[使用说明](docs/usage.md)。

## 应用中使用本地源码

在应用主模块中执行，替换为实际路径：

```sh
go mod edit -require=gorm.io/driver/kingbase@v0.0.0
go mod edit -replace=gorm.io/driver/kingbase=/path/to/adapter-checkout
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
```

保存导入方言包的代码后执行 `go mod tidy`。依赖模块的 `replace` 不会传递给应用。
`v0.0.0` 配合本地替换使用；正式发版后使用实际发布的版本号。

## 测试与可选开发材料

完成 SDK 配置后，在方言包目录执行：

```sh
TZ=UTC go test -race -count=1 .
# 配置 KINGBASE_DSN 为专用测试库；测试会创建、删除夹具对象。
TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes go test -race -count=1 -v ./integration
```

单库测试根据公共 DSN 自动选择模式；不要求同时提供两条模式专用 DSN。
`scripts/` 和 `testdata/upstream/` 用于可选开发回归，不属于业务运行依赖。
Python 只在运行 Python 开发工具时需要；官方 GORM 测试子模块要求 Go 1.24+。
脚本用途、旧双库矩阵入口及预期跳过项见[测试说明](docs/testing.md)。

- [安装与本地 SDK 配置](docs/installation.md)
- [连接、CRUD、参数与配置](docs/usage.md)
- [示例及预期退出状态](docs/examples/README.md)
- [测试与复现](docs/testing.md)
- [已记录的上游回归结果](docs/release-validation.md)
- [常见问题](docs/troubleshooting.md)
- [兼容性说明](docs/compatibility-limitations.md)

## 许可

方言包采用 [MIT 许可](LICENSE)，gokb 由使用者从金仓单独取得并遵守其许可。
