// 本文件包含Oracle 模式命名参数执行及匹配规则的实库测试。
package integration_test

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestOracleNamedBinding 检查 Oracle 实库的命名参数执行。
func TestOracleNamedBinding(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		if mode.mode != kingbase.ModeOracle {
			t.Skip("Oracle named binding; MySQL keeps question-mark binding")
		}
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				session := db.Session(&gorm.Session{PrepareStmt: prepared})
				for _, test := range []struct {
					name, query string
					args        []interface{}
					want        [3]int
				}{
					{"generated", "SELECT ?, ?, ?", []interface{}{11, 22, 33}, [3]int{11, 22, 33}},
					{"reordered-generated", "SELECT :p2, :p1, :p2", []interface{}{11, 22}, [3]int{22, 11, 22}},
					{"named", "SELECT :second, :first, :second", []interface{}{sql.Named("first", 11), sql.Named("second", 22)}, [3]int{22, 11, 22}},
					{"at-named", "SELECT @second, @first, @second", []interface{}{sql.Named("first", 11), sql.Named("second", 22)}, [3]int{22, 11, 22}},
					{"operators", "SELECT :first+:second, :first*2, :second::integer", []interface{}{sql.Named("second", 22), sql.Named("first", 11)}, [3]int{33, 22, 22}},
				} {
					t.Run(test.name, func(t *testing.T) {
						var got [3]int
						if err := session.Raw(test.query, test.args...).Row().Scan(&got[0], &got[1], &got[2]); err != nil || got != test.want {
							t.Fatalf("got=%v want=%v err=%v", got, test.want, err)
						}
					})
				}
				for _, want := range []int{11, 22} {
					var first, second int
					rows, err := session.Raw("SELECT :same, :same", sql.Named("same", want)).Rows()
					if err != nil {
						t.Fatal(err)
					}
					if !rows.Next() {
						_ = rows.Close()
						t.Fatal("missing repeated-name row")
					}
					err = rows.Scan(&first, &second)
					closeErr := rows.Close()
					if err != nil || closeErr != nil || first != want || second != want {
						t.Fatalf("repeated name=(%d,%d) want=%d err=%v close=%v", first, second, want, err, closeErr)
					}
				}
				var total int
				subquery := session.Raw("SELECT ?", 22)
				if err := session.Raw("SELECT ? + (?)", 11, subquery).Row().Scan(&total); err != nil || total != 33 {
					t.Fatalf("subquery total=%d err=%v", total, err)
				}
				var value int
				if err := session.Raw("SELECT :missing", sql.Named("other", 11)).Row().Scan(&value); err == nil || !strings.Contains(err.Error(), "missing Oracle bind") {
					t.Fatalf("missing-name Row.Scan error=%v", err)
				}
				if _, err := session.Raw("SELECT :missing", sql.Named("other", 11)).Rows(); err == nil || !strings.Contains(err.Error(), "missing Oracle bind") {
					t.Fatalf("missing-name Rows error=%v", err)
				}
				if err := session.Transaction(func(tx *gorm.DB) error {
					return tx.Transaction(func(inner *gorm.DB) error {
						var got int
						if err := inner.Raw("SELECT :value", sql.Named("value", 35)).Row().Scan(&got); err != nil {
							return err
						}
						if got != 35 {
							return fmt.Errorf("nested transaction value=%d", got)
						}
						return nil
					})
				}); err != nil {
					t.Fatalf("nested transaction: %v", err)
				}
			})
		}
	})
}
