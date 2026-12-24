// 在金仓实库检查链式 SQL 参数错误、会话复用和事务内恢复。
package integration_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kingbase.com/gokb"
)

type rawErrorItem struct{ ID int64 }

// Exercise the exact Row().Scan call even against the unfixed adapter. A
// panic is a test failure, never an acceptable substitute for a bind error.
func scanRawRow(t *testing.T, q *gorm.DB, n *int) (err error) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("Row().Scan panicked: %v (query error=%v)", p, q.Error)
		}
	}()
	row := q.Row()
	t.Logf("Row nil=%t query error=%v", row == nil, q.Error)
	return row.Scan(n)
}

func TestRawChainErrors(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				root := db.Session(&gorm.Session{PrepareStmt: prepared})
				if prepared {
					defer root.ConnPool.(*gorm.PreparedStmtDB).Close()
				}
				for _, chain := range []string{"root", "model", "table"} {
					for _, end := range []string{"row", "rows", "scan", "find"} {
						t.Run(chain+"/"+end, func(t *testing.T) {
							base := root
							switch chain {
							case "model":
								base = root.Model(&rawErrorItem{})
							case "table":
								base = root.Table("raw_error_items")
							}
							q := kingbase.Raw(base, "SELECT :missing")
							var n int
							var err error
							switch end {
							case "row":
								err = scanRawRow(t, q, &n)
							case "rows":
								rows, e := q.Rows()
								if rows != nil {
									rows.Close()
									t.Fatal("unexpected result set")
								}
								err = e
							case "scan":
								err = q.Scan(&n).Error
							case "find":
								err = q.Find(&n).Error
							}
							t.Logf("same session=%t error=%v base error=%v", q == base, err, base.Error)
							if err == nil || !strings.Contains(err.Error(), `missing SQL bind "missing"`) || base.Error != nil || base.Statement.SQL.Len() != 0 || len(base.Statement.Vars) != 0 {
								t.Fatal("lost bind error or modified source session")
							}
							if err := kingbase.Raw(base, "SELECT ?", 42).Row().Scan(&n); err != nil || n != 42 {
								t.Fatalf("reuse: value=%d error=%v", n, err)
							}
						})
					}
				}
				t.Run("expression", func(t *testing.T) {
					q := root.Table("raw_error_items").Where(kingbase.Expr("id = ?"))
					var n int
					if err := scanRawRow(t, q, &n); err == nil || !strings.Contains(err.Error(), "missing SQL bind argument 1") {
						t.Fatalf("expression: %v", err)
					}
				})
				t.Run("blank-expression", func(t *testing.T) {
					var n int
					err := scanRawRow(t, kingbase.Raw(root, "SELECT 42 ?", kingbase.Expr("  ")), &n)
					if !errors.Is(err, kingbase.ErrSQLCompatibility) || n != 0 {
						t.Fatalf("empty expression: value=%d error=%v", n, err)
					}
				})
				t.Run("valid-lists", func(t *testing.T) {
					var n int
					q := kingbase.Raw(root, "SELECT 42 WHERE 2 IN ? AND 1 IN (?) AND (1 IN ?) IS NULL AND CAST(? AS integer) IS NULL",
						[]int{1, 2}, []int{1, 2}, []int{}, (*int)(nil))
					if err := scanRawRow(t, q, &n); err != nil || n != 42 {
						t.Fatalf("lists and NULL: value=%d error=%v", n, err)
					}
					t.Logf("lists and NULL: value=%d", n)
				})
				t.Run("upstream", func(t *testing.T) {
					base := root.Model(&rawErrorItem{})
					cause := errors.New("earlier failure")
					base.AddError(cause)
					var n int
					q := kingbase.Raw(base, "SELECT :missing")
					err := scanRawRow(t, q, &n)
					if !errors.Is(err, cause) || base.Error != cause || q.Error != cause || kingbase.Exec(base, "SELECT ?").Error != cause {
						t.Fatalf("upstream failure lost: %v base=%v", err, base.Error)
					}
				})
				t.Run("nested", func(t *testing.T) {
					bad := kingbase.Raw(root, "SELECT 7", 99)
					var n int
					err := scanRawRow(t, kingbase.Raw(root, "SELECT (?)", bad), &n)
					t.Logf("outer value=%d error=%v", n, err)
					if err == nil || !strings.Contains(err.Error(), "unused SQL bind argument 1") || n != 0 {
						t.Fatal("invalid subquery was accepted")
					}
				})
				t.Run("replacement", func(t *testing.T) {
					first := kingbase.Raw(root, "SELECT ?", 11)
					var a, b int
					err := scanRawRow(t, kingbase.Raw(first, "SELECT ?", 22), &b)
					if err != nil || b != 22 {
						t.Fatalf("replacement: value=%d error=%v", b, err)
					}
					if err := scanRawRow(t, first, &a); err != nil || a != 11 {
						t.Fatalf("original: value=%d error=%v", a, err)
					}
					t.Logf("independent templates: original=%d replacement=%d", a, b)
				})
				t.Run("database-error", func(t *testing.T) {
					base := root.Table("raw_error_items")
					var n int
					err := scanRawRow(t, kingbase.Raw(base, "SELECT missing_item_column FROM (SELECT 1 AS id) src"), &n)
					var server *gokb.Error
					if !errors.As(err, &server) || string(server.Code) != "42703" {
						t.Fatalf("lost server error: %v", err)
					}
					t.Logf("server SQLSTATE=%s", server.Code)
					if err := kingbase.Raw(base, "SELECT ?", 42).Row().Scan(&n); err != nil || n != 42 {
						t.Fatalf("recovery: %d %v", n, err)
					}
				})
				t.Run("lazy-subquery", func(t *testing.T) {
					withSQLProbe(t, root, func(tx *gorm.DB, ns string) {
						table := sqlProbeName(tx, ns+".items")
						if err := tx.Exec("CREATE TABLE " + table + " (id integer)").Error; err != nil {
							t.Fatal(err)
						}
						if err := tx.Exec("INSERT INTO " + table + " VALUES (40)").Error; err != nil {
							t.Fatal(err)
						}
						sub := tx.Table(ns + ".items").Select("id").Where(kingbase.Expr("id = ?", 40))
						var n int
						err := scanRawRow(t, kingbase.Raw(tx, "SELECT CAST(? AS integer) + (?)", 2, sub), &n)
						if err != nil || n != 42 || sub.Statement.SQL.Len() != 0 || sub.Error != nil {
							t.Fatalf("nested value=%d err=%v source=%v", n, err, sub.Error)
						}
						t.Logf("nested value=%d", n)
					})
				})
				t.Run("transaction", func(t *testing.T) {
					withSQLProbe(t, root, func(tx *gorm.DB, ns string) {
						table := sqlProbeName(tx, ns+".items")
						if err := tx.Exec("CREATE TABLE " + table + " (id integer)").Error; err != nil {
							t.Fatal(err)
						}
						base := tx.Table(ns + ".items")
						bad := kingbase.Exec(base, "INSERT INTO "+table+" (id) VALUES (?)")
						if bad.Error == nil || !strings.Contains(bad.Error.Error(), "missing SQL bind argument 1") || base.Error != nil {
							t.Fatalf("Exec error=%v base=%v", bad.Error, base.Error)
						}
						if err := kingbase.Exec(base, "INSERT INTO "+table+" (id) VALUES (?)", 42).Error; err != nil {
							t.Fatal(err)
						}
						var n int
						query := kingbase.Raw(base, "SELECT id FROM "+table+" WHERE id = ?")
						if err := scanRawRow(t, query, &n); err == nil || !strings.Contains(err.Error(), "missing SQL bind argument 1") {
							t.Fatalf("transaction bind: %v", err)
						}
						var ids []int
						if err := kingbase.Raw(base, "SELECT id FROM "+table).Scan(&ids).Error; err != nil || len(ids) != 1 || ids[0] != 42 {
							t.Fatalf("transaction data=%v error=%v", ids, err)
						}
						t.Logf("same transaction still usable, visible rows=%v", ids)
					})
				})
				t.Run("context", func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					cancel()
					var n int
					if err := kingbase.Raw(root.WithContext(ctx).Table("items"), "SELECT ?", 42).Row().Scan(&n); !errors.Is(err, context.Canceled) {
						t.Fatalf("context lost: %v", err)
					}
					if err := kingbase.Raw(root, "SELECT ?", 42).Row().Scan(&n); err != nil || n != 42 {
						t.Fatalf("recovery: %d %v", n, err)
					}
				})
			})
		}
	})
}
