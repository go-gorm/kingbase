// 本文件包含空字段批量写入的拒绝、回填及行数测试。
package integration_test

import (
	"errors"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type emptyBatchRow struct {
	ID uint `gorm:"primaryKey"`
}

// TableName 返回该测试模型使用的固定表名。
func (emptyBatchRow) TableName() string { return "gorm_kb_accept_empty_batch_values" }

// TestEmptyBatchValues 检查空字段批量写入及生成值回填。
func TestEmptyBatchValues(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		maps := func() interface{} { return []map[string]interface{}{{}, {}} }
		mapPointer := func() interface{} {
			input := []map[string]interface{}{{}, {}}
			return &input
		}
		threeMaps := func() interface{} { return []map[string]interface{}{{}, {}, {}} }
		rows := func() interface{} { return &[]emptyBatchRow{{}, {}} }
		withValues := func() interface{} { return []map[string]interface{}{{"echo": "one"}, {"echo": "two"}} }
		for _, tc := range []struct {
			name             string
			input            func() interface{}
			batchSize        int
			wantError        error
			wantRows         int64
			withoutReturning bool
		}{
			{"maps_value", maps, 0, gorm.ErrInvalidData, 0, false},
			{"maps_pointer", mapPointer, 0, gorm.ErrInvalidData, 0, false},
			{"nil_maps", func() interface{} { return []map[string]interface{}{nil, nil} }, 0, gorm.ErrInvalidData, 0, false},
			{"no_model", maps, 0, gorm.ErrInvalidData, 0, false},
			{"no_model_returning", maps, 0, gorm.ErrInvalidData, 0, false},
			{"structs", rows, 0, gorm.ErrInvalidData, 0, false},
			{"struct_pointers", func() interface{} { return &[]*emptyBatchRow{{}, {}} }, 0, gorm.ErrInvalidData, 0, false},
			{"struct_array", func() interface{} { return &[2]emptyBatchRow{} }, 0, gorm.ErrInvalidData, 0, false},
			{"omit_maps", withValues, 0, gorm.ErrInvalidData, 0, false},
			{"select_maps", withValues, 0, gorm.ErrInvalidData, 0, false},
			{"omit_structs", func() interface{} { return &[]emptyBatchRow{{ID: 101}, {ID: 102}} }, 0, gorm.ErrInvalidData, 0, false},
			{"do_nothing_maps", maps, 0, gorm.ErrInvalidData, 0, false},
			{"do_nothing_structs", rows, 0, gorm.ErrInvalidData, 0, false},
			{"batches_of_two", threeMaps, 2, gorm.ErrInvalidData, 0, false},
			{"no_default_transaction", maps, 0, gorm.ErrInvalidData, 0, false},
			{"configured_batch_size", threeMaps, 0, gorm.ErrInvalidData, 0, false},
			{"without_returning", maps, 0, gorm.ErrInvalidData, 0, true},
			{"single_map", func() interface{} { return map[string]interface{}{} }, 0, nil, 1, false},
			{"single_map_slice", func() interface{} { return []map[string]interface{}{{}} }, 0, nil, 1, false},
			{"single_struct", func() interface{} { return &emptyBatchRow{} }, 0, nil, 1, false},
			{"single_struct_slice", func() interface{} { return &[]emptyBatchRow{{}} }, 0, nil, 1, false},
			{"single_no_model", func() interface{} { return map[string]interface{}{} }, 0, nil, 1, false},
			{"batches_of_one", threeMaps, 1, nil, 3, false},
			{"ordinary_maps", withValues, 0, nil, 2, false},
			{"mixed_maps", func() interface{} { return []map[string]interface{}{{}, {"echo": "two"}} }, 0, nil, 2, false},
			{"explicit_ids", func() interface{} { return &[]emptyBatchRow{{ID: 101}, {ID: 102}} }, 0, nil, 2, false},
			{"do_nothing_partial", maps, 0, nil, 2, false},
			{"ordinary_batches", func() interface{} {
				return []map[string]interface{}{{"echo": "one"}, {"echo": "two"}, {"echo": "three"}}
			}, 2, nil, 3, false},
			{"empty_map_slice", func() interface{} { return []map[string]interface{}{} }, 0, gorm.ErrEmptySlice, 0, false},
			{"empty_struct_slice", func() interface{} { return &[]emptyBatchRow{} }, 0, gorm.ErrEmptySlice, 0, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resetAcceptanceTables(t, db, &emptyBatchRow{})
				if err := db.Exec("ALTER TABLE ? ADD COLUMN echo varchar(32) DEFAULT 'server'", clause.Table{Name: (emptyBatchRow{}).TableName()}).Error; err != nil {
					t.Fatal(err)
				}
				base := db
				if tc.withoutReturning {
					pool, err := db.DB()
					if err != nil {
						t.Fatal(err)
					}
					base, err = gorm.Open(kingbase.New(kingbase.Config{Conn: pool, Mode: mode.mode, WithoutReturning: true}), &gorm.Config{DisableAutomaticPing: true})
					if err != nil {
						t.Fatal(err)
					}
				}
				query := base.Model(&emptyBatchRow{})
				switch tc.name {
				case "no_model", "single_no_model":
					query = base.Table((emptyBatchRow{}).TableName())
				case "no_model_returning":
					query = base.Table((emptyBatchRow{}).TableName()).Clauses(clause.Returning{})
				case "omit_maps":
					query = query.Omit("echo")
				case "select_maps":
					query = query.Select("id")
				case "omit_structs":
					query = query.Omit("id")
				case "do_nothing_maps", "do_nothing_structs":
					query = query.Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{})
				case "do_nothing_partial":
					query = query.Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{Columns: []clause.Column{{Name: "id"}}})
				case "no_default_transaction":
					query = query.Session(&gorm.Session{SkipDefaultTransaction: true})
				case "configured_batch_size":
					query = query.Session(&gorm.Session{CreateBatchSize: 2})
				}
				input := tc.input()
				var result *gorm.DB
				if tc.batchSize > 0 {
					result = query.CreateInBatches(input, tc.batchSize)
				} else {
					result = query.Create(input)
				}
				if tc.wantError == nil {
					if result.Error != nil {
						t.Errorf("unexpected create error: %v", result.Error)
					}
				} else if !errors.Is(result.Error, tc.wantError) {
					t.Errorf("create error=%v, want errors.Is(...,%v)", result.Error, tc.wantError)
				}
				var count int64
				if err := db.Table((emptyBatchRow{}).TableName()).Count(&count).Error; err != nil {
					t.Fatal(err)
				}
				if count != tc.wantRows || result.RowsAffected != tc.wantRows {
					t.Errorf("actual rows=%d RowsAffected=%d, want %d", count, result.RowsAffected, tc.wantRows)
				}
				if tc.wantRows > 0 && tc.name != "ordinary_maps" && tc.name != "mixed_maps" && tc.name != "ordinary_batches" {
					var defaults int64
					if err := db.Table((emptyBatchRow{}).TableName()).Where("echo = ?", "server").Count(&defaults).Error; err != nil || defaults != tc.wantRows {
						t.Errorf("server default rows=%d error=%v, want %d", defaults, err, tc.wantRows)
					}
				}
				t.Logf("error=%v RowsAffected=%d actual_rows=%d input=%#v", result.Error, result.RowsAffected, count, input)
			})
		}
	})
}
