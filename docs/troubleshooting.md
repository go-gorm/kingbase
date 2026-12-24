# Troubleshooting

[Installation](installation.md) · [Usage](usage.md) · [Testing](testing.md)

## Go cannot resolve kingbase.com/gokb

The version `v0.0.0` points to a locally supplied SDK. Set the replacement in the module that builds the application before running `go mod tidy`. Check that the directory contains a `go.mod` declaring `module kingbase.com/gokb`.

If Go tries to download a local driver, set its replacement in the application too. Save the source file that imports the driver before running `go mod tidy`. Inspect the SDK selected by Go with the following command.

```sh
go list -mod=readonly -m -f '{{.Dir}}' kingbase.com/gokb
```

If a surrounding Go workspace supplies an unexpected replacement, try the command with `GOWORK=off`.

## A connection fails or the mode is unexpected

Check host, port, database, credentials, TLS and the server/SDK combination. With `KINGBASE_DSN` set, use the read-only check from the driver root. For Oracle replace `mysql` with `oracle`.

```sh
KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_EXPECT_MODE=mysql \
  go test -count=1 -v -run '^TestDatabaseMode$' ./integration
```

Explicit `ModeMySQL` and `ModeOracle` bypass detection. They leave the server configuration unchanged.

## Duplicate RETURNING or get_last_insert_id errors

Remove `get_last_insert_id=yes` from the MySQL DSN. The driver generates `INSERT ... RETURNING` for identity values. If you supplied an existing pool, check the DSN used to create it.

## Tests exit successfully without connecting

Use `-v` or `-json` to inspect skipped tests. Set `KINGBASE_TEST_REQUIRE_DSN=yes` and verify that the matching database subtests ran. For [negative examples](examples/README.md), check the expected failure and cleanup output.

## The integration package reports FAIL

Search for `--- FAIL:` and read the assertion for the most specific failing subtest. Some tests deliberately trigger SQL errors to check error handling. The last SQL statement in the log may belong to a passing test.

- For a time value mismatch, check the column type and [`session_timezone`](testing.md#check-the-time-zone) in the read-only check output.
- If the failing path includes `sdk-exec` or `jump-empty-first`, check whether [native diagnostics](testing.md#native-gokb-diagnostics) are enabled. Run the regular suite and direct diagnostics separately.

## Empty strings, partial results or OUT values look wrong

Check the [compatibility notes](compatibility-limitations.md) before changing server settings. Inspect the statement error and close any active result set before reading OUT values or reusing the connection.
