# 2026 年 12 月源码验证记录

本页记录 2026 年 12 月 7 日首次提交时的 Linux 验证和下文列出的原生 Windows 验证。结果仅适用于当时的源码。当前运行方法见[测试说明](testing.zh-CN.md)。

## 环境与范围

Linux/amd64 使用 Go 1.26.2、`gorm.io/gorm v1.31.2`，设置 `TZ=UTC` 和 `GOWORK=off`。
两个模式分别使用对应的原厂 SDK。上游数据库测试按数据库会话时区设置 Go 的 `time.Local`。

| 模式 | 金仓版本 | gokb SDK |
| --- | --- | --- |
| MySQL | `V009R003C018PS008` | `V009R003C018B0003` |
| Oracle | `V009R002C016PS003` | `V009R002C016B0006` |

## Linux 方言测试

下表中的三项数字依次为通过、失败、跳过。顶层与叶子是同一次执行的不同统计口径，不能相加。单测和集成测试均启用了 `-race -count=1`。

| 项目 | MySQL | Oracle |
| --- | --- | --- |
| 构建、静态检查及模块校验 | 通过 | 通过 |
| 单测顶层 | 62 / 0 / 0 | 62 / 0 / 0 |
| 单测叶子 | 389 / 0 / 0 | 389 / 0 / 0 |
| 集成顶层 | 108 / 0 / 0 | 108 / 0 / 0 |
| 集成叶子 | 1617 / 0 / 10 | 1531 / 0 / 7 |
| 独立应用连接及增删改查回滚 | 通过 | 通过 |
| 运行示例 | 26 / 26 符合预期 | 26 / 26 符合预期 |

示例检查包含预期错误、退出码及适用的清理结果。格式、Shell 语法和 13 个回归结果检查均通过。

## 原生 SDK 诊断

每种模式有三项可选的 gokb 直连检查，常规回归中跳过。单独开启时，普通和预编译两项 NULL OUT 接收变量保留了旧值，预编译 CALL 在未先调用 `Next` 时跳过了后续结果集。方言对应的用例均通过。其余跳过项与模式有关。参见[原生诊断](testing.zh-CN.md#gokb-原生诊断)。

## 上游 GORM 回归

验证归档版本及校验值后，在临时目录应用测试补丁。未开启 SQL 诊断补丁。所有测试流均完成，包含 `gorm.io/gorm/tests` 包。上游回归未启用竞态检测。每次执行包含 101 个核心及辅助测试和 412 个数据库测试，以下为顶层统计。

| 连接配置 | 通过 | 失败 | 跳过 | 退出码 |
| --- | ---: | ---: | ---: | ---: |
| MySQL 默认 | 481 | 0 | 32 | 0 |
| Oracle 默认 `ora_input_emptystr_isnull=on` | 474 | 7 | 32 | 1 |
| Oracle 仅当前连接设置 `ora_input_emptystr_isnull=off` | 481 | 0 | 32 | 0 |

Oracle 默认设置下的失败项为 `TestFullSaveAssociations`、`TestDefaultValue`、`TestUseDBInHooks`、`TestUniqueColumn`、`TestSerializer`、`TestSerializerZeroValue` 和 `TestSerializerAssignFirstOrCreate`。
连接级对照保留了实例的默认设置。跳过项包括其他数据库专用测试、部分 SQL 和迁移断言及不支持的外键形式。参见[上游回归说明](../integration/upstream/README.zh-CN.md)及[兼容性说明](compatibility-limitations.zh-CN.md)。

## 原生 Windows 方言测试

Windows/amd64 使用提交 `d5480498c33e093afc42be7e37ad580ce008e07b`、Go 1.26.2 和 MinGW-w64 GCC 16.2.0。客户端通过 SSH 转发连接 VMware 中的 Ubuntu 实例。每种模式分别使用配套 SDK 和独立临时数据库。主机时区为 UTC+08:00，数据库会话为 UTC。Oracle 保留默认的空串转 NULL 设置。

| 项目 | MySQL | Oracle |
| --- | --- | --- |
| 构建、静态检查及模块校验 | 通过 | 通过 |
| 单测顶层 | 62 / 0 / 0 | 62 / 0 / 0 |
| 单测叶子 | 389 / 0 / 0 | 389 / 0 / 0 |
| 实库集成顶层 | 108 / 0 / 0 | 108 / 0 / 0 |
| 实库集成叶子 | 1617 / 0 / 10 | 1531 / 0 / 7 |

测试使用 `go test -mod=readonly -race -count=1 -json`，分别指定 `.` 和 `./integration`。集成测试要求 `KINGBASE_TEST_REQUIRE_DSN=yes`。首次 MySQL 测试因虚拟机地址变化中断，表中采用完整重跑结果。

Windows 验证覆盖构建、单元测试与实库集成测试。上游回归及示例结果来自 Linux。验证范围未包含最低 Go 版本、其他平台或版本组合、通过发布标签安装。持续集成的运行条件见[贡献指南](../CONTRIBUTING.zh-CN.md)。
