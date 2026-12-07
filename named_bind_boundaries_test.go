// 本文件包含Oracle 命名参数在字面量、注释及操作符中的边界测试。
package kingbase

import (
	"database/sql"
	"reflect"
	"testing"

	"gorm.io/gorm"
)

// TestOracleNamedBindLexicalBoundaries 检查 Oracle 命名绑定的引用、注释及操作符边界。
func TestOracleNamedBindLexicalBoundaries(t *testing.T) {
	for _, tc := range []struct{ id, sql, want string }{
		{"SingleQuotedLiteral", "SELECT ':fake', :real", "SELECT ':fake', $1"},
		{"EscapedQuote", "SELECT 'it''s :fake', :real", "SELECT 'it''s :fake', $1"},
		{"QuotedIdentifier", "SELECT 1 AS \"col:fake\", :real", "SELECT 1 AS \"col:fake\", $1"},
		{"OracleQuotedLiteral", "SELECT q'[it''s :fake]', :real", "SELECT q'[it''s :fake]', $1"},
		{"DollarQuotedLiteral", "SELECT $$:fake $9$$, :real", "SELECT $$:fake $9$$, $1"},
		{"TaggedDollarLiteral", "SELECT $tag$:fake$tag$, :real", "SELECT $tag$:fake$tag$, $1"},
		{"LineComment", "SELECT :real -- :fake $9\n", "SELECT $1 -- :fake $9\n"},
		{"NestedBlockComment", "SELECT :real /* :fake /* :inner */ */", "SELECT $1 /* :fake /* :inner */ */"},
		{"CastOperator", "SELECT :real::integer", "SELECT $1::integer"},
		{"AssignmentOperator", "BEGIN n := :real; END;", "BEGIN n := $1; END;"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			q, a, e := oracleNamedQuery(tc.sql, []interface{}{sql.Named("real", 42)})
			if e != nil || q != tc.want || !reflect.DeepEqual(a, []interface{}{42}) {
				t.Fatalf("sql=%s args=%v err=%v", q, a, e)
			}
		})
	}
	t.Run("RejectNameCaseMismatch", func(t *testing.T) {
		_, _, err := oracleNamedQuery("SELECT :Name", []interface{}{sql.Named("name", 1)})
		if err == nil {
			t.Fatal("case mismatch accepted")
		}
	})
	t.Run("CaseSensitiveNames", func(t *testing.T) {
		q, a, e := oracleNamedQuery("SELECT :Name, :name", []interface{}{sql.Named("name", 2), sql.Named("Name", 1)})
		if e != nil || q != "SELECT $1, $2" || !reflect.DeepEqual(a, []interface{}{1, 2}) {
			t.Fatalf("q=%s a=%v e=%v", q, a, e)
		}
	})
	t.Run("MissingBindingBeforeExecution", func(t *testing.T) {
		pool := &capturePool{}
		db, e := gorm.Open(New(Config{Mode: ModeOracle, Conn: pool}), &gorm.Config{DisableAutomaticPing: true})
		if e != nil {
			t.Fatal(e)
		}
		if db.Exec("CALL p(:missing)", sql.Named("other", 1)).Error == nil || len(pool.calls) != 0 {
			t.Fatal("missing binding reached executor")
		}
	})
}
