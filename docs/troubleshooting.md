# Troubleshooting

## Cannot resolve kingbase.com/gokb v0.0.0

The SDK is supplied locally; `v0.0.0` is a replacement placeholder. Configure the
SDK before tidy, fetching the adapter, or building. Add the replacement to the main `go.mod` in the adapter checkout or application. Setting `GOPRIVATE` alone does not provide a vendor SDK directory.

## SDK replacement points at the wrong directory

Pass the SDK directory containing `go.mod`, with module `kingbase.com/gokb`.
Keep it outside the public checkout. A ZIP file, archive's outer directory, or
server executable directory is not the module root.

## Adapter builds but the application cannot find gokb

Dependency modules' replacements are not inherited. Configure the SDK in the
application's main module. A local source review needs both adapter and SDK
replacements. See [installation](installation.md).

## Go fetches the adapter during a local review

Add the local adapter replacement before tidy. Save the importing `main.go`
first, because tidy removes unused requirements. Use the source-review flow
until a published version actually exists.

## Check the selected SDK

Inspect the SDK selected by the main `go.mod` without connecting:

```sh
go list -mod=readonly -m -f '{{.Dir}}' kingbase.com/gokb
```

To change SDKs, update `replace kingbase.com/gokb` and rebuild. There are no
mode-specific module files. `GOWORK=off` prevents ambient workspace overrides.

## VCS-status error before the first Git commit

Add `-buildvcs=false` to the failing local build/run command, for example:

```sh
GOWORK=off go run -buildvcs=false ./cmd/autodetect
```

This changes build metadata stamping, not SDK selection or SQL behavior.

## Connection fails or mode is unexpected

Check instance availability, host/port, user/database/credentials, and SDK/server
compatibility. Run `cmd/autodetect -expect-mode` for the intended mode. Explicit
`ModeMySQL` or `ModeOracle` does not change the server's mode.

## Duplicate RETURNING or get_last_insert_id error

Remove an enabled `get_last_insert_id` option from MySQL DSNs. The adapter
already uses `INSERT ... RETURNING` for generated IDs. Disabling returning in
the adapter changes generated-field behavior.

## Integration tests say ok but no server was used

Inspect skips with `-v` or `-json`. Set `KINGBASE_DSN`, enable
`KINGBASE_TEST_REQUIRE_DSN=yes`, and configure the matching SDK as shown in
[testing](testing.md). Missing DSNs without that flag cause skips.

## Error example exits with status 1

Check the expected cause in [the matrix](examples/README.md) and inspect cleanup
output. A panic, connection failure, mode mismatch, or different error does not
count as the expected demonstration result.

## Oracle strings, RETURNING mappings, and result streams

Consult [the compatibility notes](compatibility-limitations.md) before changing
server/session parameters, interpreting partial RETURNING results, or reading
interleaved results on one transaction.
