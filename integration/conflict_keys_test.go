// 本文件包含冲突键规范化与自定义键回填边界测试。
package integration_test

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type returningStringKey struct {
	ID   string `gorm:"primaryKey;size:64"`
	Echo string
}

type unsafeReturningKey struct {
	ID   int64 `gorm:"primaryKey;autoIncrement:false"`
	Echo string
}

// TableName 返回该测试模型使用的固定表名。
func (unsafeReturningKey) TableName() string { return "gorm_kb_accept_unsafe_returning_keys" }

type unknownReturningID int64

// GormValue 构造自定义字段表达式，验证冲突键和回填边界。
func (id unknownReturningID) GormValue(context.Context, *gorm.DB) clause.Expr {
	return clause.Expr{SQL: "abs(?)", Vars: []interface{}{int64(id)}}
}

type unknownReturningKey struct {
	ID   unknownReturningID `gorm:"primaryKey;autoIncrement:false"`
	Echo string
}

// TestConflictReturningRejectsUnsafeMapping 拒绝不能可靠匹配输入行的回填。
func TestConflictReturningRejectsUnsafeMapping(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		// Use independent tables so each error is followed by a durable-state
		// query outside the failed default create transaction.
		withIndexSchemas(t, db, func(tx *gorm.DB, a, _ string) {
			table := a + ".unsafe_keys"
			if err := tx.Exec("CREATE TABLE ? (id bigint PRIMARY KEY,echo varchar(32) DEFAULT 'server')", clause.Table{Name: table}).Error; err != nil {
				t.Fatal(err)
			}
			conflict := clause.OnConflict{DoNothing: true}
			returning := clause.Returning{Columns: []clause.Column{{Name: "echo"}}}
			tests := []struct {
				name string
				run  func() *gorm.DB
			}{
				{"server-expression-key", func() *gorm.DB {
					return tx.Table(table).Omit("Echo").Clauses(conflict, returning).Create(&[]unknownReturningKey{{ID: 1}, {ID: 2}})
				}},
				{"missing-model", func() *gorm.DB {
					return tx.Table(table).Clauses(conflict, returning).Create(&[]map[string]interface{}{{"id": int64(1)}, {"id": int64(2)}})
				}},
				{"prebuilt-batch-sql", func() *gorm.DB {
					return tx.Table(table).Clauses(conflict, returning).Raw("INSERT INTO ? (id) VALUES (1),(2) ON CONFLICT DO NOTHING RETURNING echo", clause.Table{Name: table}).Create(&[]unsafeReturningKey{{ID: 1}, {ID: 2}})
				}},
			}
			for _, test := range tests {
				t.Run(test.name, func(t *testing.T) {
					result := test.run()
					if !errors.Is(result.Error, kingbase.ErrReturningMapping) {
						t.Fatalf("unsafe mapping not rejected: rows=%d err=%v", result.RowsAffected, result.Error)
					}
					var count int64
					if err := tx.Table(table).Count(&count).Error; err != nil || count != 0 {
						t.Fatalf("unsafe key wrote data: count=%d err=%v", count, err)
					}
				})
			}
		})
		// The ambiguity error occurs after RETURNING. Verify the ordinary
		// create transaction rolls it back, rather than treating RowsAffected
		// as a committed row count.
		model := unsafeReturningKey{}
		resetAcceptanceTables(t, db, &model)
		result := db.Omit("Echo").Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{Columns: []clause.Column{{Name: "echo"}}}).Create(&[]unsafeReturningKey{{ID: 2}, {ID: 2}})
		if !errors.Is(result.Error, kingbase.ErrReturningMapping) || !strings.Contains(result.Error.Error(), "ambiguous duplicate primary keys") {
			t.Fatalf("duplicate ambiguity was guessed: %v", result.Error)
		}
		var count int64
		if err := db.Model(&model).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("ambiguous default transaction persisted rows: %d err=%v", count, err)
		}
		keysOnly := []unsafeReturningKey{{ID: 3}, {ID: 3}}
		result = db.Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{Columns: []clause.Column{{Name: "id"}}}).Create(&keysOnly)
		if result.Error != nil || result.RowsAffected != 1 || keysOnly[0].ID != 3 || keysOnly[1].ID != 3 {
			t.Fatalf("literal primary-key-only duplicate failed: %+v rows=%d err=%v", keysOnly, result.RowsAffected, result.Error)
		}
		if err := db.Model(&model).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("primary-key-only rows: %d err=%v", count, err)
		}
	})
}

type returningCompositeKey struct {
	A    string `gorm:"primaryKey;size:64"`
	B    string `gorm:"primaryKey;size:64"`
	Echo string
}

var keyGormCalls, keyDriverCalls atomic.Int64

type returningGormID int64

// GormValue 构造自定义字段表达式，验证冲突键和回填边界。
func (id returningGormID) GormValue(context.Context, *gorm.DB) clause.Expr {
	keyGormCalls.Add(1)
	return clause.Expr{SQL: "?", Vars: []interface{}{int64(id) + 100}}
}

type returningGormKey struct {
	ID   returningGormID `gorm:"primaryKey;autoIncrement:false"`
	Echo string
}
type returningDriverID string

// GormDataType 声明自定义字段在 GORM 中的基础类型。
func (returningDriverID) GormDataType() string { return "string" }

// Value 提供自定义字段的驱动参数值或预期错误。
func (id returningDriverID) Value() (driver.Value, error) {
	keyDriverCalls.Add(1)
	return "db-" + string(id), nil
}

type returningDriverKey struct {
	ID   returningDriverID `gorm:"primaryKey;size:64"`
	Echo string
}
type returningIntegerKey struct {
	ID   int64 `gorm:"primaryKey;autoIncrement:false"`
	Echo string
}

// TestConflictReturningAdvancedKeys 检查自定义表达式等冲突键的回填边界。
func TestConflictReturningAdvancedKeys(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		withIndexSchemas(t, db, func(tx *gorm.DB, a, _ string) {
			conflict := clause.OnConflict{DoNothing: true}
			returning := clause.Returning{Columns: []clause.Column{{Name: "echo"}}}
			create := func(name, definition, seed string) string {
				t.Helper()
				table := a + "." + name
				if err := tx.Exec("CREATE TABLE ? ("+definition+")", clause.Table{Name: table}).Error; err != nil {
					t.Fatal(err)
				}
				if seed != "" {
					if err := tx.Exec("INSERT INTO ? "+seed, clause.Table{Name: table}).Error; err != nil {
						t.Fatal(err)
					}
				}
				return table
			}
			check := func(table, condition string, args ...interface{}) {
				t.Helper()
				var echo string
				if err := tx.Table(table).Select("echo").Where(condition, args...).Row().Scan(&echo); err != nil || echo != "server" {
					t.Fatalf("persisted new row: echo=%q err=%v", echo, err)
				}
			}
			t.Run("string", func(t *testing.T) {
				table := create("string_keys", "id varchar(64) PRIMARY KEY,echo varchar(32) DEFAULT 'server'", "(id,echo) VALUES ('old','existing')")
				input := []returningStringKey{{ID: "old"}, {ID: "new"}}
				result := tx.Table(table).Omit("Echo").Clauses(conflict, returning).Create(&input)
				if result.Error != nil || result.RowsAffected != 1 || len(input) != 2 || input[0].ID != "old" || input[0].Echo != "" || input[1].ID != "new" || input[1].Echo != "server" {
					t.Fatalf("string returning assigned wrong input: %+v rows=%d err=%v", input, result.RowsAffected, result.Error)
				}
				check(table, "id=?", "new")
			})
			t.Run("composite", func(t *testing.T) {
				table := create("composite_keys", "a varchar(64),b varchar(64),echo varchar(32) DEFAULT 'server',PRIMARY KEY(a,b)", "(a,b,echo) VALUES ('old','en','existing')")
				input := []returningCompositeKey{{A: "old", B: "en"}, {A: "new", B: "en"}}
				result := tx.Table(table).Omit("Echo").Clauses(conflict, returning).Create(&input)
				if result.Error != nil || result.RowsAffected != 1 || input[0].Echo != "" || input[1].Echo != "server" || input[1].A != "new" || input[1].B != "en" {
					t.Fatalf("composite returning assigned wrong input: %+v rows=%d err=%v", input, result.RowsAffected, result.Error)
				}
				check(table, "a=? AND b=?", "new", "en")
			})
			t.Run("gorm-valuer-once", func(t *testing.T) {
				table := create("gorm_keys", "id bigint PRIMARY KEY,echo varchar(32) DEFAULT 'server'", "(id,echo) VALUES (101,'existing')")
				keyGormCalls.Store(0)
				input := []returningGormKey{{ID: 1}, {ID: 2}}
				result := tx.Table(table).Omit("Echo").Clauses(conflict, returning).Create(&input)
				if result.Error != nil || result.RowsAffected != 1 || input[0].ID != 1 || input[0].Echo != "" || input[1].ID != 2 || input[1].Echo != "server" || keyGormCalls.Load() != 2 {
					t.Fatalf("GormValue key returning: %+v rows=%d calls=%d err=%v", input, result.RowsAffected, keyGormCalls.Load(), result.Error)
				}
				check(table, "id=?", 102)
			})
			t.Run("driver-valuer-once", func(t *testing.T) {
				table := create("driver_keys", "id varchar(64) PRIMARY KEY,echo varchar(32) DEFAULT 'server'", "(id,echo) VALUES ('db-old','existing')")
				keyDriverCalls.Store(0)
				input := []returningDriverKey{{ID: "old"}, {ID: "new"}}
				result := tx.Table(table).Omit("Echo").Clauses(conflict, returning).Create(&input)
				if result.Error != nil || result.RowsAffected != 1 || input[0].Echo != "" || input[1].Echo != "server" || keyDriverCalls.Load() != 2 {
					t.Fatalf("driver Value key returning: %+v rows=%d calls=%d err=%v", input, result.RowsAffected, keyDriverCalls.Load(), result.Error)
				}
				check(table, "id=?", "db-new")
			})
			t.Run("raw-expression-and-map-columns", func(t *testing.T) {
				table := create("raw_keys", "id bigint PRIMARY KEY,echo varchar(32) DEFAULT 'server'", "(id,echo) VALUES (1,'existing')")
				input := []returningIntegerKey{{ID: 1}, {ID: 2}}
				result := tx.Table(table).MapColumns(map[string]string{"server_echo": "echo"}).Omit("Echo").Clauses(conflict, clause.Returning{Columns: []clause.Column{{Name: "upper(echo)", Alias: "server_echo", Raw: true}}}).Create(&input)
				if result.Error != nil || result.RowsAffected != 1 || input[0].ID != 1 || input[0].Echo != "" || input[1].ID != 2 || input[1].Echo != "SERVER" {
					t.Fatalf("raw returning assigned wrong input: %+v rows=%d err=%v", input, result.RowsAffected, result.Error)
				}
				check(table, "id=?", 2)
			})
			t.Run("column-names-stable-under-mapping", func(t *testing.T) {
				table := create("mapped_column_keys", "id bigint PRIMARY KEY,echo varchar(32) DEFAULT 'server'", "(id,echo) VALUES (1,'existing')")
				input := []returningIntegerKey{{ID: 1}, {ID: 2}, {ID: 3}}
				// MapColumns maps each original SQL label once; an unused
				// source name must not remap an already mapped result.
				result := tx.Table(table).MapColumns(map[string]string{"server_echo": "echo", "echo": "id"}).Omit("Echo").Clauses(conflict, clause.Returning{Columns: []clause.Column{{Name: "upper(echo)", Alias: "server_echo", Raw: true}}}).Create(&input)
				if result.Error != nil || result.RowsAffected != 2 || input[0].ID != 1 || input[0].Echo != "" || input[1].ID != 2 || input[1].Echo != "SERVER" || input[2].ID != 3 || input[2].Echo != "SERVER" {
					t.Fatalf("column labels remapped more than once: %+v rows=%d err=%v", input, result.RowsAffected, result.Error)
				}
				check(table, "id=?", 2)
				check(table, "id=?", 3)
			})
			t.Run("map-composite-private-keys", func(t *testing.T) {
				table := create("map_keys", "a varchar(64),b varchar(64),echo varchar(32) DEFAULT 'server',PRIMARY KEY(a,b)", "(a,b,echo) VALUES ('old','en','existing')")
				input := []map[string]interface{}{{"a": "old", "b": "en"}, {"a": "new", "b": "en"}}
				result := tx.Table(table).Model(&returningCompositeKey{}).Omit("Echo").Clauses(conflict, returning).Create(&input)
				if result.Error != nil || result.RowsAffected != 1 || len(input) != 2 || input[0]["echo"] != nil || fmt.Sprint(input[1]["echo"]) != "server" {
					t.Fatalf("map composite returning: %v rows=%d err=%v", input, result.RowsAffected, result.Error)
				}
				for _, record := range input {
					for key := range record {
						if strings.HasPrefix(key, "__kb_returning_identity") {
							t.Fatalf("hidden identity leaked: %v", input)
						}
					}
				}
				check(table, "a=? AND b=?", "new", "en")
			})
			t.Run("tuple-encoding-and-batches", func(t *testing.T) {
				table := create("tuple_keys", "a varchar(64),b varchar(64),echo varchar(32) DEFAULT 'server',PRIMARY KEY(a,b)", "(a,b,echo) VALUES ('old','en','existing')")
				input := []returningCompositeKey{{A: "old", B: "en"}, {A: "a|b", B: "c"}, {A: "old", B: "en"}, {A: "a", B: "b|c"}}
				result := tx.Table(table).Omit("Echo").Clauses(conflict, returning).CreateInBatches(&input, 2)
				if result.Error != nil || result.RowsAffected != 2 || input[0].Echo != "" || input[2].Echo != "" || input[1].Echo != "server" || input[3].Echo != "server" {
					t.Fatalf("tuple/batch returning: %+v rows=%d err=%v", input, result.RowsAffected, result.Error)
				}
				check(table, "a=? AND b=?", "a|b", "c")
				check(table, "a=? AND b=?", "a", "b|c")
			})
			t.Run("composite-same-first-component", func(t *testing.T) {
				table := create("same_first_keys", "a varchar(64),b varchar(64),echo varchar(32) DEFAULT 'server',PRIMARY KEY(a,b)", "")
				input := []returningCompositeKey{{A: "same", B: "en"}, {A: "same", B: "zh"}}
				result := tx.Table(table).Omit("Echo").Clauses(conflict, returning).Create(&input)
				if result.Error != nil || result.RowsAffected != 2 || input[0].Echo != "server" || input[1].Echo != "server" {
					t.Fatalf("distinct tuple keys merged: %+v rows=%d err=%v", input, result.RowsAffected, result.Error)
				}
				check(table, "a=? AND b=?", "same", "en")
				check(table, "a=? AND b=?", "same", "zh")
			})
		})
	})
}
