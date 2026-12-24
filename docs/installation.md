# Installation

[Driver overview](../README.md) · [Usage](usage.md)

Use Go 1.22 or later and a Go toolchain supported by your SDK. The commands below use a POSIX shell.

## Choose the SDK

Obtain the Go driver from [Kingbase](https://www.kingbase.com.cn/download.html) or your vendor distribution. These combinations have been tested together.

| Compatibility mode | KingbaseES version | SDK archive |
| --- | --- | --- |
| MySQL | `V009R003C018PS008` | `KingbaseES_V009R003C018B0003_GOLANG.zip` |
| Oracle | `V009R002C016PS003` | `KingbaseES_V009R002C016B0006_GOLANG.zip` |

Extract the SDK and locate the directory whose `go.mod` declares `module kingbase.com/gokb`. Each build uses one SDK. To switch SDKs, update its path and rebuild.

## Run a local application

Create the application outside the driver checkout. Substitute absolute paths for the checkout and SDK directories.

```sh
mkdir kingbase-demo
cd kingbase-demo
go mod init example.com/kingbase-demo
go mod edit -replace=gorm.io/driver/kingbase=/path/to/kingbase
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
```

Save the [connection example](usage.md#connect-and-query) as `main.go` before running `go mod tidy`. For a local test, replace the connection placeholders below. Use your deployment's TLS policy and secret management for real credentials.

```sh
export KINGBASE_DSN='host=HOST port=PORT user=USER password=PASSWORD dbname=DATABASE sslmode=disable'
go mod tidy
go run .
```

Expect `connected mode=mysql value=42` or `connected mode=oracle value=42`.
The application needs its own SDK replacement because Go ignores [replacements in dependencies](https://go.dev/ref/mod#go-mod-file-replace). The SDK requirement `v0.0.0` is a placeholder for that local directory.

To use a published version, remove the local driver replacement with `go mod edit -dropreplace=gorm.io/driver/kingbase`, keep the SDK replacement and run `go get gorm.io/driver/kingbase@VERSION` with an available tag.

## Build the driver from source

Run these commands in the driver checkout to build the packages and [examples](examples/README.md).

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
go mod tidy
go build ./...
```

In MySQL mode leave `get_last_insert_id` disabled. The driver uses `INSERT ... RETURNING` to read generated IDs. See [troubleshooting](troubleshooting.md) for module and connection errors.
