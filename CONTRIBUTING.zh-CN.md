# 贡献指南

请将金仓特有的处理保留在 `gorm.io/driver/kingbase` 方言层。方言依赖 `gorm.io/gorm v1.31.2`。
请单独获取[配套的 gokb 驱动](docs/installation.zh-CN.md)。提交前排除 gokb 源码和压缩包、本地路径和连接凭据。

## 提交拉取请求前

按[测试说明](docs/testing.zh-CN.md)分别验证各组数据库和 gokb 驱动。变更功能时请补充对应的回归用例。
在拉取请求中列出执行命令、版本、失败项、跳过项和两种兼容模式之间的差异。

## 持续集成

`tests.yml` 在推送和提交拉取请求时检查格式、补丁空白字符、Shell 语法和回归结果统计逻辑。这些源码检查可在未安装 gokb 驱动时执行。

手动触发的 `sdk-tests.yml` 在带有 `kingbase` 标签的受信任自托管 Linux 运行器上执行。
请在运行器上安装 C 编译器、Bash 和两套已授权的 gokb 驱动，使用专用测试库，并只对审核过的版本触发工作流。
仓库需配置以下变量和密钥。

| 名称 | 类型 | 内容 |
| --- | --- | --- |
| `KINGBASE_MYSQL_GOKB_DIR` | 变量 | MySQL 模式的 gokb 驱动模块目录 |
| `KINGBASE_ORACLE_GOKB_DIR` | 变量 | Oracle 模式的 gokb 驱动模块目录 |
| `KINGBASE_MYSQL_DSN` | 密钥 | MySQL 测试库连接串 |
| `KINGBASE_ORACLE_DSN` | 密钥 | Oracle 测试库连接串 |

两个任务依次执行。每个任务会编译方言，运行 `go vet` 和开启竞态检测的单测，核对实例模式，再运行开启竞态检测的集成测试。
