// 本文件包含查询列别名、可空字段及扫描转换错误测试。
package integration_test

import (
	"errors"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kingbase.com/gokb"
)

// TestColumnAliasAndNullableResultMapping 检查查询别名映射和可空结果。
func TestColumnAliasAndNullableResultMapping(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			var got struct {
				Name string
				Note *string
			}
			e := tx.MapColumns(map[string]string{"display_value": "name"}).Raw("SELECT '中文' AS display_value, NULL AS note").Scan(&got).Error
			if e != nil || got.Name != "中文" || got.Note != nil {
				t.Fatalf("got=%+v e=%v", got, e)
			}
		})
	})
}

// TestResultScanConversionError 检查扫描转换错误与数据库错误的区分。
func TestResultScanConversionError(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			var got struct{ V int }
			e := tx.Raw("SELECT '无法转换为整数' AS v").Scan(&got).Error
			var server *gokb.Error
			if e == nil || errors.As(e, &server) || !strings.Contains(e.Error(), "Scan error") {
				t.Fatalf("scan error=%v", e)
			}
		})
	})
}
