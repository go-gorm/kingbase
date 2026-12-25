# 常见问题

[安装说明](installation.zh-CN.md) · [使用指南](usage.zh-CN.md) · [测试说明](testing.zh-CN.md)

## Go 找不到 gorm.io/driver/kingbase

确认应用源码已导入 `gorm.io/driver/kingbase`。在应用模块根目录检查方言模块是否可用。

```sh
go list -m gorm.io/driver/kingbase@latest
```

若返回 `unrecognized import path` 或 HTTP 404，请检查模块代理、模块路径解析和仓库访问权限。确认能获取方言后再执行 `go mod tidy`。

## Go 找不到 kingbase.com/gokb

`kingbase.com/gokb` 是金仓提供的 Go 驱动，`v0.0.0` 是占位版本。按[安装说明](installation.zh-CN.md)在应用主模块中配置驱动，确认目标目录的 `go.mod` 声明了 `module kingbase.com/gokb`。运行以下命令查看 Go 选用的驱动目录。

```sh
go list -mod=readonly -m -f '{{.Dir}}' kingbase.com/gokb
```

若上级目录中的 Go 工作区改变了依赖路径，可设置 `GOWORK=off` 后再检查。

## 连接失败或兼容模式不符

检查主机、端口、数据库、凭据、TLS 和 gokb 驱动与实例的版本对应关系。设置 `KINGBASE_DSN` 后，在方言根目录执行只读检查。Oracle 模式请将 `mysql` 改为 `oracle`。

```sh
KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_EXPECT_MODE=mysql \
  go test -count=1 -v -run '^TestDatabaseMode$' ./integration
```

显式指定 `ModeMySQL` 或 `ModeOracle` 会跳过探测，数据库实例的兼容模式保持不变。

## 出现重复 RETURNING 或 get_last_insert_id 错误

请从 MySQL 连接串移除 `get_last_insert_id=yes`。方言会生成 `INSERT ... RETURNING` 回填自增值。使用已有连接池时，请检查创建该连接池时使用的连接串。

## 测试显示通过但没有连接数据库

用 `-v` 或 `-json` 查看跳过项。启用 `KINGBASE_TEST_REQUIRE_DSN=yes`，并检查对应模式的子测试是否实际执行。对于[预期失败的示例](examples/README.zh-CN.md)，还需核对错误原因和清理结果。

## 集成测试最后显示 FAIL

先搜索 `--- FAIL:`，找到层级最深的失败子测试和对应的断言。部分用例会故意触发 SQL 错误来验证错误处理，日志末尾的 SQL 可能来自已通过的用例。

- 时间读回值与预期不一致时，先核对列类型和只读检查输出的 [`session_timezone`](testing.zh-CN.md#核对时区)。
- 失败路径含 `sdk-exec` 或 `jump-empty-first` 时，检查是否启用了[原生诊断](testing.zh-CN.md#gokb-原生诊断)。请分别运行常规回归与直连诊断。

## 空串、部分回填或输出参数异常

更改数据库设置前请先核对[兼容性说明](compatibility-limitations.zh-CN.md)。检查语句错误，在读取 OUT 值或复用连接前先关闭已有结果集。
