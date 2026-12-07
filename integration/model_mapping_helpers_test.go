// 本文件包含模型映射测试的隔离 schema 夹具及测试模型。
package integration_test

import (
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// withModelSchema 在事务内创建独立 schema，执行后回滚并检查清理。
func withModelSchema(t *testing.T, db *gorm.DB, body func(*gorm.DB)) {
	t.Helper()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	ns := fmt.Sprintf("gorm_plan_%d", time.Now().UnixNano())
	defer func() {
		if e := tx.Rollback().Error; e != nil {
			t.Error(e)
		}
		var n int
		if e := db.Raw("SELECT count(*) FROM pg_catalog.pg_namespace WHERE nspname=?", ns).Row().Scan(&n); e != nil || n != 0 {
			t.Errorf("cleanup n=%d err=%v", n, e)
		}
	}()
	if e := tx.Exec("CREATE SCHEMA ?", clause.Table{Name: ns}).Error; e != nil {
		t.Fatal(e)
	}
	if e := tx.Exec("SET LOCAL search_path TO ?", clause.Table{Name: ns}).Error; e != nil {
		t.Fatal(e)
	}
	body(tx)
}

type mappingRecord struct {
	ID        uint   `gorm:"primaryKey"`
	Name      string `gorm:"size:64"`
	Score     int
	Active    bool
	Optional  *string
	DeletedAt gorm.DeletedAt
}

// TableName 返回该测试模型使用的固定表名。
func (mappingRecord) TableName() string { return "plan_records" }

type jsonMappingRecord struct {
	ID         uint              `gorm:"primaryKey"`
	Attributes map[string]string `gorm:"serializer:json"`
}

// TableName 返回该测试模型使用的固定表名。
func (jsonMappingRecord) TableName() string { return "plan_json" }
