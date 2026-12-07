// 本文件包含唯一索引、外键和冲突目标推断的约束测试。
package integration_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kingbase.com/gokb"
)

type guardedCompositeParent struct {
	ID     uint
	Code   string `gorm:"size:32;uniqueIndex:idx_kb_guard_reference,priority:1"`
	Region string `gorm:"size:32;uniqueIndex:idx_kb_guard_reference,priority:2"`
}

// TableName 返回该测试模型使用的固定表名。
func (guardedCompositeParent) TableName() string { return "gorm_kb_guard_reference_parent" }

type guardedCompositeChild struct {
	ID           uint
	ParentCode   string                 `gorm:"size:32"`
	ParentRegion string                 `gorm:"size:32"`
	Parent       guardedCompositeParent `gorm:"foreignKey:ParentCode,ParentRegion;references:Code,Region"`
}

// TableName 返回该测试模型使用的固定表名。
func (guardedCompositeChild) TableName() string { return "gorm_kb_guard_reference_child" }

// TestCompositeReferenceUniqueIndexForeignKey 检查复合唯一索引与外键关联。
func TestCompositeReferenceUniqueIndexForeignKey(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		resetAcceptanceTables(t, db, &guardedCompositeParent{}, &guardedCompositeChild{})
		if err := db.AutoMigrate(&guardedCompositeParent{}, &guardedCompositeChild{}); err != nil {
			t.Fatalf("repeat migration: %v", err)
		}
		var columns []string
		if err := db.Raw(`SELECT column_name FROM information_schema.key_column_usage
WHERE constraint_schema=CURRENT_SCHEMA() AND table_name=? AND constraint_name='idx_kb_guard_reference'
ORDER BY ordinal_position`, (guardedCompositeParent{}).TableName()).Scan(&columns).Error; err != nil || !reflect.DeepEqual(columns, []string{"code", "region"}) {
			t.Fatalf("reference constraint columns=%v error=%v", columns, err)
		}
		var indexes int64
		if err := db.Raw("SELECT count(*) FROM pg_catalog.pg_indexes WHERE schemaname=CURRENT_SCHEMA() AND tablename=? AND indexname='idx_kb_guard_reference'", (guardedCompositeParent{}).TableName()).Scan(&indexes).Error; err != nil || indexes != 1 {
			t.Fatalf("original index was not reused: count=%d error=%v", indexes, err)
		}
		parents := []guardedCompositeParent{{Code: "same", Region: "cn"}, {Code: "same", Region: "us"}}
		if err := db.Create(&parents).Error; err != nil {
			t.Fatalf("composite uniqueness became single-column uniqueness: %v", err)
		}
		if err := db.Create(&guardedCompositeChild{ParentCode: "same", ParentRegion: "cn"}).Error; err != nil {
			t.Fatal(err)
		}
		err := db.Create(&guardedCompositeChild{ParentCode: "same", ParentRegion: "jp"}).Error
		var sdkError *gokb.Error
		if !errors.As(err, &sdkError) || string(sdkError.Code) != "23503" {
			t.Fatalf("invalid composite reference was not rejected: %v", err)
		}
		var children int64
		if err := db.Model(&guardedCompositeChild{}).Count(&children).Error; err != nil || children != 1 {
			t.Fatalf("child rows=%d error=%v", children, err)
		}
		t.Log("existing composite unique index reused; ordered columns preserved; repeated migration stable; valid reference accepted and invalid reference rejected")
	})
}

type guardedNonUniqueParent struct {
	ID   uint
	Code string `gorm:"size:32"`
}

// TableName 返回该测试模型使用的固定表名。
func (guardedNonUniqueParent) TableName() string { return "gorm_kb_guard_nonunique_parent" }

type guardedNonUniqueChild struct {
	ID         uint
	ParentCode string                 `gorm:"size:32"`
	Parent     guardedNonUniqueParent `gorm:"foreignKey:ParentCode;references:Code"`
}

// TableName 返回该测试模型使用的固定表名。
func (guardedNonUniqueChild) TableName() string { return "gorm_kb_guard_nonunique_child" }

// TestForeignKeyDoesNotInventUniqueness 检查外键迁移不会擅自增加唯一性。
func TestForeignKeyDoesNotInventUniqueness(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		models := []interface{}{&guardedNonUniqueParent{}, &guardedNonUniqueChild{}}
		if err := db.Migrator().DropTable(models...); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Migrator().DropTable(models...); err != nil {
				t.Error(err)
			}
		})
		if err := db.AutoMigrate(&guardedNonUniqueParent{}); err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&[]guardedNonUniqueParent{{Code: "duplicate"}, {Code: "duplicate"}}).Error; err != nil {
			t.Fatal(err)
		}
		err := db.AutoMigrate(&guardedNonUniqueChild{})
		var sdkError *gokb.Error
		if !errors.As(err, &sdkError) || string(sdkError.Code) != "42830" {
			t.Fatalf("nonunique reference should return the database FK error: %v", err)
		}
		var constraints, rows int64
		if err := db.Raw("SELECT count(*) FROM information_schema.table_constraints WHERE constraint_schema=CURRENT_SCHEMA() AND table_name=? AND constraint_type='UNIQUE'", (guardedNonUniqueParent{}).TableName()).Scan(&constraints).Error; err != nil || constraints != 0 {
			t.Fatalf("invented unique constraint: count=%d error=%v", constraints, err)
		}
		if err := db.Model(&guardedNonUniqueParent{}).Where("code=?", "duplicate").Count(&rows).Error; err != nil || rows != 2 {
			t.Fatalf("existing duplicate data changed: rows=%d error=%v", rows, err)
		}
		t.Log("nonunique reference returned SQLSTATE 42830; no uniqueness invented and both existing duplicate rows preserved")
	})
}

type guardedInferredSingle struct {
	Code    string `gorm:"size:32;uniqueIndex:idx_kb_guard_inferred"`
	Payload string `gorm:"size:32"`
}
type guardedInferredComposite struct {
	Code    string `gorm:"size:32;uniqueIndex:idx_kb_guard_inferred,priority:1"`
	Region  string `gorm:"size:32;uniqueIndex:idx_kb_guard_inferred,priority:2"`
	Payload string `gorm:"size:32"`
}
type guardedInferredPartial struct {
	Code    string `gorm:"size:32;uniqueIndex:idx_kb_guard_inferred,where:active = true"`
	Active  bool
	Payload string `gorm:"size:32"`
}
type guardedInferredExpression struct {
	Code    string `gorm:"size:32;uniqueIndex:idx_kb_guard_inferred,expression:lower(code)"`
	Payload string `gorm:"size:32"`
}
type guardedInferredAmbiguous struct {
	Code    string `gorm:"size:32;uniqueIndex:idx_kb_guard_inferred"`
	Alias   string `gorm:"size:32;uniqueIndex:idx_kb_guard_ambiguous"`
	Payload string `gorm:"size:32"`
}

// TestOracleUniqueIndexConflictInference 检查 Oracle 模式唯一索引冲突目标推断。
func TestOracleUniqueIndexConflictInference(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		if mode.name != "oracle" {
			t.Skip("Oracle conflict-target inference")
		}
		const table = "gorm_kb_guard_inferred"
		for _, tc := range []struct {
			name      string
			model     interface{}
			extra     map[string]interface{}
			wantError string
		}{
			{"single", &guardedInferredSingle{}, nil, ""},
			{"composite", &guardedInferredComposite{}, map[string]interface{}{"region": "cn"}, ""},
			{"partial", &guardedInferredPartial{}, map[string]interface{}{"active": true}, "found 0 eligible unique keys"},
			{"expression", &guardedInferredExpression{}, nil, "found 0 eligible unique keys"},
			{"ambiguous", &guardedInferredAmbiguous{}, map[string]interface{}{"alias": "other"}, "found 2 eligible unique keys"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if err := db.Migrator().DropTable(table); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := db.Migrator().DropTable(table); err != nil {
						t.Error(err)
					}
				})
				if err := db.Table(table).AutoMigrate(tc.model); err != nil {
					t.Fatal(err)
				}
				row := map[string]interface{}{"code": "same", "payload": "original"}
				for k, v := range tc.extra {
					row[k] = v
				}
				if err := db.Model(tc.model).Table(table).Create(row).Error; err != nil {
					t.Fatal(err)
				}
				row["payload"] = "updated"
				result := db.Model(tc.model).Table(table).Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"payload"})}).Create(row)
				wantPayload := "updated"
				if tc.wantError != "" {
					wantPayload = "original"
					if result.Error == nil || !strings.Contains(result.Error.Error(), tc.wantError) || result.RowsAffected != 0 {
						t.Fatalf("unsafe conflict target: rows=%d error=%v want=%q", result.RowsAffected, result.Error, tc.wantError)
					}
				} else if result.Error != nil || result.RowsAffected != 1 {
					t.Fatalf("unique-key upsert: rows=%d error=%v", result.RowsAffected, result.Error)
				}
				var payloads []string
				if err := db.Table(table).Pluck("payload", &payloads).Error; err != nil || !reflect.DeepEqual(payloads, []string{wantPayload}) {
					t.Fatalf("wrong stored result: payloads=%v error=%v", payloads, err)
				}
				t.Logf("conflict inference: error=%v stored_payload=%s rows=1", result.Error, wantPayload)
			})
		}
	})
}
