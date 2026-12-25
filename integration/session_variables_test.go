package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestSessionVariables checks actual values on a single connection. The raw
// transaction sets and reads the control value independently of the dialect.
func TestSessionVariables(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				session := db.Session(&gorm.Session{PrepareStmt: prepared})
				if prepared {
					defer session.ConnPool.(*gorm.PreparedStmtDB).Close()
				}
				t.Run("explicit-names", func(t *testing.T) {
					for _, v := range []int{23, 24} {
						var a, b, c, d int
						err := kingbase.Raw(session, "SELECT @session_value, :other, @session_value, ?", sql.Named("other", 31), 42, sql.Named("session_value", v)).Row().Scan(&a, &b, &c, &d)
						if err != nil || a != v || b != 31 || c != v || d != 42 {
							t.Fatalf("named values=%d,%d,%d,%d err=%v", a, b, c, d, err)
						}
					}
				})
				t.Run("protected-text", func(t *testing.T) {
					var literal string
					var answer int
					err := kingbase.Raw(session, "SELECT '@session_value @@version ?', ? AS \"label@x\" /* @v :fake ? */", 42).Row().Scan(&literal, &answer)
					if err != nil || literal != "@session_value @@version ?" || answer != 42 {
						t.Fatalf("literal=%q answer=%d err=%v", literal, answer, err)
					}
				})
				t.Run("missing-colon", func(t *testing.T) {
					var n int
					err := kingbase.Raw(session, "SELECT :missing", sql.Named("different", 33)).Row().Scan(&n)
					if err == nil || !strings.Contains(err.Error(), `missing SQL bind "missing"`) || errors.Is(err, kingbase.ErrSQLCompatibility) {
						t.Fatalf("wrong missing-name error: %v", err)
					}
				})
				if mode.name != "mysql" {
					t.Run("oracle-unresolved", func(t *testing.T) {
						var a, b int
						err := kingbase.Raw(session, "SELECT @session_value, ?", 42).Row().Scan(&a, &b)
						if err == nil || !strings.Contains(err.Error(), "missing Oracle bind") || errors.Is(err, kingbase.ErrSQLCompatibility) {
							t.Fatalf("unexpected Oracle behavior: %v", err)
						}
					})
					return
				}
				t.Run("pool-system", func(t *testing.T) {
					var version, expected string
					err := session.Raw("SELECT @@version, version()").Row().Scan(&version, &expected)
					if err != nil || version == "" || version != expected {
						t.Fatalf("pooled @@version=%q expected=%q err=%v", version, expected, err)
					}
				})
				t.Run("pool-missing-colon", func(t *testing.T) {
					var value int
					err := session.Raw("SELECT :missing").Row().Scan(&value)
					if err == nil || !strings.Contains(err.Error(), `missing MySQL bind "missing"`) {
						t.Fatalf("required colon name: %v", err)
					}
				})
				tx := session.Begin()
				if tx.Error != nil {
					t.Fatal(tx.Error)
				}
				defer func() {
					if err := tx.Rollback().Error; err != nil {
						t.Error(err)
					}
				}()
				conn := tx.Statement.ConnPool
				if prepared {
					conn = conn.(*gorm.PreparedStmtTX).Tx
				}
				ctx := context.Background()
				seed := func(t *testing.T) {
					t.Helper()
					if _, err := conn.ExecContext(ctx, "SET @session_value = 17"); err != nil {
						t.Fatal(err)
					}
				}
				check := func(t *testing.T, want int) {
					t.Helper()
					var got int
					if err := conn.QueryRowContext(ctx, "SELECT @session_value").Scan(&got); err != nil || got != want {
						t.Fatalf("underlying transaction: value=%d want=%d err=%v", got, want, err)
					}
				}
				t.Run("read-write", func(t *testing.T) {
					seed(t)
					var a, b int
					if err := kingbase.Raw(tx, "SELECT @session_value, 42").Row().Scan(&a, &b); err != nil || a != 17 || b != 42 {
						t.Fatalf("initial read=%d,%d err=%v", a, b, err)
					}
					if err := kingbase.Exec(tx, "SET @session_value = 29").Error; err != nil {
						t.Fatal(err)
					}
					check(t, 29)
					if err := kingbase.Raw(tx, "SELECT @session_value, 42").Row().Scan(&a, &b); err != nil || a != 29 || b != 42 {
						t.Fatalf("second read=%d,%d err=%v", a, b, err)
					}
					t.Logf("same transaction: 17 -> %d, answer=%d", a, b)
				})
				t.Run("rows-and-assignment", func(t *testing.T) {
					seed(t)
					rows, err := kingbase.Raw(tx, "SELECT @session_value := 35").Rows()
					if err != nil {
						t.Fatal(err)
					}
					defer rows.Close()
					var got int
					if !rows.Next() {
						t.Fatalf("no assignment result: %v", rows.Err())
					}
					if err := rows.Scan(&got); err != nil || got != 35 {
						t.Fatalf("assignment=%d err=%v", got, err)
					}
					if err := rows.Close(); err != nil {
						t.Fatal(err)
					}
					check(t, 35)
				})
				t.Run("system-variable", func(t *testing.T) {
					var got, want string
					if err := conn.QueryRowContext(ctx, "SELECT version()").Scan(&want); err != nil {
						t.Fatal(err)
					}
					if err := kingbase.Raw(tx, "SELECT @@version").Row().Scan(&got); err != nil || got != want {
						t.Fatalf("version=%q want=%q err=%v", got, want, err)
					}
					t.Logf("@@version=%s", got)
				})
				t.Run("variable-names", func(t *testing.T) {
					for _, q := range []string{"SET @1 = 21", "SET @_v = 22", "SET @v.name = 23"} {
						if _, err := conn.ExecContext(ctx, q); err != nil {
							t.Fatal(err)
						}
					}
					var a, b, c int
					if err := kingbase.Raw(tx, "SELECT @1, @_v, @v.name").Row().Scan(&a, &b, &c); err != nil || a != 21 || b != 22 || c != 23 {
						t.Fatalf("values=%d,%d,%d err=%v", a, b, c, err)
					}
				})
				t.Run("shadow", func(t *testing.T) {
					seed(t)
					var a, b int
					err := kingbase.Raw(tx, "SELECT @session_value, ?", sql.Named("session_value", 88), 42).Row().Scan(&a, &b)
					if err != nil || a != 88 || b != 42 {
						t.Fatalf("named override=%d,%d err=%v", a, b, err)
					}
					check(t, 17)
					t.Logf("explicit named value=%d answer=%d variable=17", a, b)
				})
				for _, tc := range []struct {
					name, sql string
					args      []any
				}{
					{"mixed-position", "SELECT @session_value, ?", []any{42}},
					{"mixed-name", "SELECT @session_value, :answer", []any{sql.Named("answer", 42)}},
					{"mixed-system", "SELECT @@version, ?", []any{42}},
					{"mixed-numeric", "SELECT @1, ?", []any{42}},
				} {
					t.Run(tc.name, func(t *testing.T) {
						seed(t)
						q := kingbase.Raw(tx, tc.sql, tc.args...)
						if q.Error != nil {
							t.Fatalf("build: %v", q.Error)
						}
						explained := q.Dialector.Explain(q.Statement.SQL.String(), q.Statement.Vars...)
						var a, b any
						err := q.Row().Scan(&a, &b)
						t.Logf("explain=%q error=%v", explained, err)
						if !errors.Is(err, kingbase.ErrSQLCompatibility) || !strings.HasSuffix(explained, ", 42") {
							t.Errorf("unexpected transport or log result")
						}
						check(t, 17)
					})
				}
				t.Run("blocked-write", func(t *testing.T) {
					seed(t)
					err := kingbase.Exec(tx, "SET @session_value = ?", 33).Error
					if !errors.Is(err, kingbase.ErrSQLCompatibility) {
						t.Errorf("expected compatibility error, got %v", err)
					}
					check(t, 17)
					t.Logf("after blocked SET: value=17")
				})
				t.Run("ordinary-raw-rows", func(t *testing.T) {
					seed(t)
					rows, err := tx.Raw("SELECT @session_value, ?", 42).Rows()
					if rows != nil {
						rows.Close()
						t.Fatal("unexpected result set")
					}
					if !errors.Is(err, kingbase.ErrSQLCompatibility) {
						t.Errorf("expected compatibility error, got %v", err)
					}
					check(t, 17)
				})
				t.Run("split-read", func(t *testing.T) {
					seed(t)
					var v, a, b int
					if err := kingbase.Raw(tx, "SELECT @session_value").Row().Scan(&v); err != nil {
						t.Fatal(err)
					}
					if err := kingbase.Raw(tx, "SELECT ?, ?", v, 42).Row().Scan(&a, &b); err != nil || a != 17 || b != 42 {
						t.Fatalf("separate binds=%d,%d err=%v", a, b, err)
					}
					t.Logf("separate binds=%d,%d", a, b)
				})
			})
		}
	})
}
