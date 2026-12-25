package kingbase

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
)

const mysqlEnumMetadataSQL = `
SELECT a.attname, e.enumlabel
FROM pg_catalog.pg_attribute AS a
JOIN pg_catalog.pg_class AS t ON t.oid = a.attrelid
JOIN pg_catalog.pg_namespace AS n ON n.oid = t.relnamespace
JOIN pg_catalog.sys_enum AS e ON e.enumtypid = a.atttypid
WHERE n.nspname = ? AND t.relname = ? AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY a.attnum, e.enumsortorder`

// MySQL inline ENUM is exposed as USER-DEFINED with an internal generated
// type name. Discover the real labels independently of the caller's model.
func (m Migrator) mysqlEnumColumnTypes(schemaName, tableName interface{}, columns map[string]*migrator.ColumnType) error {
	rows, err := m.queryRaw(mysqlEnumMetadataSQL, schemaName, tableName).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	labels := map[string][]string{}
	for rows.Next() {
		var name, label string
		if err := rows.Scan(&name, &label); err != nil {
			return err
		}
		labels[name] = append(labels[name], label)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for name, members := range labels {
		if column := columns[name]; column != nil {
			column.DataTypeValue.String = "enum"
			column.DataTypeValue.Valid = true
			column.ColumnTypeValue.String = enumTypeDeclaration(members)
			column.ColumnTypeValue.Valid = true
		}
	}
	return rows.Close()
}

func enumTypeDeclaration(members []string) string {
	literals := make([]string, len(members))
	for i, member := range members {
		literal := strings.ReplaceAll(member, "'", "''")
		if strings.Contains(literal, `\`) {
			literals[i] = "E'" + strings.ReplaceAll(literal, `\`, `\\`) + "'"
		} else {
			literals[i] = "'" + literal + "'"
		}
	}
	return "enum(" + strings.Join(literals, ",") + ")"
}

// Compare member values and order, preserving case and quoted whitespace.
// Case-insensitive comparison of an entire type definition would conceal
// actual label changes. SQL whitespace and the ENUM keyword may differ.
func parseEnumMembers(definition string) ([]string, bool, error) {
	text := strings.TrimSpace(definition)
	if len(text) < 4 || !strings.EqualFold(text[:4], "enum") {
		return nil, false, nil
	}
	text = strings.TrimSpace(text[4:])
	if !strings.HasPrefix(text, "(") {
		return nil, false, nil
	}
	text = strings.TrimSpace(text[1:])
	var members []string
	invalid := func() ([]string, bool, error) {
		return nil, true, fmt.Errorf("kingbase: invalid ENUM member definition %q", definition)
	}
	for {
		escaped := len(text) > 1 && (text[0] == 'E' || text[0] == 'e') && text[1] == '\''
		if escaped {
			text = text[1:]
		}
		if len(text) == 0 || text[0] != '\'' {
			return invalid()
		}
		text = text[1:]
		var value strings.Builder
		closed := false
		for len(text) > 0 {
			if text[0] == '\'' {
				if len(text) > 1 && text[1] == '\'' {
					value.WriteByte('\'')
					text = text[2:]
					continue
				}
				text = text[1:]
				closed = true
				break
			}
			if escaped && text[0] == '\\' {
				decoded, rest, err := enumStringEscape(text)
				if err != nil {
					return invalid()
				}
				value.WriteString(decoded)
				text = rest
				continue
			}
			value.WriteByte(text[0])
			text = text[1:]
		}
		if !closed {
			return invalid()
		}
		members = append(members, value.String())
		text = strings.TrimSpace(text)
		if strings.HasPrefix(text, ")") {
			if strings.TrimSpace(text[1:]) != "" {
				return invalid()
			}
			return members, true, nil
		}
		if !strings.HasPrefix(text, ",") {
			return invalid()
		}
		text = strings.TrimSpace(text[1:])
	}
}

// SQL E strings differ from Go strings: \q means q, \a means a, octal
// escapes may have one to three digits, and hex escapes represent bytes.
func enumStringEscape(text string) (string, string, error) {
	invalid := func() (string, string, error) { return "", "", fmt.Errorf("invalid SQL string escape") }
	if len(text) < 2 {
		return invalid()
	}
	code, rest := text[1], text[2:]
	switch code {
	case 'b':
		return "\b", rest, nil
	case 'f':
		return "\f", rest, nil
	case 'n':
		return "\n", rest, nil
	case 'r':
		return "\r", rest, nil
	case 't':
		return "\t", rest, nil
	case 'u', 'U':
		width := 4
		if code == 'U' {
			width = 8
		}
		if len(rest) < width {
			return invalid()
		}
		value, err := strconv.ParseUint(rest[:width], 16, 32)
		if err != nil {
			return invalid()
		}
		rest = rest[width:]
		r := rune(value)
		if r >= 0xd800 && r <= 0xdbff {
			if !strings.HasPrefix(rest, `\u`) || len(rest) < 6 {
				return invalid()
			}
			low, err := strconv.ParseUint(rest[2:6], 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return invalid()
			}
			r = utf16.DecodeRune(r, rune(low))
			rest = rest[6:]
		}
		if !utf8.ValidRune(r) {
			return invalid()
		}
		return string(r), rest, nil
	case 'x':
		length := 0
		for length < len(rest) && length < 2 && strings.ContainsRune("0123456789abcdefABCDEF", rune(rest[length])) {
			length++
		}
		if length == 0 {
			return "x", rest, nil
		}
		value, _ := strconv.ParseUint(rest[:length], 16, 8)
		return string([]byte{byte(value)}), rest[length:], nil
	default:
		if code >= '0' && code <= '7' {
			digits := text[1:]
			length := 0
			for length < len(digits) && length < 3 && digits[length] >= '0' && digits[length] <= '7' {
				length++
			}
			value, _ := strconv.ParseUint(digits[:length], 8, 16)
			return string([]byte{byte(value)}), digits[length:], nil
		}
		return string([]byte{code}), rest, nil
	}
}

func (m Migrator) MigrateColumn(value interface{}, field *schema.Field, column gorm.ColumnType) error {
	if field.IgnoreMigration {
		return nil
	}
	mode := m.dialector.DatabaseMode()
	if mode == ModeOracle {
		return m.migrateOracleColumn(value, field, column)
	}
	if mode == ModeMySQL && strings.EqualFold(column.DatabaseTypeName(), "enum") {
		wanted, isEnum, err := parseEnumMembers(m.DataTypeOf(field))
		if err != nil {
			return err
		}
		if isEnum {
			actualType, known := column.ColumnType()
			actual, recognized, err := parseEnumMembers(actualType)
			if err != nil {
				return err
			}
			if !known || !recognized {
				return fmt.Errorf("kingbase: missing ENUM definition for column %q", field.DBName)
			}
			if !reflect.DeepEqual(actual, wanted) {
				if err := m.AlterColumn(value, field.DBName); err != nil {
					return err
				}
				return m.MigrateColumnUnique(value, field, column)
			}
		}
	}
	// General nullability, defaults, comments, sizes and non-ENUM types keep
	// their usual migration behavior; only label changes need special handling.
	return m.migrateColumnWithComment(value, field, column)
}
