// 本文件包含引用唯一索引的外键和缺失表元信息测试。
package integration_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type referenceUniqueParent struct {
	ID  uint
	Ref uint `gorm:"uniqueIndex:idx_kb_accept_fk_parent_ref"`
}

// TableName 返回该测试模型使用的固定表名。
func (referenceUniqueParent) TableName() string { return "gorm_kb_accept_fk_parent" }

type referenceUniqueChild struct {
	ID        uint
	ParentRef uint
	Parent    referenceUniqueParent `gorm:"foreignKey:ParentRef;references:Ref;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

// TableName 返回该测试模型使用的固定表名。
func (referenceUniqueChild) TableName() string { return "gorm_kb_accept_fk_child" }

// TestReferenceUniqueIndexForeignKey 检查引用唯一索引的外键迁移。
func TestReferenceUniqueIndexForeignKey(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		resetAcceptanceTables(t, db, &referenceUniqueParent{}, &referenceUniqueChild{})
		const indexName = "idx_kb_accept_fk_parent_ref"
		var uniqueConstraintCount int64
		if err := db.Raw(`SELECT count(*) FROM information_schema.table_constraints
WHERE constraint_schema = CURRENT_SCHEMA() AND table_name = ? AND constraint_name = ? AND constraint_type = 'UNIQUE'`,
			(referenceUniqueParent{}).TableName(), indexName,
		).Scan(&uniqueConstraintCount).Error; err != nil || uniqueConstraintCount != 1 {
			t.Fatalf("referenced unique constraint = %d, err = %v", uniqueConstraintCount, err)
		}

		parent := referenceUniqueParent{Ref: 101}
		if err := db.Create(&parent).Error; err != nil {
			t.Fatalf("create referenced row: %v", err)
		}
		child := referenceUniqueChild{ParentRef: parent.Ref}
		if err := db.Create(&child).Error; err != nil {
			t.Fatalf("create referencing row: %v", err)
		}
		if err := db.Model(&parent).Update("Ref", 102).Error; err != nil {
			t.Fatalf("update referenced key: %v", err)
		}
		var found referenceUniqueChild
		if err := db.First(&found, child.ID).Error; err != nil || found.ParentRef != 102 {
			t.Fatalf("cascaded foreign key = %d, err = %v", found.ParentRef, err)
		}

		if err := db.Migrator().DropTable(&referenceUniqueChild{}); err != nil {
			t.Fatalf("drop referencing table: %v", err)
		}
		const renamedIndex = "idx_kb_accept_fk_parent_ref_renamed"
		if err := db.Migrator().RenameIndex(&referenceUniqueParent{}, indexName, renamedIndex); err != nil {
			t.Fatalf("rename constraint-backed unique index: %v", err)
		}
		if !db.Migrator().HasIndex(&referenceUniqueParent{}, renamedIndex) {
			t.Fatal("renamed unique index was not found")
		}
		if err := db.Migrator().DropIndex(&referenceUniqueParent{}, renamedIndex); err != nil {
			t.Fatalf("drop constraint-backed unique index: %v", err)
		}
		if db.Migrator().HasIndex(&referenceUniqueParent{}, renamedIndex) {
			t.Fatal("unique index still exists after DropIndex")
		}
	})
}

// TestColumnTypesMissingTable 检查不存在表的列元信息查询。
func TestColumnTypesMissingTable(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		const table = "gorm_kb_accept_missing_column_types"
		if err := db.Migrator().DropTable(table); err != nil {
			t.Fatalf("drop probe table: %v", err)
		}
		t.Cleanup(func() {
			if err := db.Migrator().DropTable(table); err != nil {
				t.Errorf("cleanup probe table: %v", err)
			}
		})
		m := db.Migrator().(kingbase.Migrator)
		readers := []struct {
			name string
			read func(interface{}) ([]gorm.ColumnType, error)
		}{
			{"dialect", m.ColumnTypes},
			{"gorm_base", m.Migrator.ColumnTypes},
		}
		check := func(stage string, wantColumns int, wantError bool) {
			t.Helper()
			for _, reader := range readers {
				t.Run(stage+"/"+reader.name, func(t *testing.T) {
					columns, err := reader.read(table)
					t.Logf("ColumnTypes(%q): columns=%d error=%v", table, len(columns), err)
					if len(columns) != wantColumns || (err != nil) != wantError {
						t.Fatalf("columns=%d error=%v; want columns=%d error=%t", len(columns), err, wantColumns, wantError)
					}
					if wantError && !strings.Contains(err.Error(), table) {
						t.Fatalf("missing-table error does not identify table: %v", err)
					}
					if wantColumns == 1 && !strings.EqualFold(columns[0].Name(), "id") {
						t.Fatalf("column name=%q, want id", columns[0].Name())
					}
				})
			}
		}

		// The embedded GORM implementation runs its normal table query against
		// the same real connection, independently of the dialect catalog query.
		check("missing", 0, true)
		if err := db.Exec("CREATE TABLE gorm_kb_accept_missing_column_types (id INTEGER)").Error; err != nil {
			t.Fatal(err)
		}
		var count int64
		if err := db.Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("new table row count=%d error=%v", count, err)
		}
		check("existing_empty", 1, false)
		if err := db.Exec("INSERT INTO gorm_kb_accept_missing_column_types (id) VALUES (1)").Error; err != nil {
			t.Fatal(err)
		}
		check("existing_with_data", 1, false)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		canceled := db.WithContext(ctx).Migrator().(kingbase.Migrator)
		for _, reader := range []struct {
			name string
			read func(interface{}) ([]gorm.ColumnType, error)
		}{
			{"dialect", canceled.ColumnTypes},
			{"gorm_base", canceled.Migrator.ColumnTypes},
		} {
			t.Run("canceled/"+reader.name, func(t *testing.T) {
				columns, err := reader.read(table)
				if len(columns) != 0 || !errors.Is(err, context.Canceled) {
					t.Fatalf("columns=%d error=%v; want 0 and context.Canceled", len(columns), err)
				}
				t.Logf("columns=%d error=%v", len(columns), err)
			})
		}

		if err := db.Migrator().DropTable(table); err != nil {
			t.Fatal(err)
		}
		check("dropped", 0, true)
		t.Run("caller_logging", func(t *testing.T) {
			var output bytes.Buffer
			logDB := db.Session(&gorm.Session{Logger: logger.New(log.New(&output, "", 0), logger.Config{LogLevel: logger.Error})})
			_, err := logDB.Migrator().ColumnTypes(table)
			if err == nil {
				t.Fatal("missing table must return an error before it can be logged")
			}
			logDB.Logger.Error(logDB.Statement.Context, "ColumnTypes(%s): %v", table, err)
			if !strings.Contains(output.String(), err.Error()) {
				t.Fatalf("caller log does not contain the returned error: %s", output.String())
			}
			t.Logf("caller log: %s", strings.TrimSpace(output.String()))
		})
	})
}
