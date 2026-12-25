# GORM 上游回归

[方言测试说明](../../docs/testing.zh-CN.md) · [验证记录](../../docs/release-validation.zh-CN.md#上游-gorm-回归) · [兼容性说明](../../docs/compatibility-limitations.zh-CN.md)

## 测试范围

本目录运行 GORM v1.31.2 自带的测试，用来检查 GORM 的通用行为在 KingbaseES 上是否符合预期。日常验证方言时运行 `go test ./integration` 即可。升级 GORM、修改方言或排查跨数据库行为差异时，可单独运行本套回归。

| 测试范围 | 检查内容 |
| --- | --- |
| GORM 核心及辅助包 | 模型解析、语句构建、回调等框架行为 |
| `gorm.io/gorm/tests` | 通过金仓方言和 gokb 驱动访问实库，验证增删改查、关联、事务、迁移等行为 |

运行器按[版本清单](gorm-baseline.json)核对方言依赖版本和[上游归档](https://codeload.github.com/go-gorm/gorm/tar.gz/refs/tags/v1.31.2)的 SHA-256，在临时目录解压并应用测试补丁。补丁接入金仓连接，调整与数据库语法和行为有关的断言。GORM 核心实现和 gokb 驱动保持原样。归档采用 [MIT 许可证](LICENSE)。

## 运行方法

先按[测试说明](../../docs/testing.zh-CN.md#gorm-上游回归)准备运行环境，在[方言源码根目录配置 gokb](../../docs/installation.zh-CN.md#从源码构建方言)。将 `KINGBASE_DSN` 指向允许清理的专用测试库。本套测试会创建和删除数据库对象。确认目标库后，在方言根目录按兼容模式选择一条命令执行。

```sh
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash integration/upstream/run-official-gorm-tests.sh mysql -p=1 -parallel=1
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash integration/upstream/run-official-gorm-tests.sh oracle -p=1 -parallel=1
```

模式参数用于在建表前核对连接，省略时自动识别。需要保存逐项结果时，在运行前将 `KINGBASE_TEST_SUMMARY` 设为可写的 JSON 文件路径，每轮使用不同文件。

## 读取结果

汇总按顶层测试统计通过、失败和跳过数，子测试跳过数单列。请同时查看退出码和失败用例。`Verified test outcomes` 表示结果流完整，仍可能包含失败。`INVALID` 表示结果缺失或不完整，例如数据库测试包没有实际执行。

Oracle 模式默认将空字符串转为 NULL。需要对照时，先记录默认结果，再仅在本次连接串中设置 `ora_input_emptystr_isnull=off` 复跑。请分别记录两次结果。
