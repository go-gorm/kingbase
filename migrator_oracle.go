package kingbase

import (
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// Oracle 模式使用 SQL 标准 identity 元信息，不能套用 MySQL 的 EXTRA。
// 这与 NUMBER(...) IDENTITY 的 DDL 修复相配合，可让重复 AutoMigrate 识别已有 identity。
const oracleColumnMetadataSQL = `
SELECT c.column_name, c.data_type, c.character_maximum_length,
       c.numeric_precision, c.numeric_scale, c.datetime_precision,
       c.column_default, c.is_nullable, COALESCE(c.is_identity, 'NO'), d.description
FROM information_schema.columns AS c
LEFT JOIN pg_catalog.pg_namespace AS n ON n.nspname = c.table_schema
LEFT JOIN pg_catalog.pg_class AS t ON t.relnamespace = n.oid AND t.relname = c.table_name
LEFT JOIN pg_catalog.pg_description AS d ON d.objoid = t.oid AND d.objsubid = c.ordinal_position
WHERE c.table_schema = ? AND c.table_name = ?
ORDER BY c.ordinal_position`

func (m Migrator) migrateOracleColumn(value interface{}, field *schema.Field, column gorm.ColumnType) error {
	literal, isString := field.DefaultValueInterface.(string)
	if !field.PrimaryKey && field.HasDefaultValue && field.GORMDataType == schema.String && isString && literal == "" {
		var setting string
		if err := m.queryRaw("SHOW ora_input_emptystr_isnull").Row().Scan(&setting); err != nil {
			return err
		}
		if setting == "on" {
			// Compare the effective SQL NULL default while preserving the cached
			// model field and the original tag used to build DDL and INSERTs.
			comparison := *field
			comparison.DefaultValue = "NULL"
			comparison.DefaultValueInterface = nil
			field = &comparison
		}
	}
	return m.migrateColumnWithComment(value, field, column)
}
