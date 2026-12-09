// 本文件验证默认类型及 size、precision 标签生成的列定义和逐类型增删改查。
package integration_test

import (
	"database/sql"
	"encoding/json"
	"math"
	"testing"

	kingbase "gorm.io/driver/kingbase"
)

// TestDefaultScalarTypeCRUD 覆盖默认布尔、整数、浮点、字符串和二进制字段的完整生命周期。
func TestDefaultScalarTypeCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		text, float32Type, float64Type, binary := "longtext", "float4", "double precision", "longblob"
		if mode.mode == kingbase.ModeOracle {
			text, float32Type, binary = "character varying(4000 char)", "double precision", "blob"
		}
		return []typeCRUDCase{
			{name: "Bool", initial: true, updated: false, wantType: "boolean"},
			{name: "Int8", initial: int8(math.MinInt8), updated: int8(math.MaxInt8), wantType: "tinyint"},
			{name: "Int16", initial: int16(math.MinInt16), updated: int16(math.MaxInt16), wantType: "smallint"},
			{name: "Int32", initial: int32(math.MinInt32), updated: int32(math.MaxInt32), wantType: "integer"},
			{name: "Int64", initial: int64(math.MinInt64), updated: int64(math.MaxInt64), wantType: "bigint"},
			{name: "Int", initial: int(-12345), updated: int(0), wantType: "bigint"},
			{name: "Uint8", initial: uint8(math.MaxInt8), updated: uint8(0), wantType: "tinyint"},
			{name: "Uint16", initial: uint16(math.MaxInt16), updated: uint16(0), wantType: "smallint"},
			{name: "Uint32", initial: uint32(math.MaxInt32), updated: uint32(0), wantType: "integer"},
			{name: "Uint64", initial: uint64(math.MaxInt64), updated: uint64(0), wantType: "bigint"},
			{name: "Uint", initial: uint(12345), updated: uint(0), wantType: "bigint"},
			{name: "Float32", initial: float32(12.5), updated: float32(-0.25), wantType: float32Type},
			{name: "Float64", initial: float64(12345.625), updated: float64(-0.125), wantType: float64Type},
			{name: "String", initial: "金仓 O'Reilly", updated: "更新后的字符串", wantType: text},
			{name: "Bytes", initial: []byte{0, 1, 127, 255}, updated: []byte{255, 0, 2}, wantType: binary},
			{name: "JSONRawMessage", initial: json.RawMessage(`{"name":"金仓"}`), updated: json.RawMessage(`{"active":false}`), wantType: binary},
			{name: "JSONSerializerMap", tag: "serializer:json", initial: map[string]string{"名称": "金仓"}, updated: map[string]string{"名称": "更新"}, wantType: text},
			{name: "JSONSerializerSlice", tag: "serializer:json", initial: []string{"金仓", "GORM"}, updated: []string{"修改"}, wantType: text},
		}
	})
}

// TestDefaultNullableTypeCRUD 覆盖指针及 database/sql 可空字段的有效值、NULL 和反向更新。
func TestDefaultNullableTypeCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		text := "longtext"
		if mode.mode == kingbase.ModeOracle {
			text = "character varying(4000 char)"
		}
		s, b, i := "可空字段", true, int64(42)
		cases := []typeCRUDCase{
			{name: "StringPointerToNULL", initial: &s, updated: (*string)(nil), wantType: text},
			{name: "StringPointerFromNULL", initial: (*string)(nil), updated: &s, wantType: text},
			{name: "BoolPointerToNULL", initial: &b, updated: (*bool)(nil), wantType: "boolean"},
			{name: "BoolPointerFromNULL", initial: (*bool)(nil), updated: &b, wantType: "boolean"},
			{name: "Int64PointerToNULL", initial: &i, updated: (*int64)(nil), wantType: "bigint"},
			{name: "Int64PointerFromNULL", initial: (*int64)(nil), updated: &i, wantType: "bigint"},
		}
		for _, tc := range []typeCRUDCase{
			{name: "NullString", initial: sql.NullString{String: s, Valid: true}, updated: sql.NullString{}, wantType: text},
			{name: "NullInt64", initial: sql.NullInt64{Int64: 42, Valid: true}, updated: sql.NullInt64{}, wantType: "bigint"},
			{name: "NullInt32", initial: sql.NullInt32{Int32: 42, Valid: true}, updated: sql.NullInt32{}, wantType: "integer"},
			{name: "NullInt16", initial: sql.NullInt16{Int16: 42, Valid: true}, updated: sql.NullInt16{}, wantType: "smallint"},
			{name: "NullByte", initial: sql.NullByte{Byte: 42, Valid: true}, updated: sql.NullByte{}, wantType: "tinyint"},
			{name: "NullFloat64", initial: sql.NullFloat64{Float64: 12.5, Valid: true}, updated: sql.NullFloat64{}, wantType: "double precision"},
			{name: "NullBool", initial: sql.NullBool{Bool: true, Valid: true}, updated: sql.NullBool{}, wantType: "boolean"},
		} {
			reverse := tc
			tc.name += "ToNULL"
			reverse.name += "FromNULL"
			reverse.initial, reverse.updated = tc.updated, tc.initial
			cases = append(cases, tc, reverse)
		}
		return cases
	})
}

// TestSizedAndDecimalTypeCRUD 验证字段长度、容量分支及精度标签产生的实际列和读写结果。
func TestSizedAndDecimalTypeCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		cases := []typeCRUDCase{
			{name: "StringSize64", tag: "size:64", initial: "中文", updated: "更新", wantType: "character varying(64)"},
			{name: "StringSize4000", tag: "size:4000", initial: "边界", updated: "更新", wantType: "character varying(4000)"},
			{name: "StringSize4001", tag: "size:4001", initial: "边界", updated: "更新", wantType: "character varying(4001)"},
			{name: "StringMediumText", tag: "size:65536", initial: "中等文本", updated: "修改", wantType: "mediumtext"},
			{name: "StringLongText", tag: "size:16777217", initial: "长文本", updated: "修改", wantType: "longtext"},
			{name: "BytesVarbinary", tag: "size:32", initial: []byte{0, 1, 255}, updated: []byte{2, 0}, wantType: "varbinary(32)"},
			{name: "BytesMediumBlob", tag: "size:65536", initial: []byte{0, 1, 255}, updated: []byte{2, 0}, wantType: "mediumblob"},
			{name: "BytesLongBlob", tag: "size:16777217", initial: []byte{0, 1, 255}, updated: []byte{2, 0}, wantType: "longblob"},
			{name: "DecimalPrecision12Scale4", tag: "precision:12;scale:4", initial: 12345.625, updated: -12.5, wantType: "numeric(12,4)"},
		}
		if mode.mode == kingbase.ModeOracle {
			for i := range cases {
				if cases[i].name == "StringSize64" {
					cases[i].wantType = "character varying(64 char)"
				}
				if cases[i].name == "StringSize4000" {
					cases[i].wantType = "character varying(4000 char)"
				}
				if cases[i].name == "StringSize4001" || cases[i].name == "StringMediumText" || cases[i].name == "StringLongText" {
					cases[i].wantType = "clob"
				}
				if cases[i].name == "BytesVarbinary" || cases[i].name == "BytesMediumBlob" || cases[i].name == "BytesLongBlob" {
					cases[i].wantType = "blob"
				}
			}
		}
		return cases
	})
}
