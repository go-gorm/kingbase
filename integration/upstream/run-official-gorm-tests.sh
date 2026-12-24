#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
driver_root=$(cd "$script_dir/../.." && pwd)
python=python3
case "$OSTYPE" in
    msys*|cygwin*) python=python.exe ;;
esac
export PYTHONUTF8=1

usage() {
    echo "usage: KINGBASE_DSN=... KINGBASE_TEST_ALLOW_DDL=yes $0 [mysql|oracle] [go test arguments...]" >&2
}

# A mode is optional and only checks the expected server. The adapter detects
# the actual mode from the common DSN before any upstream fixture DDL runs.
mode=""
if [[ $# -gt 0 && "$1" != -* ]]; then
    mode=$1
    shift
    case "$mode" in
        mysql|oracle) ;;
        *) usage; exit 2 ;;
    esac
fi
test_dsn=${KINGBASE_DSN:-}
if [[ -z "$test_dsn" && -n "$mode" ]]; then
    case "$mode" in
        mysql) test_dsn=${KINGBASE_MYSQL_DSN:-} ;;
        oracle) test_dsn=${KINGBASE_ORACLE_DSN:-} ;;
    esac
fi
if [[ ${KINGBASE_TEST_ALLOW_DDL:-} != "yes" ]]; then
    echo "refusing to run: set KINGBASE_TEST_ALLOW_DDL=yes after confirming the DSN points to a disposable test database/schema" >&2
    exit 2
fi
if [[ -z "$test_dsn" ]]; then
    echo "refusing to run: KINGBASE_DSN is not set" >&2
    exit 2
fi
gokb_source=$(
    cd "$driver_root"
    GOWORK=off go list -mod=readonly -m -f '{{.Dir}}' kingbase.com/gokb
)
driver_module_path=$driver_root
case "$OSTYPE" in
    msys*|cygwin*)
        # Native Go needs Windows paths inside -replace values.
        driver_module_path=$(cygpath -am "$driver_root")
        gokb_source=$(cygpath -am "$gokb_source")
        ;;
esac
# Verify the actual instance before the upstream TestMain can execute DDL.
(
    cd "$driver_root"
    GOWORK=off KINGBASE_DSN="$test_dsn" KINGBASE_TEST_REQUIRE_DSN=yes KINGBASE_TEST_EXPECT_MODE="$mode" \
        go test -mod=readonly -count=1 -run '^TestDatabaseMode$' ./integration
)

temporary_parent=$(mktemp -d -t gorm-kingbase-official-XXXXXXXX)
# logger/TestSlogLogger asserts that the source path contains
# "gorm/logger/slog_test.go". Keep that upstream path assumption intact.
temporary_root="$temporary_parent/gorm"
cleanup() {
    rm -rf -- "$temporary_parent"
}
trap cleanup EXIT

"$python" "$script_dir/prepare-official-gorm.py" "$temporary_root"
patch -s --batch --forward --fuzz=0 -d "$temporary_root" -p1 < "$script_dir/official-gorm-tests.patch"
patch -s --batch --forward --fuzz=0 -d "$temporary_root" -p1 < "$script_dir/official-gorm-assertions.patch"
if [[ ${KINGBASE_DIAGNOSTIC_SQL:-} == "yes" ]]; then
    # Report every ToSQL mismatch in one diagnostic run. This is intentionally
    # opt-in and is not used for pass/fail regression counts.
    patch -s --batch --forward --fuzz=0 -d "$temporary_root" -p1 < "$script_dir/official-gorm-sql-diagnostic.patch"
fi

(
    cd "$temporary_root"
    # Always run the exact tag declared by the adapter, including its core
    # tests. Count executed entries from JSON, never from a hardcoded total.
    core_status=0
    GOWORK=off go test -json -count=1 ./... "$@" || core_status=$?

    cd "$temporary_root/tests"
    go mod edit -require=gorm.io/driver/kingbase@v0.0.0
    go mod edit -replace=gorm.io/driver/kingbase="$driver_module_path"
    # Dependency-module replace directives are not transitive. Until gokb has
    # a public tag, repeat the selected replacement in this temp module.
    go mod edit -replace=kingbase.com/gokb="$gokb_source"
    database_status=0
    GOWORK=off GORM_DIALECT=kingbase GORM_DSN="$test_dsn" go test -json -count=1 -mod=mod ./... "$@" || database_status=$?
    if (( core_status != 0 || database_status != 0 )); then
        exit 1
    fi
) | KINGBASE_TEST_REQUIRE_PACKAGE=gorm.io/gorm/tests "$python" "$script_dir/summarize-test-json.py"
