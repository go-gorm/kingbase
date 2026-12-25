package kingbase

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
)

func (m Migrator) ColumnTypes(value interface{}) ([]gorm.ColumnType, error) {
	columnTypes := make([]gorm.ColumnType, 0)
	err := m.RunWithValue(value, func(stmt *gorm.Statement) error {
		schemaName, tableName := m.CurrentSchema(stmt, stmt.Table)
		mode := m.dialector.DatabaseMode()
		metadataSQL := mysqlColumnMetadataSQL
		if mode == ModeOracle {
			metadataSQL = oracleColumnMetadataSQL
		}
		rows, err := m.queryRaw(metadataSQL, schemaName, tableName).Rows()
		if err != nil {
			return err
		}
		defer rows.Close()

		byName := make(map[string]*migrator.ColumnType)
		mayHaveEnum := false
		for rows.Next() {
			column := &migrator.ColumnType{
				PrimaryKeyValue: sql.NullBool{Bool: false, Valid: true},
				UniqueValue:     sql.NullBool{Bool: false, Valid: true},
			}
			var (
				dataType, nullable, autoMarker string
				length, precision, scale       sql.NullInt64
				datetimePrecision              sql.NullInt64
				defaultValue                   sql.NullString
			)
			if err := rows.Scan(
				&column.NameValue, &dataType, &length, &precision, &scale,
				&datetimePrecision, &defaultValue, &nullable, &autoMarker, &column.CommentValue,
			); err != nil {
				return err
			}
			dataType = normalizeCatalogDataType(dataType)
			mayHaveEnum = mayHaveEnum || strings.EqualFold(dataType, "USER-DEFINED")

			column.DataTypeValue = sql.NullString{String: strings.ToLower(dataType), Valid: dataType != ""}
			column.ColumnTypeValue = sql.NullString{String: buildColumnTypeName(dataType, length, precision, scale, datetimePrecision), Valid: dataType != ""}
			column.LengthValue = length
			column.DecimalSizeValue = precision
			column.ScaleValue = scale
			if datetimePrecision.Valid {
				column.DecimalSizeValue = datetimePrecision
			}
			column.NullableValue = sql.NullBool{Bool: strings.EqualFold(nullable, "YES"), Valid: nullable != ""}
			// A successfully read column with a NULL description has no
			// comment. COALESCE(..., '') can still be NULL in Oracle mode.
			column.CommentValue.Valid = true

			isIdentity := strings.Contains(strings.ToLower(autoMarker), "auto_increment") ||
				strings.EqualFold(autoMarker, "YES") || strings.Contains(strings.ToLower(defaultValue.String), "nextval(")
			column.AutoIncrementValue = sql.NullBool{Bool: isIdentity, Valid: true}
			if isIdentity {
				// identity 的内部默认表达式不应与模型 default 标签比较，否则每次都会误迁移。
				column.DefaultValueValue = sql.NullString{}
			} else {
				column.DefaultValueValue = normalizeDefaultValue(defaultValue, mode)
			}
			completeColumnTypeMetadata(column, dataType)

			byName[column.Name()] = column
			columnTypes = append(columnTypes, column)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if mayHaveEnum && mode == ModeMySQL {
			if err := m.mysqlEnumColumnTypes(schemaName, tableName, byName); err != nil {
				return err
			}
		}
		if len(columnTypes) == 0 {
			// A catalog query for a missing table returns zero rows without an
			// error. GORM callers must be able to distinguish that case from a
			// real table with no columns.
			var tableCount int64
			if err := m.queryRaw(
				"SELECT count(*) FROM information_schema.tables WHERE table_schema = ? AND table_name = ?",
				schemaName, tableName,
			).Scan(&tableCount).Error; err != nil {
				return err
			}
			if tableCount == 0 {
				return fmt.Errorf("kingbase: table %q does not exist", tableName)
			}
		}

		constraintRows, err := m.queryRaw(columnConstraintMetadataSQL, schemaName, tableName).Rows()
		if err != nil {
			return err
		}
		defer constraintRows.Close()
		for constraintRows.Next() {
			var columnName, constraintType string
			var columnCount int64
			if err := constraintRows.Scan(&columnName, &constraintType, &columnCount); err != nil {
				return err
			}
			column := byName[columnName]
			if column == nil {
				continue
			}
			switch constraintType {
			case "PRIMARY KEY":
				column.PrimaryKeyValue = sql.NullBool{Bool: true, Valid: true}
			case "UNIQUE":
				// 复合唯一约束不能等价为单列 unique 标签，只标记真正的单列约束。
				if columnCount == 1 {
					column.UniqueValue = sql.NullBool{Bool: true, Valid: true}
				}
			}
		}
		if err := constraintRows.Err(); err != nil {
			return err
		}
		// AutoMigrate matches ColumnType.Name against the model's exact
		// DBName. Return logical names only for model-declared columns; raw
		// table metadata keeps its physical names. Constraint lookup above
		// deliberately used physical names throughout.
		if stmt.Schema != nil {
			for _, field := range stmt.Schema.Fields {
				if column := byName[m.dialector.catalogName(field.DBName)]; column != nil {
					column.NameValue.String = field.DBName
				}
			}
		}
		return nil
	})
	return columnTypes, err
}

// GORM treats a comment difference as a reason to alter the entire column.
// Compare the other attributes on a private session, leaving the cached model
// intact. A real AlterColumn already writes the comment in its transaction.
func (m Migrator) migrateColumnWithComment(value interface{}, field *schema.Field, column gorm.ColumnType) error {
	current, known := column.Comment()
	changeComment := known && !field.PrimaryKey && current != field.Comment
	// Older releases created longtext for unsized uniqueIndex strings. A
	// new default length must not truncate existing data during AutoMigrate.
	keepLongText := m.dialector.DatabaseMode() == ModeMySQL && field.DataType == schema.String &&
		field.Size == 0 && field.TagSettings["TYPE"] == "" && field.TagSettings["UNIQUEINDEX"] != "" &&
		strings.EqualFold(column.DatabaseTypeName(), "longtext")
	if !changeComment && !keepLongText {
		return m.Migrator.MigrateColumn(value, field, column)
	}

	comparison := *field
	comparison.Comment = current
	change := &columnChange{Migrator: m}
	if keepLongText {
		// Keep the type for both comparison and any MODIFY triggered by a
		// different attribute. AlterColumn otherwise re-reads the cached model.
		comparison.DataType = "longtext"
		change.alterType = m.DataTypeOf(&comparison)
	}
	base := m.Migrator
	base.DB = m.DB.Session(&gorm.Session{})
	base.DB.Dialector = columnChangeDialector{Dialector: m.DB.Dialector, change: change}
	if err := base.MigrateColumn(value, &comparison, column); err != nil || change.altered || !changeComment {
		return err
	}
	return m.RunWithValue(value, func(stmt *gorm.Statement) error {
		return m.commentColumn(stmt, field)
	})
}

// MigrateColumn resolves the migrator again through DB.Migrator(). Observe
// that one call without duplicating GORM's type, default or uniqueness rules.
type columnChangeDialector struct {
	gorm.Dialector
	change *columnChange
}

func (d columnChangeDialector) Migrator(*gorm.DB) gorm.Migrator { return d.change }

type columnChange struct {
	Migrator
	alterType string
	altered   bool
}

func (c *columnChange) AlterColumn(value interface{}, name string) error {
	c.altered = true
	return c.Migrator.alterColumn(value, name, c.alterType)
}

// V9R2 Oracle may expose built-in types as pg_catalog.varchar in
// information_schema. GORM compares this name with VARCHAR2(...) and would
// otherwise ALTER an unchanged column on every AutoMigrate. Normalize only
// known built-ins in system catalogs; application-defined types retain their
// qualified names. Keep the length/precision metadata for real size changes.
func normalizeCatalogDataType(dataType string) string {
	normalized := strings.ToLower(strings.TrimSpace(dataType))
	for _, prefix := range []string{"pg_catalog.", "sys_catalog."} {
		if strings.HasPrefix(normalized, prefix) {
			base := strings.TrimPrefix(normalized, prefix)
			if _, builtin := kingbaseTypeAliases[base]; builtin {
				return base
			}
		}
	}
	return dataType
}

// completeColumnTypeMetadata prevents GORM v1.31.1's ColumnType accessors from
// falling through to a nil *sql.ColumnType. information_schema correctly returns
// NULL length/precision for types where the concept does not apply (for example
// bigint), but the upstream accessors before the nil-guard fix still call
// SQLColumnType.Length/DecimalSize/ScanType in that case.
//
// Keep unknown/not-applicable flags unknown. A zero-valued database/sql
// descriptor safely reports (0,false) instead of fabricating known zero sizes.
func completeColumnTypeMetadata(column *migrator.ColumnType, dataType string) {
	if column.SQLColumnType == nil {
		column.SQLColumnType = &sql.ColumnType{}
	}
	if column.ScanTypeValue == nil {
		column.ScanTypeValue = scanTypeForDatabaseType(dataType)
	}
}

func scanTypeForDatabaseType(dataType string) reflect.Type {
	normalized := strings.ToLower(dataType)
	switch {
	case strings.Contains(normalized, "bool"):
		return reflect.TypeOf(false)
	case strings.Contains(normalized, "int"):
		return reflect.TypeOf(int64(0))
	case strings.Contains(normalized, "decimal"), strings.Contains(normalized, "numeric"),
		strings.Contains(normalized, "number"), strings.Contains(normalized, "float"),
		strings.Contains(normalized, "double"), strings.Contains(normalized, "real"):
		return reflect.TypeOf(float64(0))
	case strings.Contains(normalized, "time"), normalized == "date":
		return reflect.TypeOf(time.Time{})
	case strings.Contains(normalized, "blob"), strings.Contains(normalized, "binary"), normalized == "bytea":
		return reflect.TypeOf([]byte(nil))
	default:
		return reflect.TypeOf("")
	}
}

func buildColumnTypeName(dataType string, length, precision, scale, datetimePrecision sql.NullInt64) string {
	lower := strings.ToLower(dataType)
	switch {
	case length.Valid && length.Int64 > 0 && (strings.Contains(lower, "char") || strings.Contains(lower, "binary")):
		return fmt.Sprintf("%s(%d)", lower, length.Int64)
	case precision.Valid && (lower == "decimal" || lower == "numeric" || lower == "number"):
		if scale.Valid {
			return fmt.Sprintf("%s(%d,%d)", lower, precision.Int64, scale.Int64)
		}
		return fmt.Sprintf("%s(%d)", lower, precision.Int64)
	case datetimePrecision.Valid && (strings.Contains(lower, "timestamp") || strings.Contains(lower, "datetime")):
		return fmt.Sprintf("%s(%d)", lower, datetimePrecision.Int64)
	default:
		return lower
	}
}

func normalizeDefaultValue(value sql.NullString, mode Mode) sql.NullString {
	if !value.Valid {
		return value
	}
	normalized := strings.TrimSpace(value.String)
	// KingbaseES compatibility (KB-META-011): the catalog often stores a
	// literal as 'x'::character varying. Only remove a top-level server cast;
	// a value such as 'scheme::value' must retain the :: inside its quotes.
	if cast := topLevelTypeCastIndex(normalized); cast >= 0 {
		normalized = normalized[:cast]
	}
	if mode == ModeOracle && strings.EqualFold(strings.TrimSpace(normalized), "NULL") {
		// Oracle can expose DEFAULT NULL as NULL::pg_catalog.varchar. Only
		// the unquoted SQL expression is absent for GORM's default comparison.
		return sql.NullString{}
	}
	if len(normalized) >= 2 && normalized[0] == '\'' && normalized[len(normalized)-1] == '\'' {
		normalized = strings.ReplaceAll(normalized[1:len(normalized)-1], "''", "'")
	}
	return sql.NullString{String: normalized, Valid: true}
}

func topLevelTypeCastIndex(value string) int {
	var quote byte
	depth := 0
	for index := 0; index+1 < len(value); index++ {
		current := value[index]
		if quote != 0 {
			if current == quote {
				if index+1 < len(value) && value[index+1] == quote {
					index++
					continue
				}
				quote = 0
			}
			continue
		}
		switch current {
		case '\'', '"':
			quote = current
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ':':
			if depth == 0 && value[index+1] == ':' {
				return index
			}
		}
	}
	return -1
}

const columnConstraintMetadataSQL = `
SELECT kcu.column_name, tc.constraint_type,
       count(*) OVER (PARTITION BY tc.constraint_schema, tc.table_name, tc.constraint_name)
FROM information_schema.table_constraints AS tc
JOIN information_schema.key_column_usage AS kcu
  ON kcu.constraint_catalog = tc.constraint_catalog
 AND kcu.constraint_schema = tc.constraint_schema
 AND kcu.constraint_name = tc.constraint_name
 AND kcu.table_name = tc.table_name
WHERE tc.constraint_schema = ? AND tc.table_name = ?
  AND tc.constraint_type IN ('PRIMARY KEY', 'UNIQUE')
ORDER BY tc.constraint_name, kcu.ordinal_position`
