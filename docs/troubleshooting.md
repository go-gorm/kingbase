# Troubleshooting

[Installation](installation.md) · [Usage](usage.md) · [Testing](testing.md)

## Go cannot resolve gorm.io/driver/kingbase

Check that your source imports `gorm.io/driver/kingbase`. Verify that the dialect module is available from your application's module root.

```sh
go list -m gorm.io/driver/kingbase@latest
```

For `unrecognized import path` or HTTP 404 errors, check the module proxy, import path resolution and repository access. Once Go can fetch the dialect, run `go mod tidy`.

## Go cannot resolve kingbase.com/gokb

`kingbase.com/gokb` is the Go driver supplied by Kingbase. Its version `v0.0.0` is a placeholder. Follow the [installation guide](installation.md) to configure the driver in the main module. Check that the target directory contains a `go.mod` declaring `module kingbase.com/gokb`. Inspect the selected driver directory with this command.

```sh
go list -mod=readonly -m -f '{{.Dir}}' kingbase.com/gokb
```

If a surrounding Go workspace supplies an unexpected module path, try the command with `GOWORK=off`.

## A connection fails or the mode is unexpected

Check the host, port, database, credentials and TLS settings. Confirm that the gokb driver matches the server version. With `KINGBASE_DSN` set, run the read-only check from the dialect repository root. For Oracle mode, change `mysql` to `oracle`.

```sh
KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_EXPECT_MODE=mysql \
  go test -count=1 -v -run '^TestDatabaseMode$' ./integration
```

Explicit `ModeMySQL` and `ModeOracle` bypass detection. They leave the server configuration unchanged.

## Duplicate RETURNING or get_last_insert_id errors

Remove `get_last_insert_id=yes` from the MySQL DSN. The dialect generates `INSERT ... RETURNING` for identity values. If you supplied an existing pool, check the DSN used to create it.

## Tests exit successfully without connecting

Use `-v` or `-json` to inspect skipped tests. Set `KINGBASE_TEST_REQUIRE_DSN=yes` and verify that the matching database subtests ran. For [negative examples](examples/README.md), check the expected failure and cleanup output.

## The integration package reports FAIL

Search for `--- FAIL:` and read the assertion for the most specific failing subtest. Some tests deliberately trigger SQL errors to check error handling. The last SQL statement in the log may belong to a passing test.

- For a time value mismatch, check the column type and [`session_timezone`](testing.md#check-the-time-zone) in the read-only check output.
- If the failing path includes `sdk-exec` or `jump-empty-first`, check whether [native diagnostics](testing.md#native-gokb-diagnostics) are enabled. Run the regular suite and direct diagnostics separately.

## Empty strings, partial results or OUT values look wrong

Check the [compatibility notes](compatibility-limitations.md) before changing server settings. Inspect the statement error and close any active result set before reading OUT values or reusing the connection.
