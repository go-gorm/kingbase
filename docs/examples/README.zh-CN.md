# 可运行示例

[安装说明](../installation.zh-CN.md) · [使用指南](../usage.zh-CN.md)

在方言源码目录配置配套的 gokb 驱动，将 `KINGBASE_DSN` 指向专用测试库。
从仓库根目录执行以下命令，只读检查 MySQL 兼容模式的连接。

```sh
go run ./docs/examples/connection-session -mode mysql -case connection-ok
```

验证 Oracle 兼容模式时请使用 `-mode oracle`。该参数用于核对自动识别的模式，模式不符时示例会退出。
请依次运行各用例。仅 `parse-ok` 和 `parse-error` 可省略连接串和 `-mode`。

## 用例

将命令中的目录和用例名替换为下表中的值。创建数据库对象的示例会检查清理结果，正常情况下最后输出 `fixture_cleanup_count=0`。

| 目录 | 预期退出码 0 | 预期退出码 1 | 数据库操作 |
| --- | --- | --- | --- |
| `connection-session` | `connection-ok`, `session-ok` | `connection-error`, `session-error` | 只读。无效模式在连接前报错 |
| `model-mapping` | `parse-ok`, `mapping-ok` | `parse-error`, `mapping-error` | 解析用例离线运行，映射用例在事务中建表 |
| `sql-building` | `sql-ok` | `sql-error` | 事务内构造并执行 SQL |
| `data-results` | `data-ok`, `result-ok` | `data-error`, `result-error` | 事务内读写数据、扫描结果和检查错误 |
| `migration-metadata` | `migration-ok`, `metadata-ok` | `migration-error`, `metadata-error` | 事务内执行 DDL 并查询元数据 |
| `transaction-management` | `transaction-ok`, `checks` | `transaction-error` | 验证提交、回滚和跨连接可见性，结束后清理 |
| `association-management` | `association-ok`, `checks` | `association-error` | 事务内验证关联写入与查询 |
| `pl-calls` | `out`, `multi` | 无 | 事务内创建存储过程和模式 |

## 核对预期错误

如需核实程序自身的退出码，请先用 `go build` 构建可执行文件。`go run` 会打印子程序的退出状态，自身退出码可能不同。`checks` 用例会在内部检查成功和失败两条路径。

| 用例 | 退出码为 1 时应核实的原因 |
| --- | --- |
| `connection-error` | 指定了无效的兼容模式 |
| `session-error` | 上下文取消，后续恢复查询成功 |
| `parse-error` | 模型字段类型不受支持 |
| `mapping-error` | 显式指定的数据库类型不存在，SQLSTATE 为 `42704` |
| `sql-error` | 查询条件语法错误，SQLSTATE 为 `42601` |
| `data-error` | 唯一键冲突，错误转换为 `gorm.ErrDuplicatedKey` |
| `result-error` | 查询结果无法转换为接收类型 |
| `migration-error` | 索引方法不受支持 |
| `metadata-error` | 表已存在，元数据查询的上下文被取消 |
| `transaction-error` | 业务校验未通过，相关记录已回滚 |
| `association-error` | 关联关系不受支持，已有数据保持不变 |

若程序崩溃、连接异常或清理失败，应判定示例未通过。

## 存储过程调用

```sh
go run ./docs/examples/pl-calls -mode mysql -case out
go run ./docs/examples/pl-calls -mode mysql -case multi
```

`out` 检查输出参数，`multi` 检查两组结果。两个示例都会验证调用后能否继续使用原事务连接。
