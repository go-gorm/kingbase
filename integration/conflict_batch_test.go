// 冲突写入的批次边界、条件更新及 map 输入校验均在独立 schema 内实测。
package integration_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type conflictProduct struct {
	ID    uint
	Code  string `gorm:"size:32;unique"`
	Price int
	Lines []conflictLine `gorm:"foreignKey:ProductID"`
}

type conflictLine struct {
	ID        uint
	ProductID uint
	Label     string
}

func withConflictProducts(t *testing.T, db *gorm.DB, existing string, body func(*gorm.DB)) {
	t.Helper()
	withModelSchema(t, db, func(tx *gorm.DB) {
		if err := tx.Migrator().CreateTable(&conflictProduct{}, &conflictLine{}); err != nil {
			t.Fatal(err)
		}
		for i, code := range existing {
			if err := tx.Create(&conflictProduct{ID: uint(70 + i), Code: string(code), Price: 99}).Error; err != nil {
				t.Fatal(err)
			}
		}
		body(tx)
	})
}

func storedProducts(t *testing.T, tx *gorm.DB) []conflictProduct {
	t.Helper()
	var stored []conflictProduct
	if err := tx.Order("code").Find(&stored).Error; err != nil {
		t.Fatal(err)
	}
	return stored
}

func priceConflict(condition string) clause.OnConflict {
	c := clause.OnConflict{
		Columns:   []clause.Column{{Name: "code"}},
		DoUpdates: clause.AssignmentColumns([]string{"price"}),
	}
	if condition != "" {
		c.Where = clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: condition}}}
	}
	return c
}

// Recover here so the pre-fix run can also check the database and the next batch.
func tryConflictCreate(t *testing.T, create func() *gorm.DB) (result *gorm.DB) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("Create panicked: %v", p)
		}
	}()
	return create()
}

func TestConflictMapBatches(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, n := range []int{2, 3} {
			codes := "ABC"[:n]
			for _, tc := range []struct {
				name, existing string
				conflict       clause.OnConflict
				allColumns     bool
			}{
				{"insert", "", clause.OnConflict{DoNothing: true}, true},
				{"skip-first", "A", clause.OnConflict{DoNothing: true}, true},
				{"skip-all", codes, clause.OnConflict{DoNothing: true}, true},
				{"update-auto-id", "A", priceConflict(""), false},
				{"update-all-columns", "A", priceConflict(""), true},
				{"conditional", "A", priceConflict("1 = 0"), false},
			} {
				t.Run(fmt.Sprintf("%d/%s", n, tc.name), func(t *testing.T) {
					withConflictProducts(t, db, tc.existing, func(tx *gorm.DB) {
						input := make([]map[string]any, n)
						for i, code := range codes {
							input[i] = map[string]any{"code": string(code), "price": 10 * (i + 1)}
						}
						refs := append([]map[string]any(nil), input...)
						query := tx.Model(&conflictProduct{}).Clauses(tc.conflict)
						if tc.allColumns {
							// A real wildcard also returns columns outside the model.
							if err := tx.Exec("ALTER TABLE conflict_products ADD COLUMN stamp varchar(8) DEFAULT 'server'").Error; err != nil {
								t.Fatal(err)
							}
							query = query.Clauses(clause.Returning{})
						}
						result := tryConflictCreate(t, func() *gorm.DB { return query.CreateInBatches(&input, 2) })
						stored := storedProducts(t, tx)
						t.Logf("maps=%v stored=%+v", input, stored)
						if result == nil {
							return
						}
						if result.Error != nil || len(input) != n || len(stored) != n {
							t.Fatalf("rows=%d err=%v", result.RowsAffected, result.Error)
						}
						var affected int64
						for i, code := range codes {
							row, item := stored[i], input[i]
							refs[i]["alias"] = i
							if item["alias"] != i || item["code"] != string(code) || row.Code != string(code) {
								t.Fatalf("lost input or map reference at index %d: %v", i, item)
							}
							delete(refs[i], "alias")
							skipped := strings.ContainsRune(tc.existing, code) && (tc.conflict.DoNothing || len(tc.conflict.Where.Exprs) > 0)
							price := 10 * (i + 1)
							if skipped {
								if len(item) != 2 || item["price"] != price || row.Price != 99 {
									t.Fatalf("skipped input changed: %v stored=%+v", item, row)
								}
								continue
							}
							affected++
							wantFields := 3
							if tc.allColumns {
								wantFields++
								if item["stamp"] != "server" {
									t.Errorf("missing server default: %v", item)
								}
							}
							if len(item) != wantFields || row.ID == 0 || fmt.Sprint(item["id"]) != fmt.Sprint(row.ID) || row.Price != price || fmt.Sprint(item["price"]) != fmt.Sprint(price) {
								t.Fatalf("map %v does not match %+v", item, row)
							}
						}
						if result.RowsAffected != affected {
							t.Fatalf("affected=%d want=%d", result.RowsAffected, affected)
						}
						t.Logf("RowsAffected=%d", result.RowsAffected)
					})
				})
			}
		}
	})
}

func TestConditionalConflictReturning(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, tc := range []struct{ name, existing, condition, returned string }{
			{"skip-first", "A", "1 = 0", "B"},
			{"skip-last", "B", "1 = 0", "A"},
			{"skip-all", "AB", "1 = 0", ""},
			{"insert-both", "", "1 = 0", "AB"},
			{"update-and-insert", "A", "1 = 1", "AB"},
			{"skip-and-update", "AB", "excluded.price > 10", "B"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Observe the server result independently of GORM's Create scanner.
				withConflictProducts(t, db, tc.existing, func(tx *gorm.DB) {
					var returned []conflictProduct
					err := tx.Raw("INSERT INTO conflict_products (code,price) VALUES ('A',10),('B',20) ON CONFLICT (code) DO UPDATE SET price=excluded.price WHERE " + tc.condition + " RETURNING id,code").Scan(&returned).Error
					t.Logf("server RETURNING=%+v err=%v", returned, err)
					if err != nil || len(returned) != len(tc.returned) {
						t.Fatalf("expected codes %q", tc.returned)
					}
					for _, row := range returned {
						if !strings.Contains(tc.returned, row.Code) || row.ID == 0 {
							t.Fatalf("unexpected server result %+v", row)
						}
					}
				})
				for _, shape := range []string{"id", "all", "auto-with-associations"} {
					t.Run(shape, func(t *testing.T) {
						withConflictProducts(t, db, tc.existing, func(tx *gorm.DB) {
							input := []conflictProduct{{Code: "A", Price: 10}, {Code: "B", Price: 20}}
							query := tx.Clauses(priceConflict(tc.condition))
							switch shape {
							case "id":
								query = query.Clauses(clause.Returning{Columns: []clause.Column{{Name: "id"}}})
							case "all":
								query = query.Clauses(clause.Returning{})
							default:
								for i, row := range input {
									if strings.Contains(tc.returned, row.Code) {
										input[i].Lines = []conflictLine{{Label: row.Code}}
									}
								}
							}
							result := query.Create(&input)
							t.Logf("RowsAffected=%d input=%+v err=%v", result.RowsAffected, input, result.Error)
							if result.Error != nil || result.RowsAffected != int64(len(tc.returned)) || len(input) != 2 {
								t.Fatal("unexpected conditional create result")
							}
							stored := storedProducts(t, tx)
							t.Logf("stored=%+v", stored)
							if len(stored) != 2 {
								t.Fatalf("stored %d products", len(stored))
							}
							for i, row := range stored {
								code := "AB"[i : i+1]
								wantID, price := uint(0), 99
								if strings.Contains(tc.returned, code) {
									wantID, price = row.ID, 10*(i+1)
								}
								if input[i].Code != code || input[i].ID != wantID || input[i].Price != 10*(i+1) || row.Code != code || row.Price != price || row.ID == 0 {
									t.Errorf("index %d: want %s ID=%d stored price=%d", i, code, wantID, price)
								}
							}
							if shape == "auto-with-associations" {
								var lines []conflictLine
								if err := tx.Order("label").Find(&lines).Error; err != nil || len(lines) != len(tc.returned) {
									t.Fatalf("lines=%v err=%v", lines, err)
								}
								for i, line := range lines {
									code := tc.returned[i : i+1]
									if line.Label != code || line.ProductID != stored[strings.Index("AB", code)].ID {
										t.Errorf("wrong foreign key: %+v", line)
									}
								}
								t.Logf("lines=%+v", lines)
							}
						})
					})
				}
			})
		}
	})
}

func TestConflictMapCreateTypes(t *testing.T) {
	type namedMap map[string]any
	type namedSlice []map[string]any
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, tc := range []struct {
			name  string
			input any
		}{
			{"typed", &[]map[string]string{{"code": "B"}}},
			{"named-map", &[]namedMap{{"code": "B"}}},
			{"named-slice", &namedSlice{{"code": "B"}}},
			{"map-pointers", &[]*map[string]any{{"code": "B"}}},
			{"array", &[1]map[string]any{{"code": "B"}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				withConflictProducts(t, db, "A", func(tx *gorm.DB) {
					result := tryConflictCreate(t, func() *gorm.DB {
						return tx.Model(&conflictProduct{}).Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{Columns: []clause.Column{{Name: "id"}}}).Create(tc.input)
					})
					if result != nil {
						t.Logf("err=%v", result.Error)
						if !errors.Is(result.Error, kingbase.ErrReturningMapping) {
							t.Errorf("expected ErrReturningMapping")
						}
					}
					if stored := storedProducts(t, tx); len(stored) != 1 || stored[0].Code != "A" {
						t.Fatalf("invalid input wrote rows: %+v", stored)
					}
				})
			})
		}
		t.Run("standard", func(t *testing.T) {
			withConflictProducts(t, db, "A", func(tx *gorm.DB) {
				input := []map[string]any{{"code": "A"}, {"code": "B"}}
				result := tx.Model(&conflictProduct{}).Clauses(clause.OnConflict{DoNothing: true}).Create(&input)
				stored := storedProducts(t, tx)
				if result.Error != nil || result.RowsAffected != 1 || len(stored) != 2 || len(input) != 2 || input[0]["id"] != nil || fmt.Sprint(input[1]["id"]) != fmt.Sprint(stored[1].ID) {
					t.Fatalf("maps=%v stored=%+v affected=%d err=%v", input, stored, result.RowsAffected, result.Error)
				}
			})
		})
		t.Run("prebuilt-compatible", func(t *testing.T) {
			withConflictProducts(t, db, "A", func(tx *gorm.DB) {
				input := []map[string]string{{"code": "client"}}
				result := tx.Model(&conflictProduct{}).Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{Columns: []clause.Column{{Name: "code"}}}).
					Raw("INSERT INTO conflict_products (code) VALUES ('B') ON CONFLICT DO NOTHING RETURNING code").Create(&input)
				if result.Error != nil || result.RowsAffected != 1 || input[0]["code"] != "B" {
					t.Fatalf("typed prebuilt result=%v err=%v", input, result.Error)
				}
			})
		})
	})
}

// Single-batch CreateInBatches commits the default create transaction before
// copying the batch back. Read through the pool even if the copy panicked.
func TestConflictMapCommittedBatch(t *testing.T) {
	type item struct {
		ID   uint
		Code string `gorm:"size:32;uniqueIndex"`
	}
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		table := supplementalCommittedSchema(t, db) + ".items"
		if err := db.Table(table).Migrator().CreateTable(&item{}); err != nil {
			t.Fatal(err)
		}
		input := []map[string]any{{"code": "A"}, {"code": "B"}}
		result := tryConflictCreate(t, func() *gorm.DB {
			return db.Model(&item{}).Table(table).Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{}).CreateInBatches(&input, 2)
		})
		var stored []item
		if err := db.Table(table).Order("code").Find(&stored).Error; err != nil {
			t.Fatal(err)
		}
		t.Logf("after default transaction: maps=%v committed=%+v", input, stored)
		if result == nil {
			return
		}
		if result.Error != nil || result.RowsAffected != 2 || len(stored) != 2 || len(input) != 2 {
			t.Fatalf("rows=%d err=%v", result.RowsAffected, result.Error)
		}
		for i, row := range stored {
			if row.ID == 0 || row.Code != input[i]["code"] || fmt.Sprint(row.ID) != fmt.Sprint(input[i]["id"]) {
				t.Errorf("wrong committed identity at index %d", i)
			}
		}
	})
}

func TestConflictReturningRejectsUnstableKeys(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, name := range []string{"duplicate", "changed", "missing", "computed", "no-target", "prebuilt", "no-model"} {
			t.Run(name, func(t *testing.T) {
				withConflictProducts(t, db, "A", func(tx *gorm.DB) {
					query := tx.Model(&conflictProduct{})
					conflict := priceConflict("1 = 0")
					input := []map[string]any{{"code": "A", "price": 10}, {"code": "B", "price": 20}}
					switch name {
					case "duplicate":
						input[0]["code"] = "B"
					case "changed":
						conflict.DoUpdates = clause.Assignments(map[string]any{"code": "C"})
					case "missing":
						delete(input[1], "code")
					case "computed":
						input[1]["code"] = gorm.Expr("upper(?)", "b")
					case "no-target":
						conflict.Columns = nil
					case "prebuilt":
						query = query.Raw("INSERT INTO conflict_products (code) VALUES ('B') RETURNING id")
					case "no-model":
						query = tx.Table("conflict_products").Clauses(clause.Returning{})
						conflict = clause.OnConflict{DoNothing: true}
					}
					result := query.Clauses(conflict).Create(&input)
					t.Logf("err=%v", result.Error)
					if !errors.Is(result.Error, kingbase.ErrReturningMapping) || result.RowsAffected != 0 {
						t.Errorf("expected mapping error before INSERT, got rows=%d err=%v", result.RowsAffected, result.Error)
					}
					if stored := storedProducts(t, tx); len(stored) != 1 || stored[0].Code != "A" || stored[0].Price != 99 {
						t.Errorf("unsafe RETURNING wrote rows: %+v", stored)
					}
				})
			})
		}
	})
}

func TestConditionalConflictCompositeKey(t *testing.T) {
	type product struct {
		ID    uint
		Store int    `gorm:"uniqueIndex:store_code"`
		Code  string `gorm:"size:32;uniqueIndex:store_code"`
		Price int
	}
	runAcceptanceModes(t, &gorm.Config{PrepareStmt: true}, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			if err := tx.Migrator().CreateTable(&product{}); err != nil {
				t.Fatal(err)
			}
			seed := []product{{70, 1, "A", 99}, {71, 2, "A", 99}}
			if err := tx.Create(&seed).Error; err != nil {
				t.Fatal(err)
			}
			input := []product{{10, 1, "A", 10}, {20, 2, "A", 20}}
			conflict := priceConflict("excluded.price > 10")
			conflict.Columns = []clause.Column{{Name: "store"}, {Name: "code"}}
			result := tx.MapColumns(map[string]string{"server_id": "id"}).Clauses(conflict,
				clause.Returning{Columns: []clause.Column{{Name: "id", Alias: "server_id"}}}).Create(&input)
			var stored []product
			if err := tx.Order("store").Find(&stored).Error; err != nil {
				t.Fatal(err)
			}
			t.Logf("RowsAffected=%d input=%+v stored=%+v err=%v", result.RowsAffected, input, stored, result.Error)
			if result.Error != nil || result.RowsAffected != 1 || len(input) != 2 || input[0].ID != 10 || input[1].ID != 71 ||
				len(stored) != 2 || stored[0] != seed[0] || stored[1] != (product{71, 2, "A", 20}) {
				t.Fatal("returned ID did not match the composite conflict key")
			}
		})
	})
}
