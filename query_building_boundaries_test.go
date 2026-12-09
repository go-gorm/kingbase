// 本文件包含参数化查询、限定标识符和空切片写入的单元测试。
package kingbase

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TestParameterizedValuesAndQualifiedIdentifiers 检查参数值隔离及限定标识符引用。
func TestParameterizedValuesAndQualifiedIdentifiers(t *testing.T) {
	t.Run("ParameterizedText", func(t *testing.T) {
		for _, mode := range []Mode{ModeMySQL, ModeOracle} {
			db, _ := openDryRun(t, mode)
			value := "O'Reilly; -- 中文"
			r := db.Table("safe").Where("name = ?", value).Find(&[]struct{ Name string }{})
			if r.Error != nil || strings.Contains(r.Statement.SQL.String(), value) || !reflect.DeepEqual(r.Statement.Vars, []interface{}{value}) {
				t.Fatalf("SQL=%s vars=%v err=%v", r.Statement.SQL.String(), r.Statement.Vars, r.Error)
			}
		}
	})
	t.Run("QualifiedIdentifier", func(t *testing.T) {
		for _, mode := range []Mode{ModeMySQL, ModeOracle} {
			db, _ := openDryRun(t, mode)
			var b strings.Builder
			db.Dialector.QuoteTo(&b, "tenant.order")
			q := "`tenant`.`order`"
			if mode == ModeOracle {
				q = "\"tenant\".\"order\""
			}
			if b.String() != q {
				t.Fatal(b.String())
			}
		}
	})
}

// TestEmptyInsertSliceValidation 检查空切片写入返回 GORM 标准错误。
func TestEmptyInsertSliceValidation(t *testing.T) {
	t.Run("RejectEmptySlice", func(t *testing.T) {
		for _, mode := range []Mode{ModeMySQL, ModeOracle} {
			db, _ := openDryRun(t, mode)
			var out []struct{ ID int }
			r := db.Table("p").Clauses(clause.Returning{}).Create(&out)
			if !errors.Is(r.Error, gorm.ErrEmptySlice) {
				t.Fatal("empty slice accepted")
			}
		}
	})
}
