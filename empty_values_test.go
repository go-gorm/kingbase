// 本文件包含空 VALUES 子句的 SQL 构建测试。
package kingbase

import (
	"errors"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TestEmptyValuesClause 检查空 VALUES 的 SQL 构建。
func TestEmptyValuesClause(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			for _, size := range []int{0, 1, 2, 3} {
				db, _ := openDryRun(t, mode)
				stmt := db.Statement
				stmt.AddClause(clause.Values{Values: make([][]interface{}, size)})
				stmt.Build("VALUES")
				if size > 1 {
					if !errors.Is(db.Error, gorm.ErrInvalidData) || stmt.SQL.Len() != 0 {
						t.Errorf("rows=%d: error=%v SQL=%q, want ErrInvalidData and no single-row SQL", size, db.Error, stmt.SQL.String())
					}
					continue
				}
				want := "DEFAULT VALUES"
				if mode == ModeMySQL {
					want = "VALUES()"
				}
				if db.Error != nil || stmt.SQL.String() != want {
					t.Errorf("rows=%d: SQL=%q error=%v, want %q and nil", size, stmt.SQL.String(), db.Error, want)
				}
			}
		})
	}
}
