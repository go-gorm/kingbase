// 本文件包含参数组合、过程 OUT 参数、多结果集和连接池的边界测试。
package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kingbase.com/gokb"
)

// Each test adds a previously unverified boundary; capacity failures remain
// ordinary failing tests, rather than accepting the observed wrong result.
func TestBindingCombinations(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				session := db.Session(&gorm.Session{PrepareStmt: prepared})
				if prepared {
					defer session.ConnPool.(*gorm.PreparedStmtDB).Close()
				}
				for _, tc := range []struct {
					name string
					arg  interface{}
				}{
					{"map", map[string]interface{}{"Answer": 42}},
					{"struct", struct{ Answer int }{42}},
				} {
					t.Run(tc.name, func(t *testing.T) {
						var literal string
						var a, b int
						if err := kingbase.Raw(session, "SELECT '@Answer ?' AS literal, @Answer, @Answer", tc.arg).
							Row().Scan(&literal, &a, &b); err != nil || literal != "@Answer ?" || a != 42 || b != 42 {
							t.Fatalf("literal=%q values=%d/%d err=%v", literal, a, b, err)
						}
					})
				}
				t.Run("ordinal-cast-null-bytes", func(t *testing.T) {
					var text string
					var n int
					var nullable sql.NullString
					var bytes []byte
					if err := kingbase.Raw(session, "SELECT $2::text, $1::integer, $3::text, $4::bytea", 42, "? :伪参数", nil, []byte{0, 1, 255}).
						Row().Scan(&text, &n, &nullable, &bytes); err != nil || text != "? :伪参数" || n != 42 || nullable.Valid || !reflect.DeepEqual(bytes, []byte{0, 1, 255}) {
						t.Fatalf("text=%q n=%d null=%v bytes=%v err=%v", text, n, nullable, bytes, err)
					}
				})
				t.Run("expr-where", func(t *testing.T) {
					var n int
					if err := session.Table("(SELECT 42 AS answer) AS probe").Select("answer").
						Where(kingbase.Expr("'?' = '?' AND answer = ? /* ? :fake */", 42)).Row().Scan(&n); err != nil || n != 42 {
						t.Fatalf("value=%d err=%v", n, err)
					}
				})
			})
		}
		t.Run("safe-write-and-rejection", func(t *testing.T) {
			withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
				table := sqlProbeName(tx, ns+".writes")
				if err := tx.Exec("CREATE TABLE " + table + " (id integer, note varchar(100))").Error; err != nil {
					t.Fatal(err)
				}
				for _, prepared := range []bool{false, true} {
					session := tx.Session(&gorm.Session{PrepareStmt: prepared})
					result := kingbase.Exec(session, "INSERT INTO "+table+" VALUES (?, '? :literal') /* ? :fake */", 42)
					if result.Error != nil || result.RowsAffected != 1 {
						t.Fatalf("write rows=%d err=%v", result.RowsAffected, result.Error)
					}
				}
				var count int
				if err := tx.Raw("SELECT count(*) FROM "+table+" WHERE note=?", "? :literal").Row().Scan(&count); err != nil || count != 2 {
					t.Fatalf("writes=%d err=%v", count, err)
				}
				for _, query := range []string{
					"INSERT /*+ :fake */ INTO " + table + " VALUES (?, 'bad')",
					"INSERT INTO " + table + " VALUES (?, 'bad') /* unclosed",
				} {
					if err := kingbase.Exec(tx, query, 99).Error; !errors.Is(err, kingbase.ErrSQLCompatibility) {
						t.Errorf("unsafe SQL error=%v", err)
					}
				}
				if err := tx.Raw("SELECT count(*) FROM " + table).Row().Scan(&count); err != nil || count != 2 {
					t.Fatalf("unsafe write executed: count=%d err=%v", count, err)
				}
			})
		})
	})
}

// nullableProcedureDDL 按兼容模式构建含可空 OUT 参数的测试过程。
func nullableProcedureDDL(mode kingbase.Mode, name string, results bool) string {
	if mode == kingbase.ModeOracle {
		vars, result := "", ""
		if results {
			vars = "c refcursor;"
			result = "OPEN c FOR SELECT p AS input_value,n AS out_number,s AS out_text; DBMS_SQL.RETURN_RESULT(c);"
		}
		return "CREATE PROCEDURE " + name + " (p IN bigint,n OUT bigint,s OUT varchar) AS " + vars +
			"BEGIN IF p IS NULL THEN n:=NULL; s:=NULL; ELSE n:=p+7;s:='金仓OUT';END IF;" + result + "END;"
	}
	result := ""
	if results {
		result = "SELECT p AS input_value,n AS out_number,s AS out_text;"
	}
	return "CREATE PROCEDURE " + name + " (IN p bigint,OUT n bigint,OUT s varchar(64)) BEGIN " +
		"IF p IS NULL THEN SET n=NULL; SET s=NULL; ELSE SET n=p+7; SET s='金仓OUT';END IF;" + result + "END;"
}

func sdkDiagnosticsEnabled() bool {
	return os.Getenv("KINGBASE_TEST_SDK_DIAGNOSTICS") == "yes"
}

func requireSDKDiagnostic(t *testing.T) {
	t.Helper()
	if !sdkDiagnosticsEnabled() {
		t.Skip("optional gokb diagnostic: set KINGBASE_TEST_SDK_DIAGNOSTICS=yes; see docs/testing.md")
	}
	t.Log("KINGBASE_TEST_SDK_DIAGNOSTICS=yes: testing gokb directly via database/sql, bypassing the GORM dialect")
}

// TestNullableProcedureOUT 检查可空 OUT 参数在有效值与 NULL 之间切换。
func TestNullableProcedureOUT(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
			plain, combined := sqlProbeName(tx, ns+".nullable"), sqlProbeName(tx, ns+".nullable_results")
			for _, def := range []struct {
				name    string
				results bool
			}{{plain, false}, {combined, true}} {
				if err := tx.Exec(nullableProcedureDDL(mode.mode, def.name, def.results)).Error; err != nil {
					t.Fatal(err)
				}
			}
			raw := tx.Statement.ConnPool.(*sql.Tx)
			for _, path := range []string{"gorm-exec", "sdk-exec", "gorm-rows"} {
				for _, prepared := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/prepared=%t", path, prepared), func(t *testing.T) {
						if path == "sdk-exec" {
							requireSDKDiagnostic(t)
						}
						number := sql.NullInt64{Int64: -999, Valid: true}
						text := sql.NullString{String: "sentinel", Valid: true}
						for _, input := range []interface{}{int64(35), nil, int64(7)} {
							var err error
							args := []interface{}{input, sql.Out{Dest: &number}, sql.Out{Dest: &text}}
							proc := plain
							if path == "gorm-rows" {
								proc = combined
							}
							query := "CALL " + proc + "(?,?,?)"
							if path == "sdk-exec" {
								query = "CALL " + proc + "($1,$2,$3)"
								if prepared {
									var stmt *sql.Stmt
									stmt, err = raw.PrepareContext(context.Background(), query)
									if err == nil {
										_, err = stmt.ExecContext(context.Background(), args...)
										err = errors.Join(err, stmt.Close())
									}
								} else {
									_, err = raw.ExecContext(context.Background(), query, args...)
								}
							} else {
								session := tx.Session(&gorm.Session{PrepareStmt: prepared})
								if path == "gorm-rows" {
									var sets []sqlProbeSet
									sets, err = readSQLProbeSets(session.Raw(query, args...).Rows())
									if err == nil && (len(sets) != 1 || len(sets[0].Rows) != 1) {
										err = fmt.Errorf("result sets=%v", sets)
									}
									if err == nil && input == nil {
										if !reflect.DeepEqual(sets[0].Rows, [][]string{{"<NULL>", "<NULL>", "<NULL>"}}) {
											err = fmt.Errorf("server did not return NULL: %v", sets)
										}
										t.Logf("server NULL values=%v; bound OUT number=%+v text=%+v", sets[0].Rows, number, text)
									}
								} else {
									err = session.Exec(query, args...).Error
								}
							}
							if err != nil {
								t.Fatal(err)
							}
							if input == nil {
								if number.Valid || text.Valid {
									t.Errorf("NULL OUT retained stale values: number=%+v text=%+v; want both Valid=false", number, text)
								}
							} else if !number.Valid || number.Int64 != input.(int64)+7 || !text.Valid || text.String != "金仓OUT" {
								t.Errorf("input=%v number=%+v text=%+v", input, number, text)
							}
						}
						var n int
						if err := tx.Raw("SELECT 99").Row().Scan(&n); err != nil || n != 99 {
							t.Fatalf("connection=%d err=%v", n, err)
						}
					})
				}
			}
		})
	})
}

// TestProcedureResultBoundaries 检查过程空结果集、提前关闭及扫描失败后的 OUT 回填。
func TestProcedureResultBoundaries(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
			empty := sqlProbeName(tx, ns+".all_empty")
			proc := sqlProbeName(tx, ns+".combined")
			emptyDDL := "CREATE PROCEDURE " + empty + " () BEGIN SELECT 11 AS first_col WHERE 1=0;SELECT 'unused' AS second_col WHERE 1=0;END;"
			if mode.mode == kingbase.ModeOracle {
				emptyDDL = "CREATE PROCEDURE " + empty + " () AS a refcursor;b refcursor;BEGIN OPEN a FOR SELECT 11 AS first_col WHERE 1=0;DBMS_SQL.RETURN_RESULT(a);OPEN b FOR SELECT 'unused' AS second_col WHERE 1=0;DBMS_SQL.RETURN_RESULT(b);END;"
			}
			for _, ddl := range []string{emptyDDL, nullableProcedureDDL(mode.mode, proc, true)} {
				if err := tx.Exec(ddl).Error; err != nil {
					t.Fatal(err)
				}
			}
			for _, prepared := range []bool{false, true} {
				t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
					session := tx.Session(&gorm.Session{PrepareStmt: prepared})
					t.Run("all-empty-metadata", func(t *testing.T) {
						sets, err := readSQLProbeSets(session.Raw("CALL " + empty + "()").Rows())
						want := []sqlProbeSet{{[]string{"first_col"}, [][]string{}}, {[]string{"second_col"}, [][]string{}}}
						if err != nil || !reflect.DeepEqual(sets, want) {
							t.Fatalf("sets=%v want=%v err=%v", sets, want, err)
						}
					})
					t.Run("skip-empty-first", func(t *testing.T) {
						rows, err := session.Raw("CALL " + empty + "()").Rows()
						if err != nil {
							t.Fatal(err)
						}
						defer rows.Close()
						if !rows.NextResultSet() {
							t.Fatalf("missing second set: %v", rows.Err())
						}
						cols, _ := rows.Columns()
						if !reflect.DeepEqual(cols, []string{"second_col"}) || rows.Next() || rows.Err() != nil {
							t.Fatalf("columns=%v err=%v", cols, rows.Err())
						}
					})
					t.Run("early-close-outputs", func(t *testing.T) {
						number, text := sql.NullInt64{}, sql.NullString{}
						rows, err := session.Raw("CALL "+proc+"(?,?,?)", int64(35), sql.Out{Dest: &number}, sql.Out{Dest: &text}).Rows()
						if err != nil {
							t.Fatal(err)
						}
						if err := rows.Close(); err != nil || !number.Valid || number.Int64 != 42 || !text.Valid || text.String != "金仓OUT" {
							t.Fatalf("number=%v text=%v close=%v", number, text, err)
						}
					})
					t.Run("scan-error-drains-outputs", func(t *testing.T) {
						number, text := sql.NullInt64{}, sql.NullString{}
						var incompatible time.Time
						var ignoredN sql.NullInt64
						var ignoredS sql.NullString
						err := session.Raw("CALL "+proc+"(?,?,?)", int64(35), sql.Out{Dest: &number}, sql.Out{Dest: &text}).Row().Scan(&incompatible, &ignoredN, &ignoredS)
						if err == nil || !strings.Contains(err.Error(), "Scan error") || !number.Valid || number.Int64 != 42 {
							t.Fatalf("scan=%v OUT=%v", err, number)
						}
					})
					t.Run("row-null-outputs", func(t *testing.T) {
						number := sql.NullInt64{Int64: 42, Valid: true}
						text := sql.NullString{String: "金仓OUT", Valid: true}
						var input, returnedNumber sql.NullInt64
						var returnedText sql.NullString
						err := session.Raw("CALL "+proc+"(?,?,?)", nil, sql.Out{Dest: &number}, sql.Out{Dest: &text}).
							Row().Scan(&input, &returnedNumber, &returnedText)
						if err != nil || input.Valid || returnedNumber.Valid || returnedText.Valid || number.Valid || text.Valid {
							t.Fatalf("Row=%v/%v/%v OUT=%v/%v err=%v", input, returnedNumber, returnedText, number, text, err)
						}
					})
					var n int
					if err := session.Raw("SELECT 99").Row().Scan(&n); err != nil || n != 99 {
						t.Fatalf("same transaction=%d err=%v", n, err)
					}
				})
			}
		})
	})
}

// TestSDKResultSetControl 检查配套 SDK 对预处理过程空结果集的切换行为。
func TestSDKResultSetControl(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
			proc := sqlProbeName(tx, ns+".empty_sets_control")
			ddl := "CREATE PROCEDURE " + proc + " () BEGIN SELECT 11 AS first_col WHERE 1=0; SELECT 22 AS second_col WHERE 1=0; END;"
			if mode.mode == kingbase.ModeOracle {
				ddl = "CREATE PROCEDURE " + proc + " () AS a refcursor;b refcursor;BEGIN OPEN a FOR SELECT 11 AS first_col WHERE 1=0;DBMS_SQL.RETURN_RESULT(a);OPEN b FOR SELECT 22 AS second_col WHERE 1=0;DBMS_SQL.RETURN_RESULT(b);END;"
			}
			if err := tx.Exec(ddl).Error; err != nil {
				t.Fatal(err)
			}
			raw := tx.Statement.ConnPool.(*sql.Tx)
			stmt, err := raw.PrepareContext(context.Background(), "CALL "+proc+"()")
			if err != nil {
				t.Fatal(err)
			}
			defer stmt.Close()
			t.Run("consume-empty-first", func(t *testing.T) {
				sets, err := readSQLProbeSets(stmt.QueryContext(context.Background()))
				if err != nil || len(sets) != 2 {
					t.Fatalf("sets=%v err=%v", sets, err)
				}
			})
			t.Run("jump-empty-first", func(t *testing.T) {
				requireSDKDiagnostic(t)
				rows, err := stmt.QueryContext(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				if !rows.NextResultSet() {
					t.Errorf("raw gokb lost second result set when jumping before Next: %v", rows.Err())
				}
			})
			var n int
			if err := tx.Raw("SELECT 99").Row().Scan(&n); err != nil || n != 99 {
				t.Fatalf("control connection=%d err=%v", n, err)
			}
		})
	})
}

// TestBatchResultMetadata 检查多语句各结果集的列元信息。
func TestBatchResultMetadata(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				session := db.Session(&gorm.Session{PrepareStmt: prepared})
				if prepared {
					defer session.ConnPool.(*gorm.PreparedStmtDB).Close()
				}
				t.Run("show-values", func(t *testing.T) {
					sets, err := readSQLProbeSets(session.Raw("SHOW database_mode;VALUES(42)").Rows())
					if err != nil || len(sets) != 2 || !reflect.DeepEqual(sets[0].Rows, [][]string{{string(mode.mode)}}) || !reflect.DeepEqual(sets[1].Rows, [][]string{{"42"}}) {
						t.Fatalf("sets=%v err=%v", sets, err)
					}
				})
				t.Run("skip-unread-rows", func(t *testing.T) {
					rows, err := session.Raw("SELECT 11 AS first_col UNION ALL SELECT 12; SELECT CAST(22 AS bigint) AS second_col").Rows()
					if err != nil {
						t.Fatal(err)
					}
					defer rows.Close()
					if !rows.NextResultSet() || !rows.Next() {
						t.Fatalf("second set missing: %v", rows.Err())
					}
					cols, _ := rows.Columns()
					types, err := rows.ColumnTypes()
					var n int64
					if e := rows.Scan(&n); e != nil || n != 22 || err != nil || len(types) != 1 || types[0].DatabaseTypeName() == "" || !reflect.DeepEqual(cols, []string{"second_col"}) {
						t.Fatalf("value=%d columns=%v types=%v err=%v/%v", n, cols, types, e, err)
					}
				})
				t.Run("eof-metadata-and-auto-close", func(t *testing.T) {
					rows, err := session.Raw("SELECT 11 AS first_col WHERE 1=0;SELECT 22 AS second_col").Rows()
					if err != nil {
						t.Fatal(err)
					}
					defer rows.Close()
					if rows.Next() {
						t.Fatal("first group is not empty")
					}
					cols, _ := rows.Columns()
					if !reflect.DeepEqual(cols, []string{"first_col"}) || !rows.NextResultSet() || !rows.Next() {
						t.Fatalf("boundary metadata=%v err=%v", cols, rows.Err())
					}
					if rows.Next() || rows.Err() != nil {
						t.Fatalf("last EOF=%v", rows.Err())
					}
					if _, err := rows.Columns(); err == nil {
						t.Fatal("Rows did not auto-close")
					}
				})
			})
		}
	})
}

// Committed fixtures are needed to observe the adapter-owned transaction from
// independent connections. Only the unique schema below is ever dropped.
func supplementalCommittedSchema(t *testing.T, db *gorm.DB) string {
	t.Helper()
	ns := fmt.Sprintf("gorm_supp_%d", time.Now().UnixNano())
	name := sqlProbeName(db, ns)
	if err := db.Exec("CREATE SCHEMA " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP SCHEMA " + name + " CASCADE").Error; err != nil {
			t.Error(err)
		}
		var count int
		if err := db.Raw("SELECT count(*) FROM pg_namespace WHERE nspname=?", ns).Row().Scan(&count); err != nil || count != 0 {
			t.Errorf("cleanup count=%d err=%v", count, err)
		}
	})
	return ns
}

// TestConnectionPoolLifecycle 检查连接池复用、取消及资源释放。
func TestConnectionPoolLifecycle(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		ns := supplementalCommittedSchema(t, db)
		proc := sqlProbeName(db, ns+".one")
		ddl := "CREATE PROCEDURE " + proc + " () BEGIN SELECT 42 AS answer;END;"
		if mode.mode == kingbase.ModeOracle {
			ddl = "CREATE PROCEDURE " + proc + " () AS c refcursor;BEGIN OPEN c FOR SELECT 42 AS answer;DBMS_SQL.RETURN_RESULT(c);END;"
		}
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
		pool, _ := db.DB()
		pool.SetMaxOpenConns(1)
		pool.SetMaxIdleConns(1)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		session := db.WithContext(ctx)
		var before, after int
		if err := session.Raw("SELECT count(*) FROM pg_prepared_statements").Row().Scan(&before); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 30; i++ {
			rows, err := session.Raw("CALL " + proc + "()").Rows()
			if err != nil {
				t.Fatal(err)
			}
			if i%2 == 0 {
				err = rows.Close()
			} else {
				var n int
				if !rows.Next() {
					t.Fatal("missing procedure row")
				}
				err = rows.Scan(&n)
				if rows.Next() || n != 42 {
					t.Fatalf("procedure result=%d", n)
				}
				err = errors.Join(err, rows.Err(), rows.Close())
			}
			if err != nil || pool.Stats().InUse != 0 {
				t.Fatalf("iteration=%d inUse=%d err=%v", i, pool.Stats().InUse, err)
			}
		}
		if err := session.Raw("SELECT count(*) FROM pg_prepared_statements").Row().Scan(&after); err != nil || before != after {
			t.Fatalf("prepared statements before=%d after=%d err=%v", before, after, err)
		}
		for i := 0; i < 20; i++ {
			var value int
			if err := session.Raw("SELECT 11;SELECT 22").Row().Scan(&value); err != nil || value != 11 || pool.Stats().InUse != 0 {
				t.Fatalf("batch iteration=%d value=%d inUse=%d err=%v", i, value, pool.Stats().InUse, err)
			}
		}
	})
}

// TestSQLBatchRollback 检查多语句出错后的事务回滚。
func TestSQLBatchRollback(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		ns := supplementalCommittedSchema(t, db)
		table, function := sqlProbeName(db, ns+".counter"), sqlProbeName(db, ns+".bump")
		for _, ddl := range []string{
			"CREATE TABLE " + table + " (n integer)", "INSERT INTO " + table + " VALUES (0)",
			"CREATE FUNCTION " + function + " () RETURNS integer AS $$ BEGIN UPDATE " + table + " SET n=n+1; RETURN 42; END $$ LANGUAGE plpgsql",
		} {
			if err := db.Exec(ddl).Error; err != nil {
				t.Fatal(err)
			}
		}
		count := func(t *testing.T, want int) {
			t.Helper()
			var n int
			if err := db.Raw("SELECT n FROM " + table).Row().Scan(&n); err != nil || n != want {
				t.Fatalf("committed count=%d want=%d err=%v", n, want, err)
			}
		}
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				session := db.Session(&gorm.Session{PrepareStmt: prepared})
				if prepared {
					defer session.ConnPool.(*gorm.PreparedStmtDB).Close()
				}
				if err := db.Exec("UPDATE " + table + " SET n=0").Error; err != nil {
					t.Fatal(err)
				}
				rows, err := session.Raw("SELECT " + function + "();SELECT " + function + "()").Rows()
				if err != nil {
					t.Fatal(err)
				}
				if err := rows.Close(); err != nil {
					t.Fatal(err)
				}
				count(t, 2) // Early close executes the rest exactly once, then commits.
				rows, err = session.Raw("SELECT " + function + "();SELECT * FROM gorm_supp_missing_relation").Rows()
				if err != nil {
					t.Fatal(err)
				}
				var server *gokb.Error
				if err := rows.Close(); !errors.As(err, &server) || string(server.Code) != "42P01" {
					t.Fatalf("late failure=%v", err)
				}
				count(t, 2) // The side effect in the failed batch was rolled back.
				tx := session.Begin()
				if tx.Error != nil {
					t.Fatal(tx.Error)
				}
				_, err = readSQLProbeSets(tx.Raw("SELECT " + function + "();SELECT " + function + "()").Rows())
				if err != nil {
					_ = tx.Rollback()
					t.Fatal(err)
				}
				if err := tx.Rollback().Error; err != nil {
					t.Fatal(err)
				}
				count(t, 2) // Reading rows must not commit a caller-owned transaction.
				ctx, cancel := context.WithCancel(context.Background())
				rows, err = session.WithContext(ctx).Raw("SELECT " + function + "();SELECT " + function + "()").Rows()
				if err != nil {
					cancel()
					t.Fatal(err)
				}
				cancel()
				if err := errors.Join(rows.Close(), rows.Err()); !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled active batch=%v", err)
				}
				count(t, 2) // Cancellation rolls back already executed side effects.
			})
		}
	})
}
