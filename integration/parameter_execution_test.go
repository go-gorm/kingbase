// 本文件包含实库参数执行、注释和字面量以及语法错误的边界测试。
package integration_test

import (
	"database/sql"
	"errors"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kingbase.com/gokb"
)

// TestCommentedParameterExecution 检查注释中的伪参数不影响实际执行。
func TestCommentedParameterExecution(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			var n int
			query := "SELECT ? AS answer # 返回写入 $9\n"
			if mode.mode == kingbase.ModeOracle {
				query = "SELECT :answer AS answer -- 返回写入 $9 :fake\n"
				if e := tx.Raw(query, sql.Named("answer", 42)).Row().Scan(&n); e != nil || n != 42 {
					t.Fatalf("comment result=%d err=%v", n, e)
				}
			} else if e := tx.Raw(query, 42).Row().Scan(&n); e != nil || n != 42 {
				t.Fatalf("comment result=%d err=%v", n, e)
			}
		})
	})
}

// TestAdapterRawQuotedParameterTextExecution 检查适配层 Raw 入口保留引用文本中的参数符号。
func TestAdapterRawQuotedParameterTextExecution(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			var s string
			var n int
			// 包含字面量问号时使用方言的词法构建入口，避免 GORM 原生 Raw 提前替换。
			e := kingbase.Raw(tx, "SELECT '? :name $9' AS literal, @value AS answer", sql.Named("value", 42)).Row().Scan(&s, &n)
			if e != nil || s != "? :name $9" || n != 42 {
				t.Fatalf("literal=%q value=%d e=%v", s, n, e)
			}
		})
	})
}

// TestColonInLineCommentExecution 检查行注释中的冒号和序号参数被忽略。
func TestColonInLineCommentExecution(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			var n int
			e := tx.Raw("SELECT ? AS answer -- :fake $9\n", 42).Row().Scan(&n)
			if e != nil || n != 42 {
				t.Fatalf("colon comment result=%d err=%v", n, e)
			}
		})
	})
}

// TestBoundParameterTextExecution 检查包含参数符号的值通过独立参数传递。
func TestBoundParameterTextExecution(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			var s string
			var n int
			e := tx.Raw("SELECT ? AS literal, ? AS answer", "? :name $9", 42).Row().Scan(&s, &n)
			if e != nil || s != "? :name $9" || n != 42 {
				t.Fatalf("bound literal=%q number=%d e=%v", s, n, e)
			}
		})
	})
}

// TestCaseSensitiveNamedParameterExecution 检查大小写不同的命名参数分别绑定。
func TestCaseSensitiveNamedParameterExecution(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			if mode.mode != kingbase.ModeOracle {
				t.Skip("Oracle native named parameters")
			}
			var a, b int
			e := tx.Raw("SELECT :Name, :name", sql.Named("name", 22), sql.Named("Name", 11)).Row().Scan(&a, &b)
			if e != nil || a != 11 || b != 22 {
				t.Fatalf("case sensitive names=%d,%d e=%v", a, b, e)
			}
		})
	})
}

// TestSyntaxErrorDeferredUntilExecution 检查 DryRun 构建与数据库语法校验的边界。
func TestSyntaxErrorDeferredUntilExecution(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			var n int
			r := tx.Session(&gorm.Session{DryRun: true}).Raw("SELECT 1 WHERE 1 > AND 1 < ?", 2)
			if r.Error != nil {
				t.Fatal(r.Error)
			}
			e := tx.Raw("SELECT 1 WHERE 1 > AND 1 < ?", 2).Row().Scan(&n)
			var server *gokb.Error
			if !errors.As(e, &server) || string(server.Code) != "42601" {
				t.Fatalf("syntax error=%v", e)
			}
		})
	})
}
