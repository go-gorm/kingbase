// 本文件包含零值更新、空结果和无条件写入保护测试。
package integration_test

import (
	"errors"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestStructZeroValueUpdateSelection 检查结构体零值更新及 Select 显式选择。
func TestStructZeroValueUpdateSelection(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			if e := tx.AutoMigrate(&mappingRecord{}); e != nil {
				t.Fatal(e)
			}
			v := mappingRecord{Name: "zero", Score: 9, Active: true}
			if e := tx.Create(&v).Error; e != nil {
				t.Fatal(e)
			}
			if e := tx.Model(&v).Updates(mappingRecord{Score: 0, Active: false}).Error; e != nil {
				t.Fatal(e)
			}
			var got mappingRecord
			if e := tx.First(&got, v.ID).Error; e != nil || got.Score != 9 || !got.Active {
				t.Fatalf("struct zero behavior=%+v e=%v", got, e)
			}
			if e := tx.Model(&v).Select("score", "active").Updates(mappingRecord{}).Error; e != nil {
				t.Fatal(e)
			}
			got = mappingRecord{}
			if e := tx.First(&got, v.ID).Error; e != nil || got.Score != 0 || got.Active {
				t.Fatalf("selected zero behavior=%+v e=%v", got, e)
			}
		})
	})
}

// TestEmptyQueryResultSemantics 检查 First、Take、Last 和 Find 的空结果行为。
func TestEmptyQueryResultSemantics(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			if e := tx.AutoMigrate(&mappingRecord{}); e != nil {
				t.Fatal(e)
			}
			for _, method := range []string{"first", "take", "last"} {
				var r *gorm.DB
				v := mappingRecord{}
				switch method {
				case "first":
					r = tx.First(&v)
				case "take":
					r = tx.Take(&v)
				default:
					r = tx.Last(&v)
				}
				if !errors.Is(r.Error, gorm.ErrRecordNotFound) {
					t.Fatalf("%s error=%v", method, r.Error)
				}
			}
			var all []mappingRecord
			if e := tx.Find(&all).Error; e != nil || len(all) != 0 {
				t.Fatalf("empty find=%v err=%v", all, e)
			}
		})
	})
}

// TestUnscopedWriteProtection 检查缺少 WHERE 条件时拒绝更新和删除。
func TestUnscopedWriteProtection(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			if e := tx.AutoMigrate(&mappingRecord{}); e != nil {
				t.Fatal(e)
			}
			v := mappingRecord{Name: "keep"}
			if e := tx.Create(&v).Error; e != nil {
				t.Fatal(e)
			}
			if e := tx.Model(&mappingRecord{}).Update("score", 5).Error; !errors.Is(e, gorm.ErrMissingWhereClause) {
				t.Fatal(e)
			}
			if e := tx.Delete(&mappingRecord{}).Error; !errors.Is(e, gorm.ErrMissingWhereClause) {
				t.Fatal(e)
			}
			var got mappingRecord
			if e := tx.First(&got, v.ID).Error; e != nil || got.Score != 0 {
				t.Fatalf("unexpected write %+v e=%v", got, e)
			}
		})
	})
}
