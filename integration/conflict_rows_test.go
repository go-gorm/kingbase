// 本文件包含忽略冲突写入时受影响行数的实库测试。
package integration_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kingbase.com/gokb"
)

// TestUpdateAllReturningCount compares the reported count with committed rows.
// A slice Save implicitly requests UpdateAll, even for a model with only an ID.
func TestUpdateAllReturningCount(t *testing.T) {
	type onlyID struct{ ID uint }
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		ns := supplementalCommittedSchema(t, db)
		table := ns + ".only_ids"
		if err := db.Table(table).Migrator().CreateTable(&onlyID{}); err != nil {
			t.Fatal(err)
		}
		reset := func(t *testing.T) {
			t.Helper()
			if err := db.Exec("DELETE FROM ?", clause.Table{Name: table}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Table(table).Create(&onlyID{ID: 11}).Error; err != nil {
				t.Fatal(err)
			}
		}
		stored := func(t *testing.T) []uint {
			t.Helper()
			var ids []uint
			if err := db.Table(table).Order("id").Pluck("id", &ids).Error; err != nil {
				t.Fatal(err)
			}
			return ids
		}
		t.Run("server", func(t *testing.T) {
			reset(t)
			var ids []uint
			sql := "INSERT INTO ? (id) VALUES (11),(12) ON CONFLICT (id) DO NOTHING RETURNING id"
			if err := db.Raw(sql, clause.Table{Name: table}).Scan(&ids).Error; err != nil {
				t.Fatal(err)
			}
			got := stored(t)
			t.Logf("server RETURNING=%v committed=%v", ids, got)
			if !slices.Equal(ids, []uint{12}) || !slices.Equal(got, []uint{11, 12}) {
				t.Fatal("unexpected server result")
			}
		})
		t.Run("final-clause", func(t *testing.T) {
			input := []onlyID{{11}, {12}}
			q := db.Session(&gorm.Session{DryRun: true}).Table(table).Save(&input)
			c, ok := q.Statement.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
			sql := q.Statement.SQL.String()
			t.Logf("UpdateAll=%t DoNothing=%t SQL=%s vars=%v", c.UpdateAll, c.DoNothing, sql, q.Statement.Vars)
			if q.Error != nil || !ok || !c.DoNothing || len(c.DoUpdates) != 0 || !strings.Contains(sql, "DO NOTHING RETURNING") {
				t.Fatalf("unexpected Save clause: %+v err=%v", c, q.Error)
			}
		})
		for _, tc := range []struct {
			name  string
			input []onlyID
			want  []uint
		}{
			{"skip-first", []onlyID{{11}, {12}}, []uint{11, 12}},
			{"skip-last", []onlyID{{12}, {11}}, []uint{11, 12}},
			{"skip-all", []onlyID{{11}, {11}}, []uint{11}},
			{"insert-all", []onlyID{{12}, {13}}, []uint{11, 12, 13}},
			{"duplicate", []onlyID{{12}, {12}}, []uint{11, 12}},
		} {
			for _, api := range []string{"do-nothing", "update-all", "save", "generic"} {
				t.Run(tc.name+"/"+api, func(t *testing.T) {
					reset(t)
					input := slices.Clone(tc.input)
					var affected int64
					conflict := clause.OnConflict{UpdateAll: true}
					if api == "generic" {
						info := gorm.WithResult()
						err := gorm.G[onlyID](db, info, conflict).Table(table).CreateInBatches(context.Background(), &input, len(input))
						if err != nil || info.Error != nil {
							t.Fatalf("generic: err=%v result=%v", err, info.Error)
						}
						affected = info.RowsAffected
					} else {
						q := db.Table(table)
						switch api {
						case "do-nothing":
							q = q.Clauses(clause.OnConflict{DoNothing: true}).Create(&input)
						case "update-all":
							q = q.Clauses(conflict).Create(&input)
						case "save":
							q = q.Save(&input)
						}
						if q.Error != nil {
							t.Fatal(q.Error)
						}
						affected = q.RowsAffected
					}
					got := stored(t)
					t.Logf("input=%v RowsAffected=%d committed=%v", input, affected, got)
					if !slices.Equal(got, tc.want) || !slices.Equal(input, tc.input) || affected != int64(len(got)-1) {
						t.Fatalf("expected unchanged input %v, stored %v and %d new rows", tc.input, tc.want, len(tc.want)-1)
					}
				})
			}
		}
		for _, api := range []string{"traditional", "generic", "generic-do-nothing"} {
			t.Run("three-batches/"+api, func(t *testing.T) {
				reset(t)
				// New IDs per batch: 12, 13, then none. The last batch
				// must not overwrite the accumulated result with zero.
				want := []onlyID{{11}, {12}, {13}, {12}, {11}, {13}}
				input := slices.Clone(want)
				conflict := clause.OnConflict{UpdateAll: true}
				var affected int64
				if api == "traditional" {
					q := db.Table(table).Clauses(conflict).CreateInBatches(&input, 2)
					if q.Error != nil {
						t.Fatal(q.Error)
					}
					affected = q.RowsAffected
				} else {
					if api == "generic-do-nothing" {
						conflict = clause.OnConflict{DoNothing: true}
					}
					info := gorm.WithResult()
					q := gorm.G[onlyID](db, info, conflict).Table(table)
					err := q.CreateInBatches(context.Background(), &input, 2)
					t.Logf("first call: err=%v result.error=%v RowsAffected=%d committed=%v", err, info.Error, info.RowsAffected, stored(t))
					if err != nil || info.Error != nil {
						t.Fatalf("generic: err=%v result=%v", err, info.Error)
					}
					affected = info.RowsAffected
					// Repeating this operation now conflicts on every row.
					if err := q.CreateInBatches(context.Background(), &input, 2); err != nil || info.Error != nil || info.RowsAffected != 0 {
						t.Fatalf("result not reset: err=%v result=%+v", err, info)
					}
				}
				got := stored(t)
				t.Logf("input=%v RowsAffected=%d committed=%v", input, affected, got)
				if affected != 2 || !slices.Equal(got, []uint{11, 12, 13}) || !slices.Equal(input, want) {
					t.Fatal("batch count or input mismatch")
				}
			})
		}
		t.Run("second-batch-error", func(t *testing.T) {
			name := ns + ".checked_ids"
			if err := db.Exec("CREATE TABLE ? (id bigint PRIMARY KEY CHECK (id < 90))", clause.Table{Name: name}).Error; err != nil {
				t.Fatal(err)
			}
			input := []onlyID{{11}, {12}, {13}, {99}}
			info := gorm.WithResult()
			err := gorm.G[onlyID](db, info, clause.OnConflict{UpdateAll: true}).Table(name).CreateInBatches(context.Background(), &input, 2)
			var server *gokb.Error
			if !errors.As(err, &server) || string(server.Code) != "23514" || !errors.Is(info.Error, server) {
				t.Fatalf("lost check violation: err=%v result=%v", err, info.Error)
			}
			var count int64
			if err := db.Table(name).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("rollback: count=%d err=%v", count, err)
			}
			t.Logf("second batch SQLSTATE=%s committed=%d", server.Code, count)
		})
		t.Run("returning-all", func(t *testing.T) {
			reset(t)
			input := []onlyID{{11}, {12}}
			q := db.Table(table).Clauses(clause.OnConflict{UpdateAll: true}, clause.Returning{}).Create(&input)
			if q.Error != nil || q.RowsAffected != 1 || !slices.Equal(input, []onlyID{{12}}) || !slices.Equal(stored(t), []uint{11, 12}) {
				t.Fatalf("RETURNING *: rows=%d returned=%v err=%v", q.RowsAffected, input, q.Error)
			}
		})
		t.Run("generated-id", func(t *testing.T) {
			reset(t)
			input := []onlyID{{11}, {}}
			q := db.Table(table).Save(&input)
			got := stored(t)
			t.Logf("input=%v RowsAffected=%d committed=%v", input, q.RowsAffected, got)
			if q.Error != nil || q.RowsAffected != 1 || len(input) != 2 || input[0].ID != 11 || input[1].ID == 0 || input[1].ID == 11 || len(got) != 2 || !slices.Contains(got, input[1].ID) || !slices.Contains(got, uint(11)) {
				t.Fatalf("generated ID assigned to wrong row: %v", q.Error)
			}
		})
	})
}

func TestUpdateAllReturningSelection(t *testing.T) {
	type item struct {
		ID    uint
		Score int
	}
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, tc := range []string{"select-id", "update", "update-returning-all"} {
			t.Run(tc, func(t *testing.T) {
				withModelSchema(t, db, func(tx *gorm.DB) {
					if err := tx.Migrator().CreateTable(&item{}); err != nil {
						t.Fatal(err)
					}
					if err := tx.Create(&item{11, 90}).Error; err != nil {
						t.Fatal(err)
					}
					input := []item{{11, 10}, {12, 20}}
					want, count := slices.Clone(input), int64(2)
					q := tx.Clauses(clause.OnConflict{UpdateAll: true})
					switch tc {
					case "select-id":
						q = q.Select("ID")
						want, count = []item{{11, 90}, {12, 0}}, 1
					case "update-returning-all":
						q = q.Clauses(clause.Returning{})
					}
					result := q.Create(&input)
					var got []item
					if err := tx.Order("id").Find(&got).Error; err != nil {
						t.Fatal(err)
					}
					t.Logf("input=%v RowsAffected=%d stored=%v", input, result.RowsAffected, got)
					if result.Error != nil || count != result.RowsAffected || !slices.Equal(want, got) || !slices.Equal(input, []item{{11, 10}, {12, 20}}) {
						t.Fatalf("unexpected UpdateAll outcome: %v", result.Error)
					}
				})
			})
		}
		t.Run("valuer-once", func(t *testing.T) {
			withModelSchema(t, db, func(tx *gorm.DB) {
				if err := tx.Migrator().CreateTable(&returningGormKey{}); err != nil {
					t.Fatal(err)
				}
				if err := tx.Create(&returningGormKey{ID: 11}).Error; err != nil {
					t.Fatal(err)
				}
				// returningGormID binds id+100. The skipped input must keep 11.
				input := []returningGormKey{{ID: 11}, {ID: 12}}
				keyGormCalls.Store(0)
				conversions := 0
				q := tx.Session(&gorm.Session{NowFunc: func() time.Time {
					conversions++
					return time.Now()
				}}).Select("ID").Clauses(clause.OnConflict{UpdateAll: true}, clause.Returning{Columns: []clause.Column{{Name: "id"}}}).Create(&input)
				t.Logf("input=%v RowsAffected=%d NowFunc=%d GormValue=%d", input, q.RowsAffected, conversions, keyGormCalls.Load())
				if q.Error != nil || q.RowsAffected != 1 || conversions != 1 || keyGormCalls.Load() != 2 || len(input) != 2 || input[0].ID != 11 || input[1].ID != 112 {
					t.Fatalf("unexpected value conversion or scan: %v", q.Error)
				}
			})
		})
	})
}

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
