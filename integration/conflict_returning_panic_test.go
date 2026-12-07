// 本文件包含无效回填目标的安全拒绝及回滚测试。
package integration_test

import (
	"errors"
	"fmt"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type panicReturningRow struct {
	ID   int64 `gorm:"primaryKey;autoIncrement:false"`
	Echo string
}

// TableName 返回该测试模型使用的固定表名。
func (panicReturningRow) TableName() string { return "gorm_kb_accept_returning_panic" }

// TestConflictReturningRejectsInvalidDestinations 拒绝无效回填目标并避免 panic。
func TestConflictReturningRejectsInvalidDestinations(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		resetAcceptanceTables(t, db, &panicReturningRow{})
		for _, prebuilt := range []bool{false, true} {
			for _, tc := range []struct {
				name  string
				input func() interface{}
			}{
				{"nil-pointer", func() interface{} { v := []*panicReturningRow{nil}; return &v }},
				{"integer-map-key", func() interface{} { v := []map[int]interface{}{{}}; return &v }},
				{"different-struct", func() interface{} { v := []struct{ Other string }{{}}; return &v }},
				{"unsettable-array", func() interface{} { return [1]panicReturningRow{{ID: 17}} }},
			} {
				t.Run(fmt.Sprintf("%s/prebuilt=%t", tc.name, prebuilt), func(t *testing.T) {
					// Explicitly own the transaction so even the old implementation's
					// panic can be recovered and rolled back during the before test.
					tx := db.Begin()
					if tx.Error != nil {
						t.Fatal(tx.Error)
					}
					defer tx.Rollback()
					query := tx.Model(&panicReturningRow{}).Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{Columns: []clause.Column{{Name: "id"}}})
					if prebuilt {
						query = query.Raw("INSERT INTO gorm_kb_accept_returning_panic (id,echo) VALUES (17,'server') ON CONFLICT DO NOTHING RETURNING id")
					}
					var result *gorm.DB
					var panicked interface{}
					func() {
						defer func() { panicked = recover() }()
						result = query.Create(tc.input())
					}()
					if panicked != nil {
						t.Errorf("Create panicked: %v", panicked)
					} else if !errors.Is(result.Error, kingbase.ErrReturningMapping) {
						t.Errorf("invalid destination error=%v, want ErrReturningMapping", result.Error)
					}
					var count int64
					if err := tx.Model(&panicReturningRow{}).Count(&count).Error; err != nil || count != 0 {
						t.Errorf("invalid destination executed INSERT: rows=%d error=%v", count, err)
					}
					if err := tx.Rollback().Error; err != nil {
						t.Fatal(err)
					}
					if err := db.Model(&panicReturningRow{}).Count(&count).Error; err != nil || count != 0 {
						t.Fatalf("durable rows after invalid input: rows=%d error=%v", count, err)
					}
					if !t.Failed() {
						t.Log("ErrReturningMapping returned without panic or INSERT; database unchanged")
					}
				})
			}
		}
	})
}

// TestConflictReturningIncompatibleMapValueRollsBack 检查 map 值类型不兼容时回滚写入。
func TestConflictReturningIncompatibleMapValueRollsBack(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		resetAcceptanceTables(t, db, &panicReturningRow{})
		// Prebuilt SQL supports a typed map destination, but an integer result
		// cannot be assigned to string values without changing the contract.
		var result *gorm.DB
		var panicked interface{}
		func() {
			defer func() { panicked = recover() }()
			input := []map[string]string{{"echo": "client"}}
			result = db.Model(&panicReturningRow{}).Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{Columns: []clause.Column{{Name: "id"}}}).
				Raw("INSERT INTO gorm_kb_accept_returning_panic (id,echo) VALUES (17,'server') ON CONFLICT DO NOTHING RETURNING id").Create(&input)
		}()
		if panicked != nil {
			// The old default Create transaction does not recover reflection
			// panics. This case is run only after the scan checks are installed.
			t.Fatalf("incompatible map value panicked: %v", panicked)
		}
		if !errors.Is(result.Error, kingbase.ErrReturningMapping) {
			t.Fatalf("incompatible map value error=%v", result.Error)
		}
		var count int64
		if err := db.Model(&panicReturningRow{}).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("failed scan did not roll back default Create transaction: count=%d error=%v", count, err)
		}
		t.Log("incompatible map value returned ErrReturningMapping; default Create transaction rolled back the real INSERT")
	})
}
