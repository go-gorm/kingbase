# 安装金仓方言与配置 gokb 驱动

[方言首页](../README.zh-CN.md) · [使用指南](usage.zh-CN.md)

金仓方言的模块路径是 `gorm.io/driver/kingbase`。方言依赖 `gorm.io/gorm v1.31.2` 和金仓提供的 Go 驱动 `kingbase.com/gokb`。请使用 Go 1.22 或更高版本，并满足所选驱动的工具链要求。以下命令使用 POSIX shell。

## 选择 gokb 驱动

从[金仓下载中心](https://www.kingbase.com.cn/download.html)或配套发行包获取与实例匹配的 Go 驱动。下表列出经过验证的组合。

| 兼容模式 | KingbaseES 版本 | gokb 驱动压缩包 |
| --- | --- | --- |
| MySQL | `V009R003C018PS008` | `KingbaseES_V009R003C018B0003_GOLANG.zip` |
| Oracle | `V009R002C016PS003` | `KingbaseES_V009R002C016B0006_GOLANG.zip` |

解压后，找到 `go.mod` 声明了 `module kingbase.com/gokb` 的目录。下文的 `/path/to/gokb` 均指该目录的绝对路径。两套驱动的模块路径相同，每次构建选择一套。切换时请更新路径并重新编译。

## 在应用中使用方言

请确认当前 Go 环境能通过模块代理或直接访问仓库获取 `gorm.io/driver/kingbase`。遇到 HTTP 404 时，请先[检查模块路径和访问权限](troubleshooting.zh-CN.md#go-找不到-gormiodriverkingbase)。

在方言源码目录之外创建应用。已有应用可在主模块根目录直接执行最后一条命令。

```sh
mkdir kingbase-demo
cd kingbase-demo
go mod init example.com/kingbase-demo
go mod edit -replace=kingbase.com/gokb=/path/to/gokb
```

将[首页连接示例](../README.zh-CN.md#连接金仓数据库)保存为 `main.go` 并填写本地测试库参数，再执行下列命令。Go 会根据源码中的 `import` 解析方言模块，应用无需指定方言源码目录。

```sh
go mod tidy
go run .
```

连接成功时输出 `connected to kingbase`。要从环境变量读取连接串并检查参数绑定，请参阅[连接并查询](usage.zh-CN.md#连接并查询)。

上面的 `replace` 只用于选择金仓提供的 gokb 驱动。方言依赖中 `kingbase.com/gokb v0.0.0` 的版本号是占位符。Go 只应用[主模块的替换配置](https://go.dev/ref/mod#go-mod-file-replace)，因此请在编译应用的模块中配置驱动。

## 从源码构建方言

开发或测试方言时，在方言源码根目录配置 gokb，编译方言和[示例](examples/README.zh-CN.md)。

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/gokb
go mod tidy
go build ./...
```

MySQL 模式请保持 `get_last_insert_id` 关闭。方言通过 `INSERT ... RETURNING` 回填自增主键。依赖解析或连接失败时，请查阅[常见问题](troubleshooting.zh-CN.md)。
