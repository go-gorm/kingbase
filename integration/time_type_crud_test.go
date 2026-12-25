// 本文件覆盖默认时间、可空时间、精度标签和显式日期时间类型的迁移及增删改查。
package integration_test

import (
	"database/sql"
	"fmt"
	"reflect"
	"testing"
	"time"

	kingbase "gorm.io/driver/kingbase"
)

// timeCRUDValue 按列精度和两种模式的 DATE 语义构造预期值。
func timeCRUDValue(value interface{}, precision int, kind string, mode kingbase.Mode) interface{} {
	normalize := func(v time.Time) time.Time {
		v = v.Truncate(time.Duration(pow10(9 - precision)))
		if kind == "date" {
			h, m, s := 0, 0, 0
			if mode == kingbase.ModeOracle {
				h, m, s = v.Clock()
			}
			return time.Date(v.Year(), v.Month(), v.Day(), h, m, s, 0, v.Location())
		}
		return v
	}
	switch v := value.(type) {
	case time.Time:
		return normalize(v)
	case *time.Time:
		if v == nil {
			return (*time.Time)(nil)
		}
		result := normalize(*v)
		return &result
	case sql.NullTime:
		if !v.Valid {
			return sql.NullTime{}
		}
		return sql.NullTime{Time: normalize(v.Time), Valid: true}
	default:
		panic(fmt.Sprintf("unexpected temporal field %T", value))
	}
}

// pow10 返回十的非负整数次幂，用于纳秒到指定小数秒精度的换算。
func pow10(n int) int64 {
	result := int64(1)
	for i := 0; i < n; i++ {
		result *= 10
	}
	return result
}

// timeCRUDMatch 根据列类型选择比较规则。默认列和显式 TIMESTAMP 在两种模式下语义不同。
func (mode acceptanceMode) timeCRUDMatch(kind string) func(interface{}, interface{}) bool {
	if kind == "default" {
		kind = "timestamptz"
		if mode.mode == kingbase.ModeMySQL {
			kind = "datetime"
		}
	}
	instant := kind == "timestamptz" || (kind == "timestamp" && mode.mode == kingbase.ModeMySQL)
	return func(a, b interface{}) bool {
		var av, bv time.Time
		switch a := a.(type) {
		case time.Time:
			av, bv = a, b.(time.Time)
		case *time.Time:
			other := b.(*time.Time)
			if a == nil || other == nil {
				return a == nil && other == nil
			}
			av, bv = *a, *other
		case sql.NullTime:
			other := b.(sql.NullTime)
			if !a.Valid || !other.Valid {
				return a.Valid == other.Valid
			}
			av, bv = a.Time, other.Time
		default:
			return reflect.DeepEqual(a, b)
		}
		if instant {
			return av.Equal(bv)
		}
		// 无时区列按存储的日期和钟点比较，TIME 的占位日期不参与比较。
		if kind != "time" && (av.Year() != bv.Year() || av.Month() != bv.Month() || av.Day() != bv.Day()) {
			return false
		}
		return av.Hour() == bv.Hour() && av.Minute() == bv.Minute() &&
			av.Second() == bv.Second() && av.Nanosecond() == bv.Nanosecond()
	}
}

// TestTimeColumnComparison 用固定偏移量区分相同钟点和相同时间点，不依赖测试机时区。
func TestTimeColumnComparison(t *testing.T) {
	utc := time.Date(2024, 2, 29, 20, 14, 15, 123456000, time.UTC)
	east := time.FixedZone("UTC+8", 8*60*60)
	sameClock := time.Date(2024, 2, 29, 20, 14, 15, 123456000, east)
	sameInstant := utc.In(east) // 当地日期已跨到 3 月 1 日。
	for _, mode := range acceptanceModes {
		for _, tc := range []struct {
			kind    string
			instant bool
		}{
			{"default", mode.mode == kingbase.ModeOracle},
			{"timestamp", mode.mode == kingbase.ModeMySQL},
			{"timestamptz", true},
			{"datetime", false},
			{"date", false},
			{"time", false},
		} {
			match := mode.timeCRUDMatch(tc.kind)
			if match(sameClock, utc) == tc.instant || match(sameInstant, utc) != tc.instant {
				t.Errorf("%s %s: wrong time zone comparison", mode.name, tc.kind)
			}
			if match(utc.AddDate(0, 0, 1), utc) != (tc.kind == "time") ||
				match(utc.Add(time.Hour), utc) || match(utc.Add(time.Microsecond), utc) {
				t.Errorf("%s %s: wrong date, clock or precision comparison", mode.name, tc.kind)
			}
		}
	}
}

// TestDefaultTimeTypeCRUD 覆盖 time.Time、指针、sql.NullTime 及 0、3、6 位精度。
func TestDefaultTimeTypeCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		initial := time.Date(2024, 2, 29, 13, 14, 15, 123456000, time.UTC)
		updated := time.Date(2026, 12, 2, 23, 59, 58, 321123000, time.UTC)
		var cases []typeCRUDCase
		for _, precision := range []int{-1, 0, 3, 6} {
			name, tag, actualPrecision := "Default", "", precision
			column := "timestamp with time zone"
			if precision >= 0 {
				name, tag = fmt.Sprintf("Precision%d", precision), fmt.Sprintf("precision:%d", precision)
				column = fmt.Sprintf("timestamp(%d) with time zone", precision)
			} else {
				actualPrecision = 6
			}
			if mode.mode == kingbase.ModeMySQL {
				if precision < 0 {
					actualPrecision = 3
				}
				column = fmt.Sprintf("datetime(%d)", actualPrecision)
				if actualPrecision == 0 {
					column = "datetime"
				}
			}
			for _, variant := range []typeCRUDCase{
				{name: "Time", initial: initial, updated: updated},
				{name: "Pointer", initial: &initial, updated: &updated},
				{name: "PointerToNULL", initial: &initial, updated: (*time.Time)(nil)},
				{name: "PointerFromNULL", initial: (*time.Time)(nil), updated: &updated},
				{name: "NullTimeToNULL", initial: sql.NullTime{Time: initial, Valid: true}, updated: sql.NullTime{}},
				{name: "NullTimeFromNULL", initial: sql.NullTime{}, updated: sql.NullTime{Time: updated, Valid: true}},
			} {
				variant.name = name + "/" + variant.name
				variant.tag, variant.wantType = tag, column
				p := actualPrecision
				variant.normalize = func(v interface{}) interface{} { return timeCRUDValue(v, p, "default", mode.mode) }
				variant.match = mode.timeCRUDMatch("default")
				cases = append(cases, variant)
			}
		}
		return cases
	})
}

// TestExplicitTimeTypeCRUD 验证 DATE、TIME、TIMESTAMP、DATETIME 和 TIMESTAMPTZ 的类型标签。
func TestExplicitTimeTypeCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		initial := time.Date(2024, 2, 29, 13, 14, 15, 123456000, time.UTC)
		updated := time.Date(2026, 12, 2, 23, 59, 58, 321123000, time.UTC)
		cases := []typeCRUDCase{
			{name: "Date", tag: "type:date", initial: initial, updated: updated, wantType: "date",
				normalize: func(v interface{}) interface{} { return timeCRUDValue(v, 0, "date", mode.mode) }, match: mode.timeCRUDMatch("date")},
		}
		for _, kind := range []string{"time", "timestamp", "datetime", "timestamptz"} {
			for _, precision := range []int{-1, 0, 3, 6} {
				typ, p := kind, precision
				if precision < 0 {
					p = 6
				} else {
					typ = fmt.Sprintf("%s(%d)", kind, precision)
				}
				base, zone := "timestamp", "without time zone"
				if kind == "time" {
					base = "time"
				}
				if kind == "timestamptz" {
					zone = "with time zone"
				}
				column := base + " " + zone
				if precision >= 0 {
					column = fmt.Sprintf("%s(%d) %s", base, precision, zone)
				}
				if kind == "datetime" {
					column = typ
					if precision < 0 {
						p = 0
					}
				}
				if mode.mode == kingbase.ModeMySQL && kind != "timestamptz" {
					column = typ
					if precision == 0 {
						column = kind
					}
					if precision < 0 {
						p = 0
					}
				}
				for _, variant := range []typeCRUDCase{
					{name: typ, initial: initial, updated: updated},
					{name: typ + "/PointerToNULL", initial: &initial, updated: (*time.Time)(nil)},
					{name: typ + "/PointerFromNULL", initial: (*time.Time)(nil), updated: &updated},
				} {
					variant.tag, variant.wantType = "type:"+typ, column
					if kind == "datetime" && precision >= 0 && mode.mode == kingbase.ModeOracle {
						variant.name = "RejectUnsupported/" + variant.name
						variant.wantState = "42601"
					}
					variant.normalize = func(v interface{}) interface{} { return timeCRUDValue(v, p, kind, mode.mode) }
					variant.match = mode.timeCRUDMatch(kind)
					cases = append(cases, variant)
				}
			}
		}
		for _, typ := range []string{"year", "year(4)"} {
			tc := typeCRUDCase{name: typ, tag: "type:" + typ, initial: int16(2024), updated: int16(2026), wantType: "year"}
			if typ == "year(4)" && mode.mode == kingbase.ModeMySQL {
				tc.name = "RejectUnsupported/" + tc.name
				tc.wantState = "42601"
			}
			if mode.mode == kingbase.ModeOracle {
				tc.name = "RejectUnsupported/" + tc.name
				// Oracle 模式不提供 YEAR；方言透传标签，预期迁移返回不存在的类型错误。
				tc.wantState = "42704"
			}
			cases = append(cases, tc)
		}
		return cases
	})
}

// TestExplicitTimeTagVariantsCRUD 检查不同大小写的 TIME 标签及可空字段的实库增删改查。
func TestExplicitTimeTagVariantsCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		initial := time.Date(2024, 2, 29, 13, 14, 15, 123456000, time.UTC)
		updated := time.Date(2026, 12, 2, 23, 59, 58, 321123000, time.UTC)
		column, precision := "time", 0
		if mode.mode == kingbase.ModeOracle {
			column, precision = "time without time zone", 6
		}
		var cases []typeCRUDCase
		for _, typ := range []string{"time", "TIME", "TiMe"} {
			for _, variant := range []typeCRUDCase{
				{name: "Time", initial: initial, updated: updated},
				{name: "Pointer", initial: &initial, updated: &updated},
				{name: "NullTimeToNULL", initial: sql.NullTime{Time: initial, Valid: true}, updated: sql.NullTime{}},
				{name: "NullTimeFromNULL", initial: sql.NullTime{}, updated: sql.NullTime{Time: updated, Valid: true}},
			} {
				variant.name = typ + "/" + variant.name
				variant.tag, variant.wantType = "type:"+typ, column
				variant.normalize = func(v interface{}) interface{} { return timeCRUDValue(v, precision, "time", mode.mode) }
				variant.match = mode.timeCRUDMatch("time")
				cases = append(cases, variant)
			}
		}
		return cases
	})
}

// TestTimeZoneTypeCRUD 检查不同时区和跨日期的时间值通过带时区列保存为相同时间点。
func TestTimeZoneTypeCRUD(t *testing.T) {
	runTypeCRUDCases(t, func(mode acceptanceMode) []typeCRUDCase {
		initial := time.Date(2024, 2, 29, 0, 15, 16, 123000000, time.FixedZone("UTC+8", 8*60*60))
		updated := time.Date(2026, 12, 2, 23, 59, 58, 321000000, time.FixedZone("UTC-5", -5*60*60))
		return []typeCRUDCase{
			{name: "TimestampWithTimeZone", tag: "type:timestamptz(3)", initial: initial, updated: updated,
				wantType: "timestamp(3) with time zone", match: mode.timeCRUDMatch("timestamptz")},
		}
	})
}
