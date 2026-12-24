package kingbase

import (
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// Resolve matching key providers exactly once, retaining the same scalar that
// is subsequently bound in VALUES. Arbitrary server expressions cannot be
// evaluated in advance without changing their SQL evaluation semantics.
func resolveConflictKey(db *gorm.DB, value interface{}, depth int) (interface{}, error) {
	if depth > 16 {
		return nil, fmt.Errorf("%w: recursive conflict key Valuer", ErrReturningMapping)
	}
	if value == nil {
		return nil, nil
	}
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Ptr && v.IsNil() {
		return nil, nil
	}
	switch value := value.(type) {
	case gorm.Valuer:
		expr := value.GormValue(db.Statement.Context, db)
		if db.Error != nil {
			return nil, db.Error
		}
		return resolveConflictKey(db, expr, depth+1)
	case driver.Valuer:
		resolved, err := value.Value()
		if err != nil {
			return nil, err
		}
		return resolveConflictKey(db, resolved, depth+1)
	case clause.Expr:
		sql := strings.TrimSpace(value.SQL)
		if strings.EqualFold(sql, "DEFAULT") && len(value.Vars) == 0 {
			return value, nil
		}
		if (sql == "?" || sql == "(?)") && len(value.Vars) == 1 {
			return resolveConflictKey(db, value.Vars[0], depth+1)
		}
		return nil, fmt.Errorf("%w: server-computed conflict key; use explicit keys or a separate result destination", ErrReturningMapping)
	case clause.Expression:
		return nil, fmt.Errorf("%w: unsupported conflict key expression", ErrReturningMapping)
	default:
		return driver.DefaultParameterConverter.ConvertValue(value)
	}
}

func conflictKeyPart(field *schema.Field, value interface{}) (string, error) {
	if value == nil {
		return "", fmt.Errorf("%w: NULL matching column %q", ErrReturningMapping, field.DBName)
	}
	var text string
	switch value := value.(type) {
	case []byte:
		text = string(value)
	case time.Time:
		text = value.UTC().Format(time.RFC3339Nano)
	default:
		text = fmt.Sprint(value)
	}
	switch field.DataType {
	case schema.Int, schema.Uint:
		number, ok := new(big.Int).SetString(strings.TrimSpace(text), 10)
		if !ok {
			return "", fmt.Errorf("%w: non-integer matching column %q", ErrReturningMapping, field.DBName)
		}
		return "n:" + number.String(), nil
	case schema.Bytes:
		return "b:" + base64.StdEncoding.EncodeToString([]byte(text)), nil
	default:
		return "s:" + text, nil
	}
}

func conflictTuple(fields []*schema.Field, values []interface{}) (string, error) {
	if len(fields) != len(values) {
		return "", fmt.Errorf("%w: incomplete primary-key tuple", ErrReturningMapping)
	}
	parts := make([]string, len(fields))
	for i, field := range fields {
		var err error
		if parts[i], err = conflictKeyPart(field, values[i]); err != nil {
			return "", err
		}
	}
	// Length-delimited JSON components avoid collisions such as (a|b,c)
	// versus (a,b|c), including empty strings and quoted key components.
	encoded, err := json.Marshal(parts)
	return string(encoded), err
}

func defaultConflictKey(value interface{}) bool {
	expr, ok := value.(clause.Expr)
	return ok && strings.EqualFold(strings.TrimSpace(expr.SQL), "DEFAULT") && len(expr.Vars) == 0
}

func literalConflictKey(value interface{}) bool {
	switch value.(type) {
	case gorm.Valuer, driver.Valuer, clause.Expression:
		return false
	default:
		return true
	}
}

func reserveConflictIdentities(db *gorm.DB, field *schema.Field, count int) ([]int64, error) {
	switch field.IndirectFieldType.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
	default:
		return nil, fmt.Errorf("%w: primary key %q requires an explicit value", ErrReturningMapping, field.DBName)
	}
	if !field.AutoIncrement {
		return nil, fmt.Errorf("%w: primary key %q requires an explicit value", ErrReturningMapping, field.DBName)
	}
	m, ok := db.Migrator().(Migrator)
	if !ok {
		return nil, fmt.Errorf("%w: no Kingbase migrator", ErrReturningMapping)
	}
	stmt := db.Statement
	schemaName, tableName := m.CurrentSchema(stmt, stmt.Table)
	var sequence sql.NullString
	query := db.Session(&gorm.Session{NewDB: true})
	if err := query.Raw("SELECT pg_catalog.pg_get_serial_sequence(pg_catalog.format('%I.%I', CAST(? AS text), CAST(? AS text)), ?)", schemaName, tableName, m.dialector.catalogName(field.DBName)).Row().Scan(&sequence); err != nil {
		return nil, err
	}
	if !sequence.Valid {
		return nil, fmt.Errorf("%w: primary key %q has no identity sequence", ErrReturningMapping, field.DBName)
	}
	rows, err := query.Raw("SELECT pg_catalog.nextval(CAST(? AS regclass)) FROM pg_catalog.generate_series(1, CAST(? AS integer))", sequence.String, count).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(ids) != count {
		return nil, fmt.Errorf("%w: incomplete identity allocation", ErrReturningMapping)
	}
	return ids, nil
}
