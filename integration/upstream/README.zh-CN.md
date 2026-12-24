# GORM 上游回归

[测试说明](../../docs/testing.zh-CN.md) · [兼容性说明](../../docs/compatibility-limitations.zh-CN.md)

回归包含 GORM 核心测试和数据库测试，会创建并删除数据库对象。请先配置配套 SDK 和专用测试库的 `KINGBASE_DSN`，然后在方言仓库根目录按实际模式选择一条命令执行。

```sh
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash integration/upstream/run-official-gorm-tests.sh mysql -p=1 -parallel=1
TZ=UTC KINGBASE_TEST_ALLOW_DDL=yes bash integration/upstream/run-official-gorm-tests.sh oracle -p=1 -parallel=1
```

模式参数用于在建表前核对连接，省略时自动识别。回归入口根据[版本清单](gorm-baseline.json)核对 `go.mod` 中的依赖版本和归档文件的校验值，在临时目录解压源码并应用测试补丁。结果检查会识别未完成或缺失的测试，包含对 `gorm.io/gorm/tests` 测试包的检查。

[原始归档](https://codeload.github.com/go-gorm/gorm/tar.gz/refs/tags/v1.31.2)包含未经修改的 GORM v1.31.2 源码，采用 [MIT 许可证](LICENSE)。
