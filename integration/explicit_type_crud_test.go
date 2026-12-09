// 本文件验证显式 gorm:type 标签经过 AutoMigrate 后的列定义和增删改查。
package integration_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/shopspring/decimal"
	kingbase "gorm.io/driver/kingbase"
)

// TestExplicitScalarTypeCRUD 覆盖整数、数值、文本、二进制和布尔的显式类型标签。
func TestExplicitScalarTypeCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		cases := []typeCRUDCase{
			{name: "TinyInt", tag: "type:tinyint", initial: int8(-128), updated: int8(127), wantType: "tinyint"},
			{name: "SmallInt", tag: "type:smallint", initial: int16(-32768), updated: int16(32767), wantType: "smallint"},
			{name: "Int", tag: "type:int", initial: int32(-42), updated: int32(0), wantType: "integer"},
			{name: "Integer", tag: "type:integer", initial: int32(-42), updated: int32(0), wantType: "integer"},
			{name: "BigInt", tag: "type:bigint", initial: int64(-9000000000), updated: int64(9000000000), wantType: "bigint"},
			{name: "Float", tag: "type:float", initial: float64(12.5), updated: float64(-0.25), wantType: "double precision"},
			{name: "Real", tag: "type:real", initial: float32(12.5), updated: float32(-0.25), wantType: "real"},
			{name: "DoublePrecision", tag: "type:double precision", initial: 12.5, updated: -0.25, wantType: "double precision"},
			{name: "Decimal", tag: "type:decimal(12,4)", initial: 12345.625, updated: -12.5, wantType: "numeric(12,4)"},
			{name: "Numeric", tag: "type:numeric(12,4)", initial: 12345.625, updated: -12.5, wantType: "numeric(12,4)"},
			{name: "Varchar", tag: "type:varchar(64)", initial: "中文 O'Reilly", updated: "修改", wantType: "character varying(64)"},
			{name: "CharacterVarying", tag: "type:character varying(64)", initial: "中文", updated: "修改", wantType: "character varying(64)"},
			{name: "Char", tag: "type:char(3)", initial: "甲乙丙", updated: "丁戊己", wantType: "character(3)"},
			{name: "Text", tag: "type:text", initial: "长文本", updated: "更新的长文本", wantType: "text"},
			{name: "Bytea", tag: "type:bytea", initial: []byte{0, 1, 255}, updated: []byte{255, 0}, wantType: "bytea"},
			{name: "Bool", tag: "type:bool", initial: true, updated: false, wantType: "boolean"},
			{name: "Boolean", tag: "type:boolean", initial: true, updated: false, wantType: "boolean"},
		}
		if mode.mode == kingbase.ModeOracle {
			for i := range cases {
				if cases[i].name == "Varchar" || cases[i].name == "CharacterVarying" {
					cases[i].wantType = "character varying(64 char)"
				}
				if cases[i].name == "Char" {
					cases[i].wantType = "character(3 char)"
				}
			}
			cases = append(cases,
				typeCRUDCase{name: "Number", tag: "type:number(12,4)", initial: 12345.625, updated: -12.5, wantType: "numeric(12,4)"},
				typeCRUDCase{name: "Varchar2", tag: "type:varchar2(64)", initial: "中文", updated: "修改", wantType: "character varying(64 char)"},
				typeCRUDCase{name: "Clob", tag: "type:clob", initial: "中文长文本", updated: "更新", wantType: "clob"},
				typeCRUDCase{name: "Blob", tag: "type:blob", initial: []byte{0, 1, 255}, updated: []byte{255, 0}, wantType: "blob"},
			)
		} else {
			for i := range cases {
				if cases[i].name == "Real" {
					cases[i].wantType = "double precision"
				}
			}
			cases = append(cases,
				typeCRUDCase{name: "MediumInt", tag: "type:mediumint", initial: int32(-8388608), updated: int32(8388607), wantType: "mediumint"},
				typeCRUDCase{name: "TinyText", tag: "type:tinytext", initial: "中文", updated: "修改", wantType: "tinytext"},
				typeCRUDCase{name: "MediumText", tag: "type:mediumtext", initial: "中文", updated: "修改", wantType: "mediumtext"},
				typeCRUDCase{name: "LongText", tag: "type:longtext", initial: "中文", updated: "修改", wantType: "longtext"},
				typeCRUDCase{name: "Varbinary", tag: "type:varbinary(32)", initial: []byte{0, 1, 255}, updated: []byte{255, 0}, wantType: "varbinary(32)"},
				typeCRUDCase{name: "Blob", tag: "type:blob", initial: []byte{0, 1, 255}, updated: []byte{255, 0}, wantType: "blob"},
				typeCRUDCase{name: "MediumBlob", tag: "type:mediumblob", initial: []byte{0, 1, 255}, updated: []byte{255, 0}, wantType: "mediumblob"},
				typeCRUDCase{name: "LongBlob", tag: "type:longblob", initial: []byte{0, 1, 255}, updated: []byte{255, 0}, wantType: "longblob"},
			)
		}
		return cases
	})
}

// TestExplicitJSONTypeCRUD 检查 JSON、JSONB 模型标签及 JSON 数据的增删改查。
func TestExplicitJSONTypeCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		var cases []typeCRUDCase
		for _, typ := range []string{"json", "jsonb"} {
			column := typ
			if mode.mode == kingbase.ModeOracle {
				// Oracle 模式下 JSON 使用 JSONB 的存储定义。
				column = "jsonb"
			}
			cases = append(cases, typeCRUDCase{
				name: typ, tag: "type:" + typ, wantType: column,
				initial: json.RawMessage(`{"名称":"金仓","value":42}`),
				updated: json.RawMessage(`{"active":false,"items":[1,2]}`),
				match: func(a, b interface{}) bool {
					var actual, expected interface{}
					return json.Unmarshal(a.(json.RawMessage), &actual) == nil &&
						json.Unmarshal(b.(json.RawMessage), &expected) == nil && reflect.DeepEqual(actual, expected)
				},
			})
		}
		return cases
	})
}

// TestDecimalScannerValuerTypeCRUD 检查自定义 Scanner、Valuer 字段的默认映射及显式十进制列。
func TestDecimalScannerValuerTypeCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		text := "longtext"
		if mode.mode == kingbase.ModeOracle {
			text = "character varying(4000 char)"
		}
		cases := []typeCRUDCase{
			{name: "Default", wantType: text},
			{name: "ExplicitDecimal", tag: "type:decimal(18,4)", wantType: "numeric(18,4)"},
		}
		for i := range cases {
			cases[i].initial = decimal.RequireFromString("1234567890.1234")
			cases[i].updated = decimal.RequireFromString("-42.0001")
			cases[i].match = func(a, b interface{}) bool { return a.(decimal.Decimal).Equal(b.(decimal.Decimal)) }
		}
		return cases
	})
}
