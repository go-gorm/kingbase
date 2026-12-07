// 本文件包含物理删除的 RETURNING 行回填及删除后状态检查。
package integration_test

import (
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// TestPhysicalDeleteReturning 检查物理删除返回完整行且数据确已删除。
func TestPhysicalDeleteReturning(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		t.Run("DeleteReturningValues", func(t *testing.T) {
			withModelSchema(t, db, func(tx *gorm.DB) {
				if e := tx.AutoMigrate(&mappingRecord{}); e != nil {
					t.Fatal(e)
				}
				v := mappingRecord{Name: "return-delete", Score: 17}
				if e := tx.Create(&v).Error; e != nil {
					t.Fatal(e)
				}
				var got []mappingRecord
				r := tx.Unscoped().Clauses(clause.Returning{}).Where("id=?", v.ID).Delete(&got)
				if r.Error != nil || r.RowsAffected != 1 || len(got) != 1 || got[0].ID != v.ID || got[0].Name != v.Name || got[0].Score != 17 {
					t.Fatalf("deleted=%+v rows=%d e=%v", got, r.RowsAffected, r.Error)
				}
				var n int64
				if e := tx.Unscoped().Model(&mappingRecord{}).Where("id=?", v.ID).Count(&n).Error; e != nil || n != 0 {
					t.Fatalf("remaining=%d e=%v", n, e)
				}
			})
		})
	})
}
