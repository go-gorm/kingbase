// 本文件包含GORM v1.31.2 版本的查询、回填和迁移兼容测试。
package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kingbase.com/gokb"
)

type upgrade1312Row struct {
	ID   uint   `gorm:"primaryKey"`
	Name string `gorm:"size:64"`
}

// TableName 返回该测试模型使用的固定表名。
func (upgrade1312Row) TableName() string { return "gorm_kb_accept_upgrade_1312" }

type upgrade1312Initial struct {
	ID     uint    `gorm:"primaryKey;autoIncrement:false"`
	Amount float64 `gorm:"precision:8;scale:2;default:0"`
}

// TableName 返回该测试模型使用的固定表名。
func (upgrade1312Initial) TableName() string { return "gorm_kb_accept_upgrade_precision" }

type upgrade1312Evolved struct {
	ID     uint    `gorm:"primaryKey;autoIncrement:false"`
	Amount float64 `gorm:"precision:12;scale:4;default:0"`
}

// TableName 返回该测试模型使用的固定表名。
func (upgrade1312Evolved) TableName() string { return "gorm_kb_accept_upgrade_precision" }

// TestGORM1312Behavior 检查 GORM v1.31.2 的查询、回填和迁移兼容行为。
func TestGORM1312Behavior(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		ctx := context.Background()
		t.Run("generic-model-inference", func(t *testing.T) {
			resetAcceptanceTables(t, db, &upgrade1312Row{})
			if err := db.Create(&[]upgrade1312Row{{ID: 11, Name: "Alpha"}, {ID: 22, Name: "Beta"}}).Error; err != nil {
				t.Fatal(err)
			}
			var name string
			row := gorm.G[upgrade1312Row](db).Select("name").Where("id=?", 11).Row(ctx)
			if row == nil {
				t.Fatal("generic Row did not infer its model")
			}
			if err := row.Scan(&name); err != nil || name != "Alpha" {
				t.Fatalf("inferred Row name=%q err=%v", name, err)
			}
			// Use the documented struct T. Pointer T produces a nil Model in
			// upstream v1.31.2; that separate core boundary is recorded in the
			// upgrade evidence rather than counted as supported inference.
			rows, err := gorm.G[upgrade1312Row](db).Select("name").Order("id").Rows(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var names []string
			for rows.Next() {
				var v string
				if err := rows.Scan(&v); err != nil {
					t.Fatal(err)
				}
				names = append(names, v)
			}
			if err := rows.Err(); err != nil || !reflect.DeepEqual(names, []string{"Alpha", "Beta"}) {
				t.Fatalf("inferred Rows=%v err=%v", names, err)
			}
		})
		for _, maps := range []bool{false, true} {
			t.Run(fmt.Sprintf("batch-returning-all/map=%t", maps), func(t *testing.T) {
				resetAcceptanceTables(t, db, &upgrade1312Row{})
				input := []upgrade1312Row{{Name: "Alpha"}, {Name: "Beta"}, {Name: "Gamma"}}
				mapInput := []map[string]interface{}{{"name": "Alpha"}, {"name": "Beta"}, {"name": "Gamma"}}
				var result *gorm.DB
				if maps {
					result = db.Model(&upgrade1312Row{}).Clauses(clause.Returning{}).CreateInBatches(&mapInput, 2)
				} else {
					result = db.Clauses(clause.Returning{}).CreateInBatches(&input, 2)
				}
				if result.Error != nil || result.RowsAffected != 3 || len(input) != 3 || len(mapInput) != 3 {
					t.Fatalf("batch returning rows=%d err=%v input=%v maps=%v", result.RowsAffected, result.Error, input, mapInput)
				}
				seen := map[uint]bool{}
				for i, want := range []string{"Alpha", "Beta", "Gamma"} {
					var stored upgrade1312Row
					if err := db.Where("name=?", want).First(&stored).Error; err != nil {
						t.Fatal(err)
					}
					if stored.ID == 0 || seen[stored.ID] {
						t.Fatalf("invalid identity: %+v", stored)
					}
					seen[stored.ID] = true
					if maps {
						if fmt.Sprint(mapInput[i]["id"]) != fmt.Sprint(stored.ID) || mapInput[i]["name"] != want || len(mapInput[i]) != 2 {
							t.Fatalf("map returning=%v stored=%+v", mapInput, stored)
						}
					} else if input[i].ID != stored.ID || input[i].Name != want {
						t.Fatalf("struct returning=%+v stored=%+v", input, stored)
					}
				}
			})
		}
		t.Run("named-slice-in-parentheses", func(t *testing.T) {
			resetAcceptanceTables(t, db, &upgrade1312Row{})
			if err := db.Create(&[]upgrade1312Row{{ID: 11, Name: "Alpha"}, {ID: 22, Name: "Beta"}, {ID: 33, Name: "Gamma"}}).Error; err != nil {
				t.Fatal(err)
			}
			for _, ids := range [][]uint{{11, 33}, {}} {
				var got []upgrade1312Row
				if err := db.Where("id IN (@ids)", sql.Named("ids", ids)).Order("id").Find(&got).Error; err != nil {
					t.Fatal(err)
				}
				if len(got) != len(ids) {
					t.Fatalf("named IN got=%+v want=%v", got, ids)
				}
				for i, id := range ids {
					if got[i].ID != id {
						t.Fatalf("named IN got=%+v want=%v", got, ids)
					}
				}
			}
		})
		t.Run("with-result-error-and-reset", func(t *testing.T) {
			resetAcceptanceTables(t, db, &upgrade1312Row{})
			if err := db.Create(&upgrade1312Row{ID: 11, Name: "Alpha"}).Error; err != nil {
				t.Fatal(err)
			}
			result := gorm.WithResult()
			rows, err := gorm.G[upgrade1312Row](db, result).Find(ctx)
			if err != nil || len(rows) != 1 || result.RowsAffected != 1 || result.Error != nil {
				t.Fatalf("first result=%+v err=%v", result, err)
			}
			_, err = gorm.G[upgrade1312Row](db, result).Where("missing_1312_result_column=?", 1).Find(ctx)
			var server *gokb.Error
			if !errors.As(err, &server) || string(server.Code) != "42703" || result.Error != err || result.RowsAffected != 0 {
				t.Fatalf("WithResult lost failure: result=%+v err=%v", result, err)
			}
			rows, err = gorm.G[upgrade1312Row](db, result).Find(ctx)
			if err != nil || len(rows) != 1 || result.Error != nil || result.RowsAffected != 1 {
				t.Fatalf("result did not reset: %+v err=%v", result, err)
			}
		})
		t.Run("precision-change-with-same-default", func(t *testing.T) {
			resetAcceptanceTables(t, db, &upgrade1312Initial{})
			if err := db.Create(&upgrade1312Initial{ID: 1, Amount: 12.34}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&upgrade1312Evolved{}); err != nil {
				t.Fatal(err)
			}
			columns, err := db.Migrator().ColumnTypes(&upgrade1312Evolved{})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, column := range columns {
				if column.Name() == "amount" {
					p, s, ok := column.DecimalSize()
					if !ok || p != 12 || s != 4 {
						t.Fatalf("precision=%d/%d known=%t want=12/4", p, s, ok)
					}
					found = true
				}
			}
			if !found {
				t.Fatal("amount metadata missing")
			}
			var stored upgrade1312Evolved
			if err := db.First(&stored, 1).Error; err != nil || stored.Amount != 12.34 {
				t.Fatalf("migration lost data: %+v err=%v", stored, err)
			}
			if err := db.AutoMigrate(&upgrade1312Evolved{}); err != nil {
				t.Fatal(err)
			}
		})
	})
}
