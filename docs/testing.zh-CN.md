# 测试说明

[安装说明](installation.zh-CN.md) · [示例清单](examples/README.zh-CN.md) · [贡献指南](../CONTRIBUTING.zh-CN.md)

在方言源码根目录配置目标实例配套的 SDK。请使用允许清理的专用测试库。
集成测试会创建并删除数据库对象，包括固定模式 `gorm_kb_accept_scope_a` 和 `gorm_kb_accept_scope_b`。这两个名称须预留给测试。每套数据库内依次运行各测试集。

## 构建与单元测试

根包单元测试使用模拟对象。竞态检测需要受支持的系统和 C 编译器。

```sh
go build -mod=readonly ./...
go vet -mod=readonly ./...
TZ=UTC go test -mod=readonly -race -count=1 .
```

## 实库集成测试

为专用测试库设置 `KINGBASE_DSN`。先执行只读检查，再运行完整测试。需要核对目标实例时，请将首条命令中的 `KINGBASE_TEST_EXPECT_MODE` 设为 `mysql` 或 `oracle`，核对失败时应停止。

```sh
export KINGBASE_TEST_REQUIRE_DSN=yes
KINGBASE_TEST_EXPECT_MODE=mysql go test -count=1 -v -run '^TestDatabaseMode$' ./integration &&
  TZ=UTC go test -race -count=1 -v ./integration
```

启用 `KINGBASE_TEST_REQUIRE_DSN=yes` 可以避免缺少连接配置时整组用例被跳过。查看输出时应区分模式限定的跳过项。切换模式时，更新 SDK 路径和连接串后重新执行。

`KINGBASE_DSN` 优先。未设置时，也可使用 `KINGBASE_MYSQL_DSN` 和 `KINGBASE_ORACLE_DSN`。
此时若启用强制检查，两个变量都必须提供。可用 `-run='/^mysql$'` 或 `-run='/^oracle$'` 选择与 SDK 匹配的子测试。

## gokb 原生诊断

每种模式有三项可选诊断通过 `database/sql` 直接调用 gokb，分别检查普通和预编译执行时 NULL 输出参数的复用，以及跳过首个空结果集的行为。[已验证的 SDK](installation.zh-CN.md) 会在这三项诊断中失败。常规测试会跳过这三项直连检查，并执行对应的方言回归用例。

```sh
TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_SDK_DIAGNOSTICS=yes \
  go test -count=1 -v ./integration -run='^(TestNullableProcedureOUT|TestSDKResultSetControl)$'
```

## GORM 上游回归

[上游回归](../integration/upstream/README.zh-CN.md)使用 GORM 的测试模块，需要 Go 1.24 或更高版本、Bash、Python 3 和 `patch`。该入口单独要求显式允许 DDL。上面的常规集成测试同样会写入数据库。

Oracle 默认将空字符串转为 NULL，会影响部分上游断言。请分开记录默认设置和连接级设置的结果，并附上 Go、SDK、实例版本、兼容模式、执行命令及通过、失败和跳过数。详见[兼容性说明](compatibility-limitations.zh-CN.md)和[历史验证记录](release-validation.zh-CN.md)。
