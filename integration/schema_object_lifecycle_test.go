// 本文件包含表、字段和检查约束的创建删除测试。
package integration_test

import (
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type ddlLifecycleRecord struct {
	ID    uint   `gorm:"primaryKey"`
	Name  string `gorm:"size:32"`
	Extra string `gorm:"size:16"`
	Score int    `gorm:"check:plan_positive,score >= 0"`
}

// TableName 返回该测试模型使用的固定表名。
func (ddlLifecycleRecord) TableName() string { return "plan_ddl" }

// TestSchemaObjectLifecycle 检查表、字段和检查约束的创建及删除。
func TestSchemaObjectLifecycle(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		t.Run("CreateAndDropTable", func(t *testing.T) {
			withModelSchema(t, db, func(tx *gorm.DB) {
				m := tx.Migrator()
				if e := m.CreateTable(&ddlLifecycleRecord{}); e != nil {
					t.Fatal(e)
				}
				if !m.HasTable(&ddlLifecycleRecord{}) {
					t.Fatal("created table missing")
				}
				if e := m.DropTable(&ddlLifecycleRecord{}); e != nil {
					t.Fatal(e)
				}
				if m.HasTable(&ddlLifecycleRecord{}) {
					t.Fatal("dropped table remains")
				}
			})
		})
		t.Run("AddAndDropColumn", func(t *testing.T) {
			withModelSchema(t, db, func(tx *gorm.DB) {
				if e := tx.Exec("CREATE TABLE plan_ddl (id bigint PRIMARY KEY, name varchar(32), score integer)").Error; e != nil {
					t.Fatal(e)
				}
				m := tx.Migrator()
				if e := m.AddColumn(&ddlLifecycleRecord{}, "Extra"); e != nil {
					t.Fatal(e)
				}
				if !m.HasColumn(&ddlLifecycleRecord{}, "Extra") {
					t.Fatal("added column missing")
				}
				if e := m.DropColumn(&ddlLifecycleRecord{}, "Extra"); e != nil {
					t.Fatal(e)
				}
				if m.HasColumn(&ddlLifecycleRecord{}, "Extra") {
					t.Fatal("dropped column remains")
				}
			})
		})
		t.Run("CreateAndDropCheckConstraint", func(t *testing.T) {
			withModelSchema(t, db, func(tx *gorm.DB) {
				if e := tx.Exec("CREATE TABLE plan_ddl (id bigint PRIMARY KEY, name varchar(32), score integer)").Error; e != nil {
					t.Fatal(e)
				}
				m := tx.Migrator()
				if e := m.CreateConstraint(&ddlLifecycleRecord{}, "plan_positive"); e != nil {
					t.Fatal(e)
				}
				if !m.HasConstraint(&ddlLifecycleRecord{}, "plan_positive") {
					t.Fatal("constraint missing")
				}
				if e := m.DropConstraint(&ddlLifecycleRecord{}, "plan_positive"); e != nil {
					t.Fatal(e)
				}
				if m.HasConstraint(&ddlLifecycleRecord{}, "plan_positive") {
					t.Fatal("constraint remains")
				}
			})
		})
	})
}
