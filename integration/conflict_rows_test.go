// 本文件包含忽略冲突写入时受影响行数的实库测试。
package integration_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type countedConflictValue struct {
	value string
	calls *atomic.Int64
}

// GormValue 构造自定义字段表达式，验证冲突键和回填边界。
func (v countedConflictValue) GormValue(context.Context, *gorm.DB) clause.Expr {
	v.calls.Add(1)
	return clause.Expr{SQL: "?", Vars: []interface{}{v.value}}
}

// TestDoNothingRowsAffectedVariants 检查不同忽略冲突写入方式的受影响行数。
func TestDoNothingRowsAffectedVariants(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		cases := []struct {
			name     string
			input    []acceptanceConstraint
			inserted int64
		}{
			{"all-generated", []acceptanceConstraint{{Code: "new-a", Score: 1}, {Code: "new-b", Score: 2}}, 2},
			{"all-explicit-new", []acceptanceConstraint{{ID: 100, Code: "new-a", Score: 1}, {ID: 101, Code: "new-b", Score: 2}}, 2},
			{"all-existing", []acceptanceConstraint{{ID: 11, Code: "old-a", Score: 1}, {ID: 12, Code: "old-b", Score: 2}}, 0},
			{"existing-then-generated", []acceptanceConstraint{{ID: 11, Code: "old-a", Score: 1}, {Code: "new-a", Score: 3}}, 1},
			{"generated-then-existing", []acceptanceConstraint{{Code: "new-a", Score: 3}, {ID: 11, Code: "old-a", Score: 1}}, 1},
			{"explicit-new-after-existing", []acceptanceConstraint{{ID: 11, Code: "old-a", Score: 1}, {ID: 100, Code: "new-a", Score: 3}}, 1},
			{"alternating", []acceptanceConstraint{{ID: 11, Code: "old-a", Score: 1}, {Code: "new-a", Score: 3}, {ID: 12, Code: "old-b", Score: 2}, {Code: "new-b", Score: 4}}, 2},
			{"duplicate-in-batch", []acceptanceConstraint{{Code: "new-a", Score: 3}, {Code: "new-a", Score: 3}}, 1},
			{"existing-by-unique-key", []acceptanceConstraint{{Code: "old-a", Score: 1}, {Code: "old-b", Score: 2}}, 0},
			{"explicit-new-and-generated", []acceptanceConstraint{{ID: 100, Code: "new-a", Score: 3}, {Code: "new-b", Score: 4}}, 2},
			{"zero-id-unique-conflict-and-new", []acceptanceConstraint{{Code: "old-a", Score: 99}, {Code: "new-a", Score: 3}}, 1},
			{"mixed-all-identity-kinds", []acceptanceConstraint{{ID: 11, Code: "old-a", Score: 1}, {ID: 100, Code: "new-a", Score: 3}, {Code: "old-b", Score: 99}, {Code: "new-b", Score: 4}}, 2},
		}
		for _, test := range cases {
			t.Run(test.name, func(t *testing.T) {
				resetAcceptanceTables(t, db, &acceptanceConstraint{})
				if err := db.Create(&[]acceptanceConstraint{{ID: 11, Code: "old-a", Score: 1}, {ID: 12, Code: "old-b", Score: 2}}).Error; err != nil {
					t.Fatal(err)
				}
				input := append([]acceptanceConstraint(nil), test.input...)
				result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&input)
				if result.Error != nil || result.RowsAffected != test.inserted {
					t.Fatalf("DoNothing count=%d want=%d err=%v", result.RowsAffected, test.inserted, result.Error)
				}
				var count int64
				if err := db.Model(&acceptanceConstraint{}).Count(&count).Error; err != nil || count != 2+test.inserted {
					t.Fatalf("stored count=%d want=%d err=%v", count, 2+test.inserted, err)
				}
				for i, row := range input {
					expected := test.input[i]
					if row.Code != expected.Code || row.Score != expected.Score || (expected.ID != 0 && row.ID != expected.ID) {
						t.Fatalf("DoNothing changed caller input: got=%+v want fields=%+v", row, expected)
					}
					if row.ID == 0 {
						continue
					}
					var stored acceptanceConstraint
					if err := db.First(&stored, row.ID).Error; err != nil || stored.Code != expected.Code || stored.Score != expected.Score {
						t.Fatalf("returned identity=%+v stored=%+v err=%v", row, stored, err)
					}
				}
			})
		}
		t.Run("map-valuers-evaluated-once", func(t *testing.T) {
			resetAcceptanceTables(t, db, &acceptanceConstraint{})
			var calls atomic.Int64
			input := []map[string]interface{}{{"code": countedConflictValue{"valuer-a", &calls}, "score": 1}, {"code": countedConflictValue{"valuer-b", &calls}, "score": 2}}
			result := db.Model(&acceptanceConstraint{}).Clauses(clause.OnConflict{DoNothing: true}).Create(&input)
			if result.Error != nil || result.RowsAffected != 2 {
				t.Fatalf("map conflict create: count=%d err=%v", result.RowsAffected, result.Error)
			}
			if calls.Load() != 2 {
				t.Fatalf("GormValue evaluated %d times want=2", calls.Load())
			}
			if len(input) != 2 {
				t.Fatalf("RETURNING appended maps instead of updating inputs: %v", input)
			}
			for i, code := range []string{"valuer-a", "valuer-b"} {
				var stored acceptanceConstraint
				if err := db.Where("code=?", code).First(&stored).Error; err != nil || stored.Score != i+1 || fmt.Sprint(input[i]["id"]) != fmt.Sprint(stored.ID) {
					t.Fatalf("map RETURNING identity mismatch: input=%v stored=%+v err=%v", input[i], stored, err)
				}
			}
		})
		t.Run("partial-returning-keeps-id-private", func(t *testing.T) {
			resetAcceptanceTables(t, db, &acceptanceConstraint{})
			if err := db.Create(&acceptanceConstraint{ID: 11, Code: "old", Score: 1}).Error; err != nil {
				t.Fatal(err)
			}
			input := []map[string]interface{}{{"code": "old", "score": 99}, {"code": "new", "score": gorm.Expr("40 + 2")}}
			result := db.Model(&acceptanceConstraint{}).Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{Columns: []clause.Column{{Name: "score"}}}).Create(&input)
			if result.Error != nil || result.RowsAffected != 1 || len(input) != 2 {
				t.Fatalf("partial map returning: %v rows=%d input=%v", result.Error, result.RowsAffected, input)
			}
			if _, exposed := input[0]["id"]; exposed {
				t.Fatal("hidden matching ID leaked to skipped map")
			}
			if _, exposed := input[1]["id"]; exposed {
				t.Fatal("unrequested matching ID leaked to new map")
			}
			if input[0]["score"] != 99 || fmt.Sprint(input[1]["score"]) != "42" {
				t.Fatalf("partial return assigned wrong input: %v", input)
			}
		})
		t.Run("mapped-alias-partial-returning", func(t *testing.T) {
			resetAcceptanceTables(t, db, &acceptanceConstraint{})
			if err := db.Create(&acceptanceConstraint{ID: 11, Code: "old", Score: 1}).Error; err != nil {
				t.Fatal(err)
			}
			input := []acceptanceConstraint{{Code: "old", Score: 99}, {Code: "42", Score: 2}}
			// An explicit result mapping requests that the returned code be
			// decoded into Score. It must not change the persisted score.
			result := db.MapColumns(map[string]string{"server_score": "score"}).Clauses(
				clause.OnConflict{DoNothing: true},
				clause.Returning{Columns: []clause.Column{{Name: "code", Alias: "server_score"}}},
			).Create(&input)
			if result.Error != nil || result.RowsAffected != 1 || len(input) != 2 {
				t.Fatalf("mapped partial returning: rows=%d err=%v input=%+v", result.RowsAffected, result.Error, input)
			}
			if input[0].ID != 0 || input[1].ID != 0 || input[0].Score != 99 || input[1].Score != 42 || input[1].Code != "42" {
				t.Fatalf("mapped alias not assigned to its input: %+v", input)
			}
			var stored acceptanceConstraint
			if err := db.Where("code=?", "42").First(&stored).Error; err != nil || stored.ID == 0 || stored.Score != 2 {
				t.Fatalf("mapped RETURNING changed stored values: %+v err=%v", stored, err)
			}
		})
		t.Run("returning-all-retains-standard-shape", func(t *testing.T) {
			resetAcceptanceTables(t, db, &acceptanceConstraint{})
			if err := db.Create(&acceptanceConstraint{ID: 11, Code: "old", Score: 1}).Error; err != nil {
				t.Fatal(err)
			}
			input := []acceptanceConstraint{{Code: "old", Score: 99}, {Code: "new", Score: 2}}
			result := db.Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{}).Create(&input)
			if result.Error != nil || result.RowsAffected != 1 || len(input) != 1 || input[0].ID == 0 || input[0].Code != "new" || input[0].Score != 2 {
				t.Fatalf("RETURNING * shape changed: input=%v rows=%d err=%v", input, result.RowsAffected, result.Error)
			}
		})
		t.Run("create-in-batches", func(t *testing.T) {
			resetAcceptanceTables(t, db, &acceptanceConstraint{})
			if err := db.Create(&[]acceptanceConstraint{{ID: 11, Code: "old-a", Score: 1}, {ID: 12, Code: "old-b", Score: 2}}).Error; err != nil {
				t.Fatal(err)
			}
			input := []acceptanceConstraint{{Code: "old-a", Score: 99}, {ID: 100, Code: "new-a", Score: 3}, {Code: "old-b", Score: 99}, {Code: "new-b", Score: 4}}
			result := db.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&input, 2)
			if result.Error != nil || result.RowsAffected != 2 || input[0].ID != 0 || input[2].ID != 0 || input[1].ID != 100 || input[3].ID == 0 {
				t.Fatalf("batched conflict identities: input=%v rows=%d err=%v", input, result.RowsAffected, result.Error)
			}
			for _, want := range []struct {
				index int
				code  string
				score int
			}{{1, "new-a", 3}, {3, "new-b", 4}} {
				var stored acceptanceConstraint
				if err := db.First(&stored, input[want.index].ID).Error; err != nil || stored.Code != want.code || stored.Score != want.score {
					t.Fatalf("batched identity wrong: %+v err=%v", stored, err)
				}
			}
		})
	})
}
