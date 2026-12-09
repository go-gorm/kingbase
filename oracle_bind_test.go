// 本文件包含Oracle 命名参数解析、SQL 文本跳过和连接池恢复测试。
package kingbase

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// TestOracleNamedBindResolution 检查 Oracle 命名参数按名称匹配。
func TestOracleNamedBindResolution(t *testing.T) {
	for _, tt := range []struct {
		name, query string
		args        []interface{}
		want        []interface{}
	}{
		{"generated", "SELECT :p1, :p2", []interface{}{11, 22}, []interface{}{11, 22}},
		{"generated-reordered", "SELECT :p2, :p1, :p2", []interface{}{11, 22}, []interface{}{22, 11, 22}},
		{"named-reordered", "SELECT :second, :first, :second", []interface{}{sql.Named("first", 11), sql.Named("second", 22)}, []interface{}{22, 11, 22}},
		{"explicit-p-names", "SELECT :p2, :p1", []interface{}{sql.Named("p2", 22), sql.Named("p1", 11)}, []interface{}{22, 11}},
		{"operators", "SELECT :left+:right, :left::integer", []interface{}{sql.Named("right", 22), sql.Named("left", 11)}, []interface{}{11, 22, 11}},
		{"legacy-numeric", "SELECT :2, :1", []interface{}{11, 22}, []interface{}{11, 22}},
		{"native-dollar", "SELECT $2, $1", []interface{}{11, 22}, []interface{}{22, 11}},
		{"nil", "SELECT :value", []interface{}{sql.Named("value", nil)}, []interface{}{nil}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			query, args, err := oracleNamedQuery(tt.query, tt.args)
			if err != nil {
				t.Fatal(err)
			}
			binds := oracleBinds(query)
			if len(binds) != len(tt.want) || len(args) != len(tt.want) {
				t.Fatalf("query=%s args=%#v", query, args)
			}
			for i, arg := range args {
				if binds[i].ordinal != i+1 || !reflect.DeepEqual(arg, tt.want[i]) {
					t.Fatalf("bind[%d]=%#v SQL bind=%+v want value=%#v", i, arg, binds[i], tt.want[i])
				}
			}
		})
	}
}

// TestOracleNamedBindsSkipSQLText 检查命名绑定跳过字面量、引用标识符和注释。
func TestOracleNamedBindsSkipSQLText(t *testing.T) {
	query := "SELECT ':ignored', 'it''s :ignored', \"column:ignored\", q'[it''s :ignored]', " +
		"$$:ignored$$, $body$:ignored$body$, :real::integer /* :ignored /* :nested */ */ -- :ignored\n" +
		"FROM dual; BEGIN n := :other; END;"
	binds := oracleBinds(query)
	if len(binds) != 2 || binds[0].name != "real" || binds[1].name != "other" {
		t.Fatalf("binds=%+v", binds)
	}

	dialector := New(Config{Mode: ModeOracle}).(*Dialector)
	got := dialector.Explain(query, sql.Named("other", "O'Reilly"), sql.Named("real", 11))
	want := strings.ReplaceAll(strings.ReplaceAll(query, ":real", "11"), ":other", "'O''Reilly'")
	if got != want {
		t.Fatalf("Explain=%s want=%s", got, want)
	}
	if got := dialector.Explain("SELECT :p2, :p1, :p2", 11, 22); got != "SELECT 22, 11, 22" {
		t.Fatalf("generated-name Explain=%s", got)
	}
}

// TestOracleNamedBindErrors 检查缺失和不合法的命名绑定错误。
func TestOracleNamedBindErrors(t *testing.T) {
	for _, tt := range []struct {
		query string
		args  []interface{}
	}{
		{"SELECT :missing", []interface{}{sql.Named("other", 11)}},
		{"SELECT :missing", []interface{}{11}},
		{"SELECT :p2", []interface{}{11}},
		{"SELECT :p1", []interface{}{11, 22}},
		{"SELECT :p1, :p2", []interface{}{11, sql.Named("p1", 22)}},
		{"SELECT $0", []interface{}{11}},
	} {
		if _, _, err := oracleNamedQuery(tt.query, tt.args); err == nil {
			t.Fatalf("query=%s args=%#v should fail", tt.query, tt.args)
		}
	}
	pool := &sqlExecutionPool{ConnPool: nopPool{}, mode: ModeOracle}
	var value int
	if err := pool.QueryRowContext(context.Background(), "SELECT :missing", sql.Named("other", 11)).Scan(&value); err == nil || !strings.Contains(err.Error(), "missing Oracle bind") {
		t.Fatalf("Row.Scan error=%v", err)
	}
}

// TestOracleExecutionUsesNamesAndRestoresPool 检查命名参数执行后恢复原连接池。
func TestOracleExecutionUsesNamesAndRestoresPool(t *testing.T) {
	pool := &capturePool{}
	db, err := gorm.Open(New(Config{Conn: pool, Mode: ModeOracle}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	result := db.Exec("CALL p(:second, :first, :second)", sql.Named("first", 11), sql.Named("second", 22))
	if result.Error != nil {
		t.Fatal(result.Error)
	}
	if result.Statement.ConnPool != pool || db.ConnPool != pool {
		t.Fatal("execution changed the caller's connection pool")
	}
	pool.mu.Lock()
	call := pool.calls[len(pool.calls)-1]
	pool.mu.Unlock()
	want := []interface{}{22, 11, 22}
	if !reflect.DeepEqual(call.args, want) || call.query != "CALL p($1, $2, $3)" {
		t.Fatalf("call=%#v want args=%#v", call, want)
	}
}

// TestOracleNamedSubqueryBuild 检查包含命名参数的子查询构建。
func TestOracleNamedSubqueryBuild(t *testing.T) {
	db, _ := openDryRun(t, ModeOracle)
	subquery := db.Raw("SELECT ?", 22)
	result := db.Raw("SELECT ?, (?)", 11, subquery)
	if result.Error != nil {
		t.Fatal(result.Error)
	}
	if result.Statement.SQL.String() != "SELECT :p1, (SELECT :p2)" || !reflect.DeepEqual(result.Statement.Vars, []interface{}{11, 22}) {
		t.Fatalf("SQL=%s Vars=%#v", result.Statement.SQL.String(), result.Statement.Vars)
	}
	if _, args, err := oracleNamedQuery(result.Statement.SQL.String(), result.Statement.Vars); err != nil || !reflect.DeepEqual(args, []interface{}{11, 22}) {
		t.Fatalf("subquery args=%#v err=%v", args, err)
	}
}
