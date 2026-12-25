# Install the dialect and configure the gokb driver

[Dialect overview](../README.md) · [Usage](usage.md)

The KingbaseES dialect, `gorm.io/driver/kingbase`, depends on `gorm.io/gorm v1.31.2` and the Go driver supplied by Kingbase, `kingbase.com/gokb`. Use Go 1.22 or later and a toolchain supported by the selected driver. The commands below use a POSIX shell.

## Choose the gokb driver

Obtain the Go driver for your server from [Kingbase](https://www.kingbase.com.cn/download.html) or your vendor distribution. These combinations have been tested together.

| Compatibility mode | KingbaseES version | gokb driver archive |
| --- | --- | --- |
| MySQL | `V009R003C018PS008` | `KingbaseES_V009R003C018B0003_GOLANG.zip` |
| Oracle | `V009R002C016PS003` | `KingbaseES_V009R002C016B0006_GOLANG.zip` |

Extract the archive and locate the directory whose `go.mod` declares `module kingbase.com/gokb`. Use its absolute path for `/path/to/gokb` below. Both drivers share a module path. Select one per build and update the path and rebuild when switching drivers.

## Use the dialect in an application

Go needs access to `gorm.io/driver/kingbase` through a module proxy or direct repository access. For HTTP 404 errors, [check module resolution and permissions](troubleshooting.md#go-cannot-resolve-gormiodriverkingbase).

Create the application outside the dialect checkout. For an existing application, run only the last command in the main module's root directory.

```sh
mkdir kingbase-demo
cd kingbase-demo
go mod init example.com/kingbase-demo
go mod edit -replace=kingbase.com/gokb=/path/to/gokb
```

Save the [connection example](../README.md#connect-to-kingbasees) as `main.go` and enter your local test connection details. Run the following commands. Go resolves the dialect module from the import in your code. No path to a local dialect checkout is needed.

```sh
go mod tidy
go run .
```

A successful connection prints `connected to kingbase`. To read the DSN from the environment and check parameter binding, see [Connect and query](usage.md#connect-and-query).

The `replace` above selects only the gokb driver supplied by Kingbase. The dialect uses `kingbase.com/gokb v0.0.0` as a placeholder. Configure the driver in the application because Go ignores [replace directives in dependencies](https://go.dev/ref/mod#go-mod-file-replace).

## Build the dialect from source

To develop or test the dialect, configure gokb in the dialect repository root and build the dialect and [examples](examples/README.md).

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/gokb
go mod tidy
go build ./...
```

In MySQL mode leave `get_last_insert_id` disabled. The dialect uses `INSERT ... RETURNING` to read generated IDs. See [troubleshooting](troubleshooting.md) for module and connection errors.
