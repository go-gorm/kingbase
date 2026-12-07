// 本文件包含保存点名称及回滚目标的输入校验测试。
package kingbase

import (
	"testing"

	"gorm.io/gorm"
)

// TestBlankSavepointNames 拒绝空白保存点及回滚目标名称。
func TestBlankSavepointNames(t *testing.T) {
	t.Run("RejectBlankName", func(t *testing.T) {
		for _, mode := range []Mode{ModeMySQL, ModeOracle} {
			db, _ := openDryRun(t, mode)
			if db.SavePoint("").Error == nil || db.Session(&gorm.Session{NewDB: true}).RollbackTo(" \t ").Error == nil {
				t.Fatal("blank savepoint accepted")
			}
		}
	})
}
