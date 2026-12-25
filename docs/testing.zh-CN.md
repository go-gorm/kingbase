# 测试说明

[安装说明](installation.zh-CN.md) · [示例清单](examples/README.zh-CN.md) · [贡献指南](../CONTRIBUTING.zh-CN.md)

在方言源码根目录配置目标实例配套的 gokb 驱动。请使用允许清理的专用测试库。
集成测试会创建并删除数据库对象，包括固定模式 `gorm_kb_accept_scope_a` 和 `gorm_kb_accept_scope_b`。这两个名称须预留给测试。每套数据库内依次运行各测试集。

## 构建与单元测试

根包单元测试使用模拟对象。竞态检测需要受支持的系统和 C 编译器。

```sh
go build -mod=readonly ./...
go vet -mod=readonly ./...
TZ=UTC go test -mod=readonly -race -count=1 .
```

## 实库集成测试

按[源码自测步骤](../README.zh-CN.md#从源码自测)配置 gokb 驱动和专用测试库的 `KINGBASE_DSN`。以下命令先只读核对实例模式，匹配后再运行带竞态检测的常规回归。测试 Oracle 模式时将 `mysql` 改为 `oracle`。

`KINGBASE_TEST_SDK_DIAGNOSTICS` 默认关闭，可以不设。这里在子 shell 中显式设为 `no`，避免继承外层环境中开启的诊断。

```sh
(
  export TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_SDK_DIAGNOSTICS=no
  KINGBASE_TEST_EXPECT_MODE=mysql go test -count=1 -v -run '^TestDatabaseMode$' ./integration &&
    go test -race -count=1 -v ./integration
)
```

启用 `KINGBASE_TEST_REQUIRE_DSN=yes` 可以避免缺少连接配置时整组用例被跳过。查看输出时应区分模式限定的跳过项。切换模式时，更新 gokb 驱动路径和连接串后重新执行。

`KINGBASE_DSN` 优先。未设置时，也可使用 `KINGBASE_MYSQL_DSN` 和 `KINGBASE_ORACLE_DSN`。
此时若启用强制检查，两个变量都必须提供。可用 `-run='/^mysql$'` 或 `-run='/^oracle$'` 选择与驱动匹配的子测试。

### 核对时区

只读检查输出的 `session_timezone` 是数据库会话时区，`TZ` 设置的是 Go 进程的本地时区。要统一为 UTC，可在键值格式的 `KINGBASE_DSN` 中设置 `TimeZone=UTC`。也可以沿用 `Asia/Shanghai`，无需修改实例默认值。

时间断言按列类型区分。比较时间点时，两个时区的表示可以不同。比较日期和时间时，按列精度核对各字段。

| 列类型 | MySQL 模式 | Oracle 模式 |
| --- | --- | --- |
| 默认 `time.Time` | `DATETIME`，比较日期和时间 | `TIMESTAMPTZ`，比较时间点 |
| `TIMESTAMP` | 时间点 | 日期和时间 |
| `TIMESTAMPTZ` | 时间点 | 时间点 |
| `DATETIME` | 日期和时间 | 日期和时间 |
| `DATE` | 年月日 | 年月日和时分秒 |
| `TIME` | 时分秒和小数秒 | 时分秒和小数秒 |

## gokb 原生诊断

`KINGBASE_TEST_SDK_DIAGNOSTICS` 是集成测试的可选环境变量。只有值为小写 `yes` 时，测试才会通过 `database/sql` 直接调用 gokb 执行三项附加诊断。未设置、留空或设为 `no` 时，只读检查显示 `sdk_diagnostics=false`，常规回归仍会执行方言的输出参数和多结果集用例。

建议只为下面这条命令启用诊断。它检查普通及预编译执行时复用的 OUT 参数能否清空为 NULL，以及跳过首个空结果集后能否读到下一组结果。

```sh
TZ=UTC KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_SDK_DIAGNOSTICS=yes \
  go test -count=1 -v -run='^(TestNullableProcedureOUT|TestSDKResultSetControl)$/^(mysql|oracle)$/^(sdk-exec|jump-empty-first)$' ./integration
```

[已验证的 gokb 驱动](installation.zh-CN.md)在这三项诊断中均会失败，`go test` 返回非零退出码。请单独记录诊断结果。将 `KINGBASE_TEST_SDK_DIAGNOSTICS=yes` 用于整套测试时，任一诊断失败都会使整个包显示 `FAIL`。

## GORM 上游回归

[上游回归](../integration/upstream/README.zh-CN.md)使用 GORM 的测试模块，需要 Go 1.24 或更高版本、Bash、Python 3 和 `patch`。该入口单独要求显式允许 DDL。上面的常规集成测试同样会写入数据库。

Oracle 默认将空字符串转为 NULL，会影响部分上游断言。请分开记录默认设置和连接级设置的结果，并附上 Go、gokb、实例版本、兼容模式、执行命令及通过、失败和跳过数。详见[兼容性说明](compatibility-limitations.zh-CN.md)和[验证记录](release-validation.zh-CN.md)。
