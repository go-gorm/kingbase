# Installation

Commands below use Bash/POSIX shell syntax. Use equivalent environment settings
and a vendor-supported SDK on other platforms. The SDK module root is the
directory containing its `go.mod`, not the ZIP file or the server's `bin` folder.

## Obtain the SDK

1. Open the [Kingbase download portal](https://www.kingbase.com.cn/download.html)
   and locate the matching Go/Golang driver, or obtain it from the corresponding
   vendor distribution.
2. Select the archive for the server and compatibility mode below. If an older
   archive is unavailable, request that version through Kingbase.
3. Extract it outside this repository. Locate the directory whose `go.mod`
   declares `module kingbase.com/gokb`.

| Mode | Server used in validation | Matching SDK archive |
| --- | --- | --- |
| `mysql` | `V009R003C018PS008`, MySQL mode | `KingbaseES_V009R003C018B0003_GOLANG.zip` |
| `oracle` | `V009R002C016PS003`, Oracle mode | `KingbaseES_V009R002C016B0006_GOLANG.zip` |

Both SDKs declare the same module path. Select one per build; these results do
not establish that either SDK supports both server combinations. The adapter's
`v0.0.0` SDK requirement is a local replacement placeholder, not a vendor tag.

The adapter declares Go 1.22. The chosen SDK must also support the toolchain.
Python and configuration scripts are not required to build or use the adapter.
The optional upstream GORM tests submodule requires Go 1.24 or newer.

## Build and review a source checkout

Use this flow for a local review, including before a release exists. Start in
the adapter checkout supplied for review; no published adapter module is needed.

```sh
go mod edit -replace=kingbase.com/gokb=/path/to/sdk/kingbase.com/gokb
go mod tidy
go build ./...
```

Use only the main `go.mod` and its `go.sum`. The SDK source stays in its original
directory. To change SDKs, update the same replacement and rebuild; no mode-specific
module files are needed. `GOWORK=off` can avoid ambient Go workspace overrides.

## Use a local adapter from an application

Create the application outside the adapter checkout. Replace the paths below;
select the SDK for the intended database mode.

```sh
export KINGBASE_ADAPTER_DIR='/path/to/adapter-checkout'
export KINGBASE_GOKB_DIR='/path/to/sdk/kingbase.com/gokb'
mkdir kingbase-demo
cd kingbase-demo
go mod init example.com/kingbase-demo
go mod edit -require=gorm.io/driver/kingbase@v0.0.0
go mod edit "-replace=gorm.io/driver/kingbase=$KINGBASE_ADAPTER_DIR"
go mod edit "-replace=kingbase.com/gokb=$KINGBASE_GOKB_DIR"
```

Save the [complete connection program](usage.md#complete-connection-program) as
`main.go` **before** running tidy, which removes unused requirements. Then:

```sh
go mod tidy
go run .
```

Set `KINGBASE_DSN` before running the application. Expect
`connected mode=mysql value=42` or the corresponding Oracle mode.

The application's main module must supply its own SDK replacement. An adapter
checkout does not configure its consumers: dependency modules' `replace`
directives are ignored. See the [Go Modules reference](https://go.dev/ref/mod#go-mod-file-replace).

## Install a published adapter version

Use this flow only after an actual adapter version is available. An empty
remote repository or an unpublished tag cannot satisfy `go get`. In an
application with `main.go` importing the adapter:

```sh
export KINGBASE_GOKB_DIR='/path/to/sdk/kingbase.com/gokb'
export KINGBASE_ADAPTER_VERSION='vX.Y.Z' # Replace with an existing adapter tag.
go mod edit "-replace=kingbase.com/gokb=$KINGBASE_GOKB_DIR"
go get "gorm.io/driver/kingbase@$KINGBASE_ADAPTER_VERSION"
go mod tidy
```

For an application previously using the local adapter replacement, remove that
replacement with `go mod edit -dropreplace=gorm.io/driver/kingbase`
before fetching the released version. Keep the SDK replacement. Paths in a
`go.mod` are literal; the shell expands the variables in the quoted commands.

## Configure a connection

Pass one DSN through application configuration. Examples and tests use
`KINGBASE_DSN`, but the dialect API accepts the string directly:

```sh
export KINGBASE_DSN='host=YOUR_HOST port=YOUR_PORT user=YOUR_USER password=YOUR_PASSWORD dbname=YOUR_DATABASE sslmode=disable'
go run ./cmd/autodetect
```

Application code calls `gorm.Open(kingbase.Open(dsn), &gorm.Config{})`. Initialization
executes `SHOW database_mode` and selects the actual MySQL/Oracle SQL behavior.
No mode parameter or mode-specific DSN name is required. `-expect-mode` on the
probe is an optional test assertion, not a configuration requirement.

The probe is read-only. Ports, users, and database names are deployment choices;
the example ports 54321 and 54322 are not adapter requirements. Initialize the
instances in the required compatibility mode first: `Mode` selects SQL behavior
and does not change a server's mode.

The example uses placeholder credentials and `sslmode=disable` for local
testing. Configure TLS and credentials for the actual deployment. Leave
`get_last_insert_id` disabled in MySQL mode: the adapter already generates
`INSERT ... RETURNING` to populate generated IDs.

Next: [usage](usage.md), [testing](testing.md), and [troubleshooting](troubleshooting.md).
