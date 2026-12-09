// 本文件包含模型 JSON 序列化字段的实库映射测试。
package integration_test

import (
	"reflect"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestJSONSerializerModelMapping 检查模型 JSON 序列化字段的保存与装配。
func TestJSONSerializerModelMapping(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			if e := tx.AutoMigrate(&jsonMappingRecord{}); e != nil {
				t.Fatal(e)
			}
			v := jsonMappingRecord{Attributes: map[string]string{"中文": "值", "quote": "O'Reilly"}}
			if e := tx.Create(&v).Error; e != nil {
				t.Fatal(e)
			}
			var got jsonMappingRecord
			if e := tx.First(&got, v.ID).Error; e != nil || !reflect.DeepEqual(got.Attributes, v.Attributes) {
				t.Fatalf("got=%v e=%v", got, e)
			}
		})
	})
}
