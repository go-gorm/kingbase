// 本文件包含字面量和注释的词法绑定、多语句结果及过程 OUT 参数测试。
package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"kingbase.com/gokb"
)

type sqlProbeSet struct {
	Columns []string
	Rows    [][]string
}

// readSQLProbeSets 读取所有结果集的列名和数据并关闭 Rows。
func readSQLProbeSets(rows *sql.Rows, err error) (sets []sqlProbeSet, failure error) {
	if err != nil {
		return nil, err
	}
	defer func() { failure = errors.Join(failure, rows.Close()) }()
	for {
		cols, err := rows.Columns()
		if err != nil {
			return sets, err
		}
		set := sqlProbeSet{Columns: cols, Rows: [][]string{}}
		for rows.Next() {
			values := make([]interface{}, len(cols))
			dest := make([]interface{}, len(cols))
			for i := range values {
				dest[i] = &values[i]
			}
			if err := rows.Scan(dest...); err != nil {
				return sets, err
			}
			var row []string
			for _, v := range values {
				switch v := v.(type) {
				case nil:
					row = append(row, "<NULL>")
				case []byte:
					row = append(row, string(v))
				default:
					row = append(row, fmt.Sprint(v))
				}
			}
			set.Rows = append(set.Rows, row)
		}
		sets = append(sets, set)
		if err := rows.Err(); err != nil {
			return sets, err
		}
		if !rows.NextResultSet() {
			return sets, rows.Err()
		}
	}
}

// withSQLProbe 创建独立 schema 夹具并在结束时回滚清理。
func withSQLProbe(t *testing.T, db *gorm.DB, body func(*gorm.DB, string)) {
	t.Helper()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	ns := fmt.Sprintf("gorm_sql_fix_%d", time.Now().UnixNano())
	defer func() {
		if err := tx.Rollback().Error; err != nil {
			t.Error(err)
		}
		var count int
		if err := db.Raw("SELECT count(*) FROM pg_catalog.pg_namespace WHERE nspname=?", ns).Row().Scan(&count); err != nil || count != 0 {
			t.Errorf("schema cleanup count=%d err=%v", count, err)
		}
	}()
	if err := tx.Exec("CREATE SCHEMA ?", clause.Table{Name: ns}).Error; err != nil {
		t.Fatal(err)
	}
	body(tx, ns)
}

// sqlProbeName 按当前方言引用带 schema 的测试对象名。
func sqlProbeName(db *gorm.DB, name string) string {
	stmt := &gorm.Statement{DB: db}
	stmt.WriteQuoted(clause.Table{Name: name})
	return stmt.SQL.String()
}

// TestSQLLexicalExecution 检查实库中含字面量和注释的 SQL 参数执行。
func TestSQLLexicalExecution(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				session := db.Session(&gorm.Session{PrepareStmt: prepared})
				if prepared {
					defer session.ConnPool.(*gorm.PreparedStmtDB).Close()
				}
				for _, tc := range []struct {
					name, query string
					want        string
				}{
					{"positional-literal", "SELECT '?' AS literal, ? AS answer", "?"},
					{"named-literal", "SELECT '? :fake @fake $9' AS literal, @answer AS answer", "? :fake @fake $9"},
					{"q-literal", "SELECT q'[it's :fake ?]' AS literal, ? AS answer", "it's :fake ?"},
					{"escape-literal", `SELECT E'it\'s :fake ?' AS literal, ? AS answer`, "it's :fake ?"},
					{"dollar-literal", "SELECT $tag$it's :fake ?$tag$ AS literal, ? AS answer", "it's :fake ?"},
				} {
					t.Run(tc.name, func(t *testing.T) {
						query := tc.query
						args := []interface{}{42}
						if tc.name == "named-literal" {
							args = []interface{}{sql.Named("answer", 42)}
						}
						if tc.name == "q-literal" && mode.mode == kingbase.ModeMySQL {
							t.Skip("Oracle q literal")
						}
						var text string
						var answer int
						if err := kingbase.Raw(session, query, args...).Row().Scan(&text, &answer); err != nil || text != tc.want || answer != 42 {
							t.Fatalf("literal=%q answer=%d err=%v", text, answer, err)
						}
					})
				}
				for _, tc := range []struct{ name, query string }{
					{"line-comment", "SELECT ? AS answer -- :fake $9 ?\n"},
					{"block-comment", "SELECT ? AS answer /* :fake /* ? */ */"},
					{"quoted-alias", "SELECT ? AS \"label:fake\""},
					{"quoted-alias-apostrophe", "SELECT ? AS \"label'fake\""},
				} {
					t.Run(tc.name, func(t *testing.T) {
						for _, want := range []int{42, 49} {
							rows, err := session.Raw(tc.query, want).Rows()
							if err != nil {
								t.Fatal(err)
							}
							cols, _ := rows.Columns()
							if !rows.Next() {
								_ = rows.Close()
								t.Fatal("no row")
							}
							var n int
							err = rows.Scan(&n)
							err = errors.Join(err, rows.Close())
							if err != nil || n != want {
								t.Fatalf("value=%d want=%d err=%v", n, want, err)
							}
							if tc.name == "quoted-alias" && !reflect.DeepEqual(cols, []string{"label:fake"}) {
								t.Fatal(cols)
							}
							if tc.name == "quoted-alias-apostrophe" && !reflect.DeepEqual(cols, []string{"label'fake"}) {
								t.Fatal(cols)
							}
						}
					})
				}
				if mode.mode == kingbase.ModeMySQL {
					t.Run("hash-comment", func(t *testing.T) {
						var n int
						if err := kingbase.Raw(session, "SELECT ? AS answer # :fake $9 ?\n", 42).Row().Scan(&n); err != nil || n != 42 {
							t.Fatalf("value=%d err=%v", n, err)
						}
					})
				}
				t.Run("row-and-rows-bind-errors", func(t *testing.T) {
					var n int
					if err := kingbase.Raw(session, "SELECT :missing", sql.Named("other", 42)).Row().Scan(&n); err == nil {
						t.Fatal("missing bind accepted")
					}
					if _, err := kingbase.Raw(session, "SELECT :missing", sql.Named("other", 42)).Rows(); err == nil {
						t.Fatal("Rows lost missing bind")
					}
				})
				t.Run("slice-and-subquery", func(t *testing.T) {
					var found bool
					if err := kingbase.Raw(session, "SELECT ? IN (@ids)", 11, sql.Named("ids", []int{11, 22})).Row().Scan(&found); err != nil || !found {
						t.Fatalf("IN=%t err=%v", found, err)
					}
					var n int
					sub := kingbase.Raw(session, "SELECT ?", 22)
					if err := kingbase.Raw(session, "SELECT ? + (?)", 11, sub).Row().Scan(&n); err != nil || n != 33 {
						t.Fatalf("subquery=%d err=%v", n, err)
					}
				})
			})
		}
		withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
			table := ns + ".probe:table"
			quoted := sqlProbeName(tx, table)
			column := "\"value:col\""
			if mode.mode == kingbase.ModeMySQL {
				column = "`value:col`"
			}
			if err := tx.Exec("CREATE TABLE " + quoted + " (" + column + " integer)").Error; err != nil {
				t.Fatal(err)
			}
			if err := kingbase.Exec(tx, "INSERT INTO "+quoted+" ("+column+") VALUES (?) -- :fake ?\n", 42).Error; err != nil {
				t.Fatal(err)
			}
			var n int
			if err := kingbase.Raw(tx, "SELECT "+column+" FROM "+quoted+" WHERE "+column+" = ?", 42).Row().Scan(&n); err != nil || n != 42 {
				t.Fatalf("quoted table/column result=%d err=%v", n, err)
			}
			if err := kingbase.Exec(tx, "INSERT INTO "+quoted+" ("+column+") VALUES (?)", sql.Named("unused", 1)).Error; err == nil {
				t.Fatal("missing bind accepted")
			}
			if err := tx.Table(table).Count(new(int64)).Error; err != nil {
				t.Fatal(err)
			}
		})
	})
}

// TestSQLBatchResultSets 检查多语句执行返回的结果集及错误。
func TestSQLBatchResultSets(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				session := db.Session(&gorm.Session{PrepareStmt: prepared})
				if prepared {
					defer session.ConnPool.(*gorm.PreparedStmtDB).Close()
				}
				for _, tc := range []struct {
					name, query string
					want        []sqlProbeSet
				}{
					{"first-empty", "SELECT 11 AS id WHERE 1=0; SELECT 22 AS code", []sqlProbeSet{{[]string{"id"}, [][]string{}}, {[]string{"code"}, [][]string{{"22"}}}}},
					{"middle-empty", "SELECT 11 AS id;SELECT 12 AS missing WHERE 1=0; SELECT 22 AS code", []sqlProbeSet{{[]string{"id"}, [][]string{{"11"}}}, {[]string{"missing"}, [][]string{}}, {[]string{"code"}, [][]string{{"22"}}}}},
					{"all-empty", "SELECT 11 AS id WHERE 1=0; SELECT 22 AS code WHERE 1=0", []sqlProbeSet{{[]string{"id"}, [][]string{}}, {[]string{"code"}, [][]string{}}}},
					{"literal-semicolon", "SELECT ';' AS text; /* ; */ SELECT 22 AS code", []sqlProbeSet{{[]string{"text"}, [][]string{{";"}}}, {[]string{"code"}, [][]string{{"22"}}}}},
				} {
					t.Run(tc.name, func(t *testing.T) {
						got, err := readSQLProbeSets(session.Raw(tc.query).Rows())
						if err != nil || !reflect.DeepEqual(got, tc.want) {
							t.Fatalf("sets=%+v want=%+v err=%v", got, tc.want, err)
						}
					})
				}
				t.Run("late-error-on-close", func(t *testing.T) {
					rows, err := session.Raw("SELECT 11 AS id; SELECT * FROM gorm_sql_fix_missing_relation").Rows()
					if err != nil {
						t.Fatal(err)
					}
					if !rows.Next() {
						t.Fatal("first row missing")
					}
					err = rows.Close()
					var server *gokb.Error
					if !errors.As(err, &server) || string(server.Code) != "42P01" {
						t.Fatalf("close error=%v", err)
					}
					var n int
					if err := session.Raw("SELECT 99").Row().Scan(&n); err != nil || n != 99 {
						t.Fatalf("recovery=%d err=%v", n, err)
					}
				})
				t.Run("fixed-connection", func(t *testing.T) {
					sets, err := readSQLProbeSets(session.Raw("SELECT pg_backend_pid() AS pid; SELECT pg_backend_pid() AS pid").Rows())
					if err != nil || len(sets) != 2 || sets[0].Rows[0][0] != sets[1].Rows[0][0] {
						t.Fatalf("pid sets=%v err=%v", sets, err)
					}
				})
				t.Run("first-set-scan", func(t *testing.T) {
					var got []struct{ ID int }
					if err := session.Raw("SELECT 11 AS id; SELECT 22 AS id").Scan(&got).Error; err != nil || len(got) != 1 || got[0].ID != 11 {
						t.Fatalf("Scan=%v err=%v", got, err)
					}
				})
				t.Run("canceled", func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					cancel()
					_, err := session.WithContext(ctx).Raw("SELECT 11 AS id;SELECT 22 AS id").Rows()
					if !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
				})
			})
		}
		withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
			if err := tx.SavePoint("batch_failure").Error; err != nil {
				t.Fatal(err)
			}
			_, err := readSQLProbeSets(tx.Raw("SELECT 11 AS id;SELECT * FROM gorm_sql_fix_missing_relation").Rows())
			var server *gokb.Error
			if !errors.As(err, &server) || string(server.Code) != "42P01" {
				t.Fatal(err)
			}
			if err := tx.RollbackTo("batch_failure").Error; err != nil {
				t.Fatal(err)
			}
			var n int
			if err := tx.Raw("SELECT 99").Row().Scan(&n); err != nil || n != 99 {
				t.Fatalf("outer transaction recovery=%d err=%v", n, err)
			}
		})
	})
}

// TestSQLBatchFragments checks that KES sees the original invalid batch before
// the adapter exposes a row or executes either surrounding query.
func TestSQLBatchFragments(t *testing.T) {
	const batch = "SELECT 1; 123; SELECT 2"
	checkSyntax := func(t *testing.T, err error, position string) {
		t.Helper()
		var server *gokb.Error
		if !errors.As(err, &server) || string(server.Code) != "42601" || server.Position != position {
			t.Fatalf("want KES 42601 at position %s, got %+v", position, err)
		}
		t.Logf("KES %s at position %s: %s", server.Code, server.Position, server.Message)
	}
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		t.Run("mixed-dml", func(t *testing.T) {
			tx := db.Begin()
			if tx.Error != nil {
				t.Fatal(tx.Error)
			}
			defer tx.Rollback()
			if err := tx.Exec("CREATE TEMP TABLE kb_batch_dml (n integer)").Error; err != nil {
				t.Fatal(err)
			}
			_, err := readSQLProbeSets(kingbase.Raw(tx, "SELECT 1; INSERT INTO kb_batch_dml VALUES (7); SELECT 2").Rows())
			if err != nil {
				t.Fatal(err)
			}
			var count int
			if err := tx.Raw("SELECT count(*) FROM kb_batch_dml WHERE n=7").Row().Scan(&count); err != nil || count != 1 {
				t.Fatalf("inserted rows=%d err=%v", count, err)
			}
		})
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				session := db.Session(&gorm.Session{PrepareStmt: prepared})
				if prepared {
					defer session.ConnPool.(*gorm.PreparedStmtDB).Close()
				}
				for _, tc := range []struct{ name, query, position string }{
					{"standalone", "123", "1"},
					{"number", batch, "11"},
					{"literal", "SELECT 1; 'abc'; SELECT 2", "11"},
					{"leading", "123; SELECT 1; SELECT 2", "1"},
					{"trailing", "SELECT 1; SELECT 2; 123", "21"},
					{"comment-gap", "SELECT 1; /* ; */ 123 /* ; */; SELECT 2", "19"},
					{"non-sql-space", "SELECT 1; \u00a0; SELECT 2", "11"},
				} {
					t.Run(tc.name, func(t *testing.T) {
						sets, err := readSQLProbeSets(kingbase.Raw(session, tc.query).Rows())
						if len(sets) != 0 {
							t.Fatalf("invalid batch exposed results: %+v, err=%v", sets, err)
						}
						checkSyntax(t, err, tc.position)
					})
				}
				t.Run("early-close", func(t *testing.T) {
					rows, err := session.Raw(batch).Rows()
					if err == nil {
						err = rows.Close()
					}
					checkSyntax(t, err, "11")
				})
				t.Run("row", func(t *testing.T) {
					var n int
					checkSyntax(t, kingbase.Raw(session, batch).Row().Scan(&n), "11")
				})
				t.Run("scan", func(t *testing.T) {
					var n int
					checkSyntax(t, session.Raw(batch).Scan(&n).Error, "11")
				})
				t.Run("empty-and-comments", func(t *testing.T) {
					got, err := readSQLProbeSets(kingbase.Raw(session, ";; SELECT ';' AS a;; /* ; */ -- ;\n; SELECT 2 AS b; /* end */").Rows())
					want := []sqlProbeSet{{[]string{"a"}, [][]string{{";"}}}, {[]string{"b"}, [][]string{{"2"}}}}
					if err != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("sets=%+v err=%v", got, err)
					}
				})
				t.Run("no-partial-execution", func(t *testing.T) {
					tx := session.Begin()
					if tx.Error != nil {
						t.Fatal(tx.Error)
					}
					defer tx.Rollback()
					if err := tx.Exec("CREATE TEMP SEQUENCE kb_batch_probe").Error; err != nil {
						t.Fatal(err)
					}
					if err := tx.SavePoint("before_batch").Error; err != nil {
						t.Fatal(err)
					}
					// Sequence increments survive rollback to a savepoint.
					const next = "SELECT nextval('kb_batch_probe')"
					_, batchErr := readSQLProbeSets(kingbase.Raw(tx, next+"; 123; "+next).Rows())
					if err := tx.RollbackTo("before_batch").Error; err != nil {
						t.Fatal(err)
					}
					var n int
					if err := tx.Raw(next).Row().Scan(&n); err != nil || n != 1 {
						t.Fatalf("next value=%d, want 1, err=%v, batch error=%v", n, err, batchErr)
					}
					checkSyntax(t, batchErr, fmt.Sprint(len(next)+3))
				})
				t.Run("parenthesized", func(t *testing.T) {
					got, err := readSQLProbeSets(kingbase.Raw(session, "SELECT 1 AS n; (SELECT 7 AS n); SELECT 2 AS n").Rows())
					want := []sqlProbeSet{{[]string{"n"}, [][]string{{"1"}}}, {[]string{"n"}, [][]string{{"7"}}}, {[]string{"n"}, [][]string{{"2"}}}}
					if err != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("sets=%+v err=%v", got, err)
					}
				})
			})
		}
	})
}

// TestSQLProcedureResultsAndOUT 检查存储过程 OUT 参数及多个结果集。
func TestSQLProcedureResultsAndOUT(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
			counter := sqlProbeName(tx, ns+".counter")
			proc := sqlProbeName(tx, ns+".combined")
			empty := sqlProbeName(tx, ns+".empty_first")
			if err := tx.Exec("CREATE TABLE " + counter + " (calls integer)").Error; err != nil {
				t.Fatal(err)
			}
			if err := tx.Exec("INSERT INTO " + counter + " VALUES (0)").Error; err != nil {
				t.Fatal(err)
			}
			ddl := "CREATE PROCEDURE " + proc + " (IN p integer, OUT n integer, OUT s varchar(64)) BEGIN UPDATE " + counter + " SET calls=calls+1; SELECT p AS id, 'first' AS label; SELECT p+1 AS code, 'second' AS info; SET n=p+7; SET s='金仓OUT'; END;"
			emptyDDL := "CREATE PROCEDURE " + empty + " () BEGIN SELECT 11 AS id, 'first' AS label WHERE 1=0;SELECT 22 AS code, 'second' AS info; END;"
			if mode.mode == kingbase.ModeOracle {
				ddl = "CREATE PROCEDURE " + proc + " (p IN integer,n OUT integer,s OUT varchar) AS c1 refcursor;c2 refcursor;BEGIN UPDATE " + counter + " SET calls=calls+1;n:=p+7;s:='金仓OUT';OPEN c1 FOR SELECT p AS id,'first' AS label;DBMS_SQL.RETURN_RESULT(c1);OPEN c2 FOR SELECT p+1 AS code,'second' AS info;DBMS_SQL.RETURN_RESULT(c2);END;"
				emptyDDL = "CREATE PROCEDURE " + empty + " () AS c1 refcursor;c2 refcursor;BEGIN OPEN c1 FOR SELECT 11 AS id,'first' AS label WHERE 1=0;DBMS_SQL.RETURN_RESULT(c1);OPEN c2 FOR SELECT 22 AS code,'second' AS info;DBMS_SQL.RETURN_RESULT(c2);END;"
			}
			one := sqlProbeName(tx, ns+".one_result")
			oneDDL := "CREATE PROCEDURE " + one + " () BEGIN SELECT 42 AS answer;END;"
			if mode.mode == kingbase.ModeOracle {
				oneDDL = "CREATE PROCEDURE " + one + " () AS c refcursor;BEGIN OPEN c FOR SELECT 42 AS answer;DBMS_SQL.RETURN_RESULT(c);END;"
			}
			for _, q := range []string{ddl, emptyDDL, oneDDL} {
				if err := tx.Exec(q).Error; err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			for _, prepared := range []bool{false, true} {
				t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
					session := tx.Session(&gorm.Session{PrepareStmt: prepared})
					for _, input := range []int{35, 7, 0} {
						var number int32 = -1
						text := "unchanged"
						q := "CALL " + proc + "(?, ?, ?)"
						args := []interface{}{input, sql.Out{Dest: &number}, sql.Out{Dest: &text}}
						if mode.mode == kingbase.ModeOracle {
							q = "CALL " + proc + "(:input,:number,:text)"
							args = []interface{}{sql.Named("text", sql.Out{Dest: &text}), sql.Named("input", input), sql.Named("number", sql.Out{Dest: &number})}
						}
						sets, err := readSQLProbeSets(session.Raw(q, args...).Rows())
						calls++
						want := []sqlProbeSet{{[]string{"id", "label"}, [][]string{{fmt.Sprint(input), "first"}}}, {[]string{"code", "info"}, [][]string{{fmt.Sprint(input + 1), "second"}}}}
						if err != nil || !reflect.DeepEqual(sets, want) || number != int32(input+7) || text != "金仓OUT" {
							t.Fatalf("sets=%v n=%d text=%s err=%v", sets, number, text, err)
						}
					}
					sets, err := readSQLProbeSets(session.Raw("CALL " + empty + "()").Rows())
					want := []sqlProbeSet{{[]string{"id", "label"}, [][]string{}}, {[]string{"code", "info"}, [][]string{{"22", "second"}}}}
					if err != nil || !reflect.DeepEqual(sets, want) {
						t.Fatalf("empty first=%v err=%v", sets, err)
					}
				})
			}
			t.Run("last-result-auto-close", func(t *testing.T) {
				rows, err := tx.Raw("CALL " + one + "()").Rows()
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				if !rows.Next() {
					t.Fatal("no result")
				}
				var n int
				if err := rows.Scan(&n); err != nil || n != 42 {
					t.Fatalf("result=%d err=%v", n, err)
				}
				if rows.Next() || rows.Err() != nil {
					t.Fatalf("end of rows: %v", rows.Err())
				}
				if _, err := rows.Columns(); err == nil {
					t.Fatal("result stream did not auto-close after final EOF")
				}
			})
			var actual int
			if err := tx.Raw("SELECT calls FROM " + counter).Row().Scan(&actual); err != nil || actual != calls {
				t.Fatalf("procedure called %d times, expected %d; err=%v", actual, calls, err)
			}
			t.Run("row-scan-drains-outputs", func(t *testing.T) {
				var number int32
				var text, label string
				var id int
				err := tx.Raw("CALL "+proc+"(?,?,?)", 35, sql.Out{Dest: &number}, sql.Out{Dest: &text}).Row().Scan(&id, &label)
				calls++
				if err != nil || id != 35 || label != "first" || number != 42 || text != "金仓OUT" {
					t.Fatalf("Row=%d/%s OUT=%d/%s err=%v", id, label, number, text, err)
				}
			})
			if err := tx.Raw("SELECT calls FROM " + counter).Row().Scan(&actual); err != nil || actual != calls {
				t.Fatalf("procedure retry detected: calls=%d want=%d err=%v", actual, calls, err)
			}
			var n int
			if err := tx.Raw("SELECT 99").Row().Scan(&n); err != nil || n != 99 {
				t.Fatalf("connection recovery=%d err=%v", n, err)
			}
		})
	})
}
