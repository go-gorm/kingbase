// 本文件提供类型测试夹具，检查模型迁移、列定义和每种字段的增删改查。
package integration_test

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"kingbase.com/gokb"
)

// typeCRUDCase 描述字段类型、模型标签、输入值和数据库预期，不使用原生 SQL 建表。
type typeCRUDCase struct {
	name      string
	tag       string
	initial   interface{}
	updated   interface{}
	wantType  string
	wantState string
	normalize func(interface{}) interface{}
	// match 用于浮点数或时间等不能直接按内存表示比较的字段。
	match func(interface{}, interface{}) bool
}

// runTypeCRUDCases 为每个类型创建独立事务和 schema，执行后回滚并检查清理结果。
func runTypeCRUDCases(t *testing.T, cases func(acceptanceMode) []typeCRUDCase) {
	t.Helper()
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		for _, tc := range cases(mode) {
			t.Run(tc.name, func(t *testing.T) {
				withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
					if err := tx.Exec("SET LOCAL search_path TO ?", clause.Table{Name: ns}).Error; err != nil {
						t.Fatal(err)
					}
					checkTypeCRUD(t, tx, tc)
				})
			})
		}
	})
}

// typeCRUDModel 根据真实 Go 类型和 gorm 标签构造模型，保留正常的 GORM 模型解析路径。
func typeCRUDModel(tc typeCRUDCase) reflect.Type {
	return reflect.StructOf([]reflect.StructField{
		{Name: "ID", Type: reflect.TypeOf(int64(0)), Tag: `gorm:"primaryKey;autoIncrement:false"`},
		{Name: "Value", Type: reflect.TypeOf(tc.initial), Tag: reflect.StructTag(fmt.Sprintf("gorm:%q", tc.tag))},
	})
}

// checkTypeCRUD 按迁移、插入、查询、更新、复查、删除、删除后查询逐项断言。
func checkTypeCRUD(t *testing.T, db *gorm.DB, tc typeCRUDCase) {
	t.Helper()
	modelType := typeCRUDModel(tc)
	model := reflect.New(modelType).Interface()
	table := "type_crud_values"
	if !t.Run("AutoMigrate", func(t *testing.T) {
		err := db.Table(table).AutoMigrate(model)
		if tc.wantState != "" {
			var server *gokb.Error
			if !errors.As(err, &server) || string(server.Code) != tc.wantState {
				t.Fatalf("type tag %q: error=%v, want SQLSTATE %s", tc.tag, err, tc.wantState)
			}
			return
		}
		if err != nil {
			t.Fatalf("type tag %q: AutoMigrate: %v", tc.tag, err)
		}
	}) || tc.wantState != "" {
		return
	}
	if !t.Run("ColumnDefinition", func(t *testing.T) {
		var actual string
		err := db.Raw("SELECT pg_catalog.format_type(a.atttypid,a.atttypmod) FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid=a.attrelid JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=CURRENT_SCHEMA() AND c.relname=? AND a.attname='value' AND a.attnum>0", table).Row().Scan(&actual)
		if err != nil || actual != tc.wantType {
			t.Fatalf("column type=%q, want %q, error=%v", actual, tc.wantType, err)
		}
	}) {
		return
	}
	row := reflect.New(modelType)
	row.Elem().FieldByName("ID").SetInt(1)
	row.Elem().FieldByName("Value").Set(reflect.ValueOf(tc.initial))
	if !t.Run("Create", func(t *testing.T) {
		r := db.Table(table).Create(row.Interface())
		if r.Error != nil || r.RowsAffected != 1 {
			t.Fatalf("Create rows=%d, error=%v", r.RowsAffected, r.Error)
		}
	}) {
		return
	}
	if !t.Run("Read", func(t *testing.T) { assertTypeCRUDValue(t, db, table, modelType, tc, tc.initial) }) {
		return
	}
	if !t.Run("Update", func(t *testing.T) {
		// 显式选择字段，写入 false、0、NULL，同时保留模型字段的 serializer 处理。
		update := reflect.New(modelType)
		update.Elem().FieldByName("Value").Set(reflect.ValueOf(tc.updated))
		r := db.Table(table).Model(model).Where("id = ?", 1).Select("Value").Updates(update.Interface())
		if r.Error != nil || r.RowsAffected != 1 {
			t.Fatalf("Update rows=%d, error=%v", r.RowsAffected, r.Error)
		}
	}) {
		return
	}
	if !t.Run("ReadAfterUpdate", func(t *testing.T) { assertTypeCRUDValue(t, db, table, modelType, tc, tc.updated) }) {
		return
	}
	if !t.Run("Delete", func(t *testing.T) {
		r := db.Table(table).Where("id = ?", 1).Delete(model)
		if r.Error != nil || r.RowsAffected != 1 {
			t.Fatalf("Delete rows=%d, error=%v", r.RowsAffected, r.Error)
		}
	}) {
		return
	}
	t.Run("ReadAfterDelete", func(t *testing.T) {
		err := db.Table(table).First(reflect.New(modelType).Interface(), 1).Error
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("query deleted row: %v, want ErrRecordNotFound", err)
		}
		var count int64
		if err := db.Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("remaining rows=%d, error=%v", count, err)
		}
	})
}

// assertTypeCRUDValue 使用全新目标对象读取，防止残留主键、指针或可空字段影响断言。
func assertTypeCRUDValue(t *testing.T, db *gorm.DB, table string, typ reflect.Type, tc typeCRUDCase, want interface{}) {
	t.Helper()
	dest := reflect.New(typ)
	if err := db.Table(table).First(dest.Interface(), 1).Error; err != nil {
		t.Fatal(err)
	}
	got := dest.Elem().FieldByName("Value").Interface()
	if tc.normalize != nil {
		want = tc.normalize(want)
	}
	match := reflect.DeepEqual
	if tc.match != nil {
		match = tc.match
	}
	if !match(got, want) {
		t.Fatalf("stored value=%#v, want %#v", got, want)
	}
}
