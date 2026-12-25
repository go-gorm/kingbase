// 本文件包含字面量和注释的词法绑定、多语句结果及过程 OUT 参数测试。
package kingbase

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// TestSQLLexicalRawBuilding 检查 Raw SQL 字面量、注释及参数的词法处理。
func TestSQLLexicalRawBuilding(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			db, d := openDryRun(t, mode)
			for _, tc := range []struct {
				name, query string
				args        []interface{}
				wantVars    []interface{}
			}{
				{"positional", "SELECT '?' AS literal, ? AS answer", []interface{}{42}, []interface{}{42}},
				{"named", "SELECT '? :fake @fake $9' AS literal, @answer AS answer", []interface{}{sql.Named("answer", 42)}, []interface{}{42}},
				{"comments", "SELECT /* ? :fake */ ? AS answer -- ? :fake\n", []interface{}{42}, []interface{}{42}},
				{"identifiers", "SELECT ? AS \"label? :fake\"", []interface{}{42}, []interface{}{42}},
				{"q-literal", "SELECT q'[it's ? :fake]', :value", []interface{}{sql.Named("value", 42)}, []interface{}{42}},
				{"dollar-literal", "SELECT $tag$? :fake$tag$, :value", []interface{}{sql.Named("value", 42)}, []interface{}{42}},
				{"name-case", "SELECT :Name, :name", []interface{}{sql.Named("name", 22), sql.Named("Name", 11)}, []interface{}{11, 22}},
				{"slice", "SELECT * FROM items WHERE id IN (@ids)", []interface{}{sql.Named("ids", []int{11, 22})}, []interface{}{11, 22}},
				{"empty-slice", "SELECT * FROM items WHERE id IN (@ids)", []interface{}{sql.Named("ids", []int{})}, []interface{}{nil}},
				{"native-ordinal", "SELECT $2,$1", []interface{}{11, 22}, []interface{}{22, 11}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					got := Raw(db, tc.query, tc.args...)
					if got.Error != nil || !reflect.DeepEqual(got.Statement.Vars, tc.wantVars) {
						t.Fatalf("SQL=%s vars=%#v err=%v", got.Statement.SQL.String(), got.Statement.Vars, got.Error)
					}
					if tc.name == "positional" && !strings.Contains(got.Statement.SQL.String(), "'?' AS literal") {
						t.Fatal(got.Statement.SQL.String())
					}
					if tc.name == "slice" && strings.Contains(got.Statement.SQL.String(), "((") {
						t.Fatal("nested IN parentheses")
					}
				})
			}
			t.Run("subquery-literal", func(t *testing.T) {
				sub := Raw(db, "SELECT '?' AS literal")
				result := Raw(db, "SELECT (?), ? AS answer", sub, 42)
				if result.Error != nil || !strings.Contains(result.Statement.SQL.String(), "SELECT '?' AS literal") || !reflect.DeepEqual(result.Statement.Vars, []interface{}{42}) {
					t.Fatalf("SQL=%s vars=%v err=%v", result.Statement.SQL.String(), result.Statement.Vars, result.Error)
				}
			})

			t.Run("missing", func(t *testing.T) {
				if Raw(db, "SELECT :missing", sql.Named("other", 42)).Error == nil {
					t.Fatal("missing parameter accepted")
				}
			})
			t.Run("unused", func(t *testing.T) {
				if Raw(db, "SELECT 1", 42).Error == nil {
					t.Fatal("unused argument accepted")
				}
			})
			t.Run("invalid-ordinal", func(t *testing.T) {
				if Raw(db, "SELECT $0", 42).Error == nil {
					t.Fatal("invalid ordinal accepted")
				}
			})
			t.Run("explain", func(t *testing.T) {
				q := Raw(db, "SELECT '?' AS literal, ? AS answer", 42)
				if got := d.Explain(q.Statement.SQL.String(), q.Statement.Vars...); got != "SELECT '?' AS literal, 42 AS answer" {
					t.Fatal(got)
				}
			})
		})
	}
}

// TestSQLTransportProtection 检查传给驱动的 SQL 和参数保护。
func TestSQLTransportProtection(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			marker := "?"
			if mode == ModeOracle {
				marker = ":p1"
			}
			for _, tc := range []struct {
				name, query string
				contains    string
			}{
				{"line", "SELECT " + marker + " -- :fake '?'\n", "SELECT $1"},
				{"block", "SELECT " + marker + " /* :fake /* ? */ */", "SELECT $1"},
				{"alias", "SELECT " + marker + " AS \"label:fake\"", `U&"label\003Afake"`},
				{"q-literal", "SELECT q'[it's :fake]', " + marker, "'it''s :fake'"},
				{"escape-literal", `SELECT E'it\'s :fake ?', ` + marker, "E'it''s :fake ?'"},
				{"dollar-literal", "SELECT $$:fake$$, " + marker, "':fake'"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					q, args, e := executionSQL(tc.query, []interface{}{42}, mode)
					if e != nil || !reflect.DeepEqual(args, []interface{}{42}) || !strings.Contains(q, tc.contains) {
						t.Fatalf("SQL=%s args=%v err=%v", q, args, e)
					}
					if (tc.name == "line" || tc.name == "block") && strings.Contains(q, ":fake") {
						t.Fatal("SDK still sees fake bind")
					}
				})
			}
			t.Run("alias-after-comment", func(t *testing.T) {
				q, e := sdkSafeSQL(`SELECT $1 AS /* ordinary */ "label:fake"`, mode)
				if e != nil || !strings.Contains(q, `U&"label\003Afake"`) {
					t.Fatalf("SQL=%s err=%v", q, e)
				}
			})

			t.Run("hints", func(t *testing.T) {
				query := "SELECT /*+ no_index(t) */ $1"
				q, e := sdkSafeSQL(query, mode)
				if e != nil || q != query {
					t.Fatalf("hint=%s e=%v", q, e)
				}
				if _, e = sdkSafeSQL("SELECT /*+ :fake */ $1", mode); !errors.Is(e, ErrSQLCompatibility) {
					t.Fatalf("unsafe hint error=%v", e)
				}
			})
			t.Run("malformed", func(t *testing.T) {
				for _, query := range []string{"SELECT $1 AS \"", "SELECT $1 /* /* nested */", "SELECT q'[invalid'", `SELECT $1 AS "label:fake""`, "SELECT U&\"label:fake\", $1"} {
					if _, e := sdkSafeSQL(query, mode); !errors.Is(e, ErrSQLCompatibility) {
						t.Fatalf("unsafe SQL accepted: %s; err=%v", query, e)
					}
				}
			})
		})
	}
}

// TestSQLBatchRecognition 检查多语句与过程体的识别。
func TestSQLBatchRecognition(t *testing.T) {
	for _, q := range []string{"SELECT ';' AS a; SELECT 2", "SELECT 1 /* ; */; SELECT 2 -- ;\n", "SELECT $$;$$; SELECT 2"} {
		if got, direct := classifySQLBatch(q, ModeOracle); len(got) != 2 || direct {
			t.Fatalf("parts=%v direct=%t SQL=%s", got, direct, q)
		}
	}
	for _, q := range []string{"SELECT 1", "SELECT 1; UPDATE items SET n=2", "SELECT 1; 123; UPDATE items SET n=2", "CREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END", "BEGIN; SELECT 1; COMMIT"} {
		if got, direct := classifySQLBatch(q, ModeOracle); got != nil || direct {
			t.Fatalf("unexpected batch handling: %s => %v direct=%t", q, got, direct)
		}
	}
}

// TestSQLBatchFragments checks both the decision to split and the exact SQL retained.
func TestSQLBatchFragments(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			for _, tc := range []struct {
				name, query string
				want        []string
			}{
				{"number", "SELECT 1; 123; SELECT 2", nil},
				{"leading", "123; SELECT 1; SELECT 2", nil},
				{"trailing", "SELECT 1; SELECT 2; 123", nil},
				{"literal", "SELECT 1; 'x;y'; SELECT 2", nil},
				{"quoted-identifier", `SELECT 1; "x;y"; SELECT 2`, nil},
				{"punctuation", "SELECT 1; +; SELECT 2", nil},
				{"parenthesis-only", "SELECT 1; (; SELECT 2", nil},
				{"comment-gap", "SELECT 1; /* ; */ 123 /* ; */; SELECT 2", nil},
				{"unknown-prefix", "SELECT 1; 123 SELECT 2", nil},
				{"non-sql-space", "SELECT 1; \u00a0; SELECT 2", nil},
				{"vertical-tab", "SELECT 1; \v; SELECT 2", nil},
				{"unclosed", "SELECT 1; SELECT 2; /* unfinished", nil},
				{"block-hint", "SELECT 1; /*+ INDEX(t) */; SELECT 2", nil},
				{"line-hint", "SELECT 1; --+ INDEX(t)\n; SELECT 2", nil},
				{"executable", "SELECT 1; /*! SELECT 7 */; SELECT 2", nil},
				{"mixed-dml", "SELECT 1; UPDATE t SET n=2; SELECT 2", nil},
				{"empty-and-comments", "; ; SELECT 1;; \f /* ; */ -- ;\n; SELECT 2; /* end */", []string{"SELECT 1", "SELECT 2"}},
				{"embedded", "/* ; */ SELECT ';'; SELECT /*+ INDEX(t) */ 2", []string{"/* ; */ SELECT ';'", "SELECT /*+ INDEX(t) */ 2"}},
				{"leading-hint", "/*+ hint */ SELECT 1; SHOW database_mode", []string{"/*+ hint */ SELECT 1", "SHOW database_mode"}},
				{"values", "VALUES (1); /* ; */ VALUES (2)", []string{"VALUES (1)", "/* ; */ VALUES (2)"}},
				{"parenthesized", "SELECT 1; (SELECT 7); SELECT 2", []string{"SELECT 1", "(SELECT 7)", "SELECT 2"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if got := sqlQueryBatch(tc.query, mode); !reflect.DeepEqual(got, tc.want) {
						t.Fatalf("SQL %q: got %q, want %q", tc.query, got, tc.want)
					}
				})
			}
			t.Run("hash-comment", func(t *testing.T) {
				var want []string
				if mode == ModeMySQL {
					want = []string{"SELECT 1", "SELECT 2"}
				}
				if got := sqlQueryBatch("SELECT 1; # ;\n; SELECT 2", mode); !reflect.DeepEqual(got, want) {
					t.Fatalf("got %q, want %q", got, want)
				}
			})
		})
	}
}

// TestSQLExecutorRestoresPoolOnBindError 检查绑定失败后恢复执行连接池。
func TestSQLExecutorRestoresPoolOnBindError(t *testing.T) {
	pool := &capturePool{}
	db, err := gorm.Open(New(Config{Mode: ModeOracle, Conn: pool}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	result := db.Exec("CALL p(:missing)", sql.Named("other", 42))
	if result.Error == nil || len(pool.calls) != 0 || result.Statement.ConnPool != pool || db.ConnPool != pool {
		t.Fatalf("err=%v calls=%v pool=%T", result.Error, pool.calls, result.Statement.ConnPool)
	}
}

// TestSQLRawRowBindError 检查 Raw Row 路径返回绑定错误。
func TestSQLRawRowBindError(t *testing.T) {
	pool := &capturePool{}
	db, e := gorm.Open(New(Config{Mode: ModeOracle, Conn: pool}), &gorm.Config{DisableAutomaticPing: true})
	if e != nil {
		t.Fatal(e)
	}
	raw := Raw(db, "SELECT :missing", sql.Named("other", 42))
	if db.Error != nil {
		t.Fatal("building Raw polluted the parent DB")
	}
	row := raw.Row()
	if row == nil {
		t.Fatalf("nil Row; rawError=%v dest=%T", raw.Error, raw.Statement.Dest)
	}
	var n int
	if e := row.Scan(&n); e == nil {
		t.Fatal("bind error was lost")
	}
}
