# 安装与 SDK 选择

[驱动首页](../README.zh-CN.md) · [使用指南](usage.zh-CN.md)

请使用 Go 1.22 或更高版本，同时满足 SDK 对 Go 工具链的要求。以下命令使用 POSIX shell 语法。

## 选择 SDK

可从[金仓下载中心](https://www.kingbase.com.cn/download.html)或配套发行包获取 Go 驱动。下表列出经过验证的数据库与 SDK 组合。

| 兼容模式 | KingbaseES 版本 | SDK 压缩包 |
| --- | --- | --- |
| MySQL | `V009R003C018PS008` | `KingbaseES_V009R003C018B0003_GOLANG.zip` |
| Oracle | `V009R002C016PS003` | `KingbaseES_V009R002C016B0006_GOLANG.zip` |

解压 SDK，找到 `go.mod` 中声明了 `module kingbase.com/gokb` 的目录。
每次编译选择一套 SDK，切换时需更新路径并重新编译。

## 运行本地应用

在方言源码目录之外创建应用。将下面的方言源码路径和 SDK 路径替换为实际的绝对路径。

```sh
mkdir kingbase-demo
cd kingbase-demo
go mod init example.com/kingbase-demo
go mod edit -replace=gorm.io/driver/kingbase=/path/to/kingbase
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
```

先将[连接示例](usage.zh-CN.md#连接并查询)保存为 `main.go`，再执行 `go mod tidy`。
下方连接串仅用于本地测试，请替换占位符。正式环境请按部署要求配置 TLS 并妥善管理凭据。

```sh
export KINGBASE_DSN='host=HOST port=PORT user=USER password=PASSWORD dbname=DATABASE sslmode=disable'
go mod tidy
go run .
```

成功后会输出 `connected mode=mysql value=42` 或 `connected mode=oracle value=42`。
Go 会忽略[依赖模块中的 replace 指令](https://go.dev/ref/mod#go-mod-file-replace)，因此应用需要自行指定 SDK 路径。SDK 的版本号 `v0.0.0` 是本地替换的占位符。

若改用已发布的方言版本，执行 `go mod edit -dropreplace=gorm.io/driver/kingbase` 移除方言的本地替换，保留 SDK 的替换，再将 `go get gorm.io/driver/kingbase@VERSION` 中的 `VERSION` 换成可用的版本标签并执行。

## 从源码构建方言

在方言源码根目录执行以下命令，编译驱动和[示例](examples/README.zh-CN.md)。

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
go mod tidy
go build ./...
```

MySQL 模式请保持 `get_last_insert_id` 关闭。方言通过 `INSERT ... RETURNING` 回填自增主键。依赖解析或连接失败时，请查阅[常见问题](troubleshooting.zh-CN.md)。
