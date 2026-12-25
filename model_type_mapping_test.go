// 本文件通过真实模型解析检查默认类型和显式类型标签，覆盖字段指针及时间类型。
package kingbase

import (
	"database/sql"
	"reflect"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm/schema"
)

// TestModelDefaultTypeMapping 检查实际 Go 字段经 GORM 解析后使用的默认数据库类型。
func TestModelDefaultTypeMapping(t *testing.T) {
	for _, tc := range []struct {
		name          string
		value         interface{}
		tag           string
		mysql, oracle string
	}{
		{"Bool", false, "", "boolean", "boolean"},
		{"BoolPointer", (*bool)(nil), "", "boolean", "boolean"},
		{"Int8", int8(0), "", "tinyint", "tinyint"},
		{"Int16", int16(0), "", "smallint", "smallint"},
		{"Int32", int32(0), "", "integer", "integer"},
		{"Int64", int64(0), "", "bigint", "bigint"},
		{"Int", int(0), "", "bigint", "bigint"},
		{"Uint8", uint8(0), "", "tinyint", "tinyint"},
		{"Uint16", uint16(0), "", "smallint", "smallint"},
		{"Uint32", uint32(0), "", "integer", "integer"},
		{"Uint64", uint64(0), "", "bigint", "bigint"},
		{"Uint", uint(0), "", "bigint", "bigint"},
		{"Float32", float32(0), "", "float", "DOUBLE PRECISION"},
		{"Float64", float64(0), "", "double", "DOUBLE PRECISION"},
		{"Decimal", float64(0), "precision:12;scale:4", "decimal(12,4)", "NUMBER(12,4)"},
		{"String", "", "", "longtext", "VARCHAR2(4000)"},
		{"StringSize64", "", "size:64", "varchar(64)", "VARCHAR2(64)"},
		{"Bytes", []byte(nil), "", "longblob", "BLOB"},
		{"Time", time.Time{}, "", "datetime(3)", "TIMESTAMP WITH TIME ZONE"},
		{"TimePointer", (*time.Time)(nil), "", "datetime(3)", "TIMESTAMP WITH TIME ZONE"},
		{"NullTime", sql.NullTime{}, "", "datetime(3)", "TIMESTAMP WITH TIME ZONE"},
		{"TimePrecision0", time.Time{}, "precision:0", "datetime", "TIMESTAMP(0) WITH TIME ZONE"},
		{"TimePrecision3", time.Time{}, "precision:3", "datetime(3)", "TIMESTAMP(3) WITH TIME ZONE"},
		{"TimePrecision6", time.Time{}, "precision:6", "datetime(6)", "TIMESTAMP(6) WITH TIME ZONE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []Mode{ModeMySQL, ModeOracle} {
				t.Run(string(mode), func(t *testing.T) {
					db, _ := openDryRun(t, mode)
					field := parseTypeMappingField(t, tc.value, tc.tag)
					want := tc.mysql
					if mode == ModeOracle {
						want = tc.oracle
					}
					if got := db.Dialector.DataTypeOf(field); got != want {
						t.Fatalf("DataTypeOf=%q, want %q", got, want)
					}
				})
			}
		})
	}
}

// Check type selection before ParseIndexes populates single-column UniqueIndex.
// Composite index fields never get that derived name.
func TestUniqueIndexStringType(t *testing.T) {
	type account struct {
		Email  string  `gorm:"uniqueIndex"`
		Phone  string  `gorm:"index:,unique"`
		Alias  *string `gorm:"uniqueIndex:ux_alias"`
		Code   string  `gorm:"uniqueIndex:ux_pair,priority:2"`
		Tenant string  `gorm:"uniqueIndex:ux_pair,priority:1"`
		Sized  string  `gorm:"uniqueIndex;size:256"`
		Typed  string  `gorm:"type:varchar(320);uniqueIndex"`
		Raw    string  `gorm:"type:longtext;uniqueIndex"`
		Normal string  `gorm:"index"`
		Unique string  `gorm:"unique"`
		Plain  string
	}
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			db, _ := openDryRun(t, mode)
			model, err := schema.Parse(&account{}, &sync.Map{}, schema.NamingStrategy{})
			if err != nil {
				t.Fatal(err)
			}
			indexed, sized, plain := "varchar(191)", "varchar(256)", "longtext"
			if mode == ModeOracle {
				indexed, sized, plain = "VARCHAR2(4000)", "VARCHAR2(256)", "VARCHAR2(4000)"
			}
			for _, tc := range []struct{ name, want string }{
				{"Email", indexed}, {"Phone", indexed}, {"Alias", indexed}, {"Code", indexed}, {"Tenant", indexed},
				{"Sized", sized}, {"Typed", "varchar(320)"}, {"Raw", "longtext"},
				{"Normal", indexed}, {"Unique", indexed}, {"Plain", plain},
			} {
				t.Run(tc.name, func(t *testing.T) {
					field := model.LookUpField(tc.name)
					got := db.Dialector.DataTypeOf(field)
					t.Logf("tag=%q type=%s", field.Tag.Get("gorm"), got)
					if got != tc.want || db.Migrator().FullDataTypeOf(field).SQL != tc.want {
						t.Fatalf("got %s, want %s", got, tc.want)
					}
				})
			}
		})
	}
}

// TestExplicitTemporalTypeTagMapping 检查显式类型标签保持原义，包括无精度 TIME 标签。
func TestExplicitTemporalTypeTagMapping(t *testing.T) {
	for _, typ := range []string{
		"date", "time", "time(0)", "time(3)", "time(6)",
		"timestamp", "timestamp(0)", "timestamp(3)", "timestamp(6)",
		"datetime", "datetime(0)", "datetime(3)", "datetime(6)",
		"timestamptz", "timestamptz(0)", "timestamptz(3)", "timestamptz(6)",
		"year", "year(4)",
	} {
		t.Run(typ, func(t *testing.T) {
			value := interface{}(time.Time{})
			if typ == "year" || typ == "year(4)" {
				value = int16(0)
			}
			for _, mode := range []Mode{ModeMySQL, ModeOracle} {
				t.Run(string(mode), func(t *testing.T) {
					db, _ := openDryRun(t, mode)
					field := parseTypeMappingField(t, value, "type:"+typ)
					if got := db.Dialector.DataTypeOf(field); got != typ {
						t.Fatalf("gorm type tag %q generated %q, want %q", typ, got, typ)
					}
				})
			}
		})
	}
}

// TestExplicitTimeTagOverridesDefaultMapping 检查 TIME 标签的大小写及默认精度不会改变显式类型。
func TestExplicitTimeTagOverridesDefaultMapping(t *testing.T) {
	for _, tc := range []struct {
		name, tag, want string
	}{
		{"Lowercase", "type:time", "time"},
		{"Uppercase", "type:TIME", "TIME"},
		{"MixedCase", "type:TiMe", "TiMe"},
		{"Precision0", "type:time;precision:0", "time"},
		{"Precision3", "type:time;precision:3", "time"},
		{"Precision6", "type:time;precision:6", "time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, value := range []struct {
				name  string
				value interface{}
			}{
				{"Time", time.Time{}},
				{"Pointer", (*time.Time)(nil)},
				{"NullTime", sql.NullTime{}},
			} {
				t.Run(value.name, func(t *testing.T) {
					for _, mode := range []Mode{ModeMySQL, ModeOracle} {
						t.Run(string(mode), func(t *testing.T) {
							db, _ := openDryRun(t, mode)
							field := parseTypeMappingField(t, value.value, tc.tag)
							if got := db.Dialector.DataTypeOf(field); got != tc.want {
								t.Fatalf("gorm tag %q generated %q, want %q", tc.tag, got, tc.want)
							}
						})
					}
				})
			}
		})
	}
}

// parseTypeMappingField 创建仅含目标字段的模型，读取 GORM 实际解析出的字段元数据。
func parseTypeMappingField(t *testing.T, value interface{}, tag string) *schema.Field {
	t.Helper()
	typ := reflect.StructOf([]reflect.StructField{{Name: "Value", Type: reflect.TypeOf(value), Tag: reflect.StructTag(`gorm:"` + tag + `"`)}})
	model, err := schema.Parse(reflect.New(typ).Interface(), &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	return model.FieldsByDBName["value"]
}
