package kingbase

import (
	"database/sql"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Keep catalog predicates and destructive DDL on the same physical table.
// Unqualified migration targets use CURRENT_SCHEMA(), just like ColumnTypes.
// A bare index name could otherwise resolve to a later search_path entry.
type migrationTable struct {
	schema string
	name   string
}

func (m Migrator) resolveMigrationTable(stmt *gorm.Statement) (migrationTable, error) {
	namespace, table := m.catalogTable(stmt, stmt.Table)
	target := migrationTable{name: table}
	if explicit, ok := namespace.(string); ok {
		target.schema = explicit
	} else if err := m.queryRaw("SELECT CURRENT_SCHEMA()").Scan(&target.schema).Error; err != nil {
		return target, m.metadataError("CURRENT_SCHEMA", err)
	}
	if target.schema == "" || target.name == "" {
		return target, fmt.Errorf("kingbase: cannot resolve migration table %q", stmt.Table)
	}
	return target, nil
}

// Quote each physical name exactly once. A dot inside a catalog name is
// part of that identifier, never a request to change the target schema.
func (m Migrator) ddlIdentifier(parts ...string) clause.Column {
	quote := "`"
	if m.dialector.DatabaseMode() == ModeOracle {
		quote = `"`
	}
	quoted := make([]string, len(parts))
	for i, part := range parts {
		quoted[i] = quote + strings.ReplaceAll(part, quote, quote+quote) + quote
	}
	return clause.Column{Name: strings.Join(quoted, "."), Raw: true}
}

// Pin all lookups and DDL in one operation to the same connection.
// DryRun still checks the catalog but must not begin a transaction or lock.
func (m Migrator) migrationTransaction(apply func(Migrator) error) error {
	if m.DB.DryRun {
		return apply(m)
	}
	return m.DB.Transaction(func(tx *gorm.DB) error {
		m.Migrator.Config.DB = tx
		return apply(m)
	})
}

func (m Migrator) withLockedTable(stmt *gorm.Statement, apply func(Migrator, migrationTable) error) error {
	return m.migrationTransaction(func(m Migrator) error {
		target, err := m.resolveMigrationTable(stmt)
		if err != nil {
			return err
		}
		if !m.DB.DryRun {
			if err := m.DB.Exec("LOCK TABLE ? IN SHARE UPDATE EXCLUSIVE MODE", m.ddlIdentifier(target.schema, target.name)).Error; err != nil {
				return err
			}
		}
		return apply(m, target)
	})
}

func (m Migrator) dropColumnUnique(stmt *gorm.Statement, column, name string) error {
	return m.withLockedTable(stmt, func(m Migrator, target migrationTable) error {
		var matches []string
		err := m.queryRaw(singleColumnUniquePredicate+" AND con.conname = ?",
			target.schema, target.name, m.dialector.catalogName(column), m.dialector.catalogName(name)).Scan(&matches).Error
		if err != nil {
			return m.metadataError("MigrateColumnUnique", err)
		}
		if len(matches) == 0 {
			return nil
		}
		return m.DB.Exec("ALTER TABLE ? DROP CONSTRAINT ?",
			m.ddlIdentifier(target.schema, target.name), m.ddlIdentifier(matches[0])).Error
	})
}

// A constraint on a has-many or join table belongs to the table determined
// by GORM, not to the TableExpr of the model from which it was reached.
func constraintOwner(stmt *gorm.Statement, table string) *gorm.Statement {
	if table == stmt.Table || (stmt.Schema != nil && table == stmt.Schema.Table) {
		return stmt
	}
	return &gorm.Statement{DB: stmt.DB, Table: table}
}

func (m Migrator) DropConstraint(value interface{}, name string) error {
	return m.RunWithValue(value, func(stmt *gorm.Statement) error {
		constraint, table := m.GuessConstraintInterfaceAndTable(stmt, name)
		if constraint != nil {
			name = constraint.GetName()
		}
		target, err := m.resolveMigrationTable(constraintOwner(stmt, table))
		if err != nil {
			return err
		}
		return m.DB.Exec("ALTER TABLE ? DROP CONSTRAINT ?",
			m.ddlIdentifier(target.schema, target.name), m.ddlIdentifier(name)).Error
	})
}

// Only an attached UNIQUE constraint on this table may be dropped in
// place of the index. A constraint on another table can reference the same
// index through conindid, so conrelid and contype are both required.
const indexOwnerSQL = `
SELECT idx.relname AS index_name, con.conname AS unique_name
FROM pg_catalog.pg_index AS ind
JOIN pg_catalog.pg_class AS tbl ON tbl.oid = ind.indrelid
JOIN pg_catalog.pg_namespace AS ns ON ns.oid = tbl.relnamespace
JOIN pg_catalog.pg_class AS idx ON idx.oid = ind.indexrelid AND idx.relnamespace = ns.oid
LEFT JOIN pg_catalog.pg_constraint AS con
  ON con.conindid = idx.oid AND con.conrelid = tbl.oid AND con.contype = 'u'
WHERE ns.nspname = ? AND tbl.relname = ? AND idx.relname = ?`

func (m Migrator) changeIndex(value interface{}, name string, renameTo *string) error {
	return m.RunWithValue(value, func(stmt *gorm.Statement) error {
		if stmt.Schema != nil {
			if index := stmt.Schema.LookIndex(name); index != nil {
				name = index.Name
			}
		}
		return m.withLockedTable(stmt, func(m Migrator, target migrationTable) error {
			var owners []struct {
				IndexName  string         `gorm:"column:index_name"`
				UniqueName sql.NullString `gorm:"column:unique_name"`
			}
			if err := m.queryRaw(indexOwnerSQL, target.schema, target.name, m.dialector.catalogName(name)).Scan(&owners).Error; err != nil {
				return m.metadataError("index ownership", err)
			}
			if len(owners) != 1 {
				return fmt.Errorf("kingbase: cannot identify index %q on table %q.%q", name, target.schema, target.name)
			}
			index := m.ddlIdentifier(target.schema, owners[0].IndexName)
			if renameTo != nil {
				return m.DB.Exec("ALTER INDEX ? RENAME TO ?", index, m.ddlIdentifier(*renameTo)).Error
			}
			if constraint := owners[0].UniqueName; constraint.Valid {
				return m.DB.Exec("ALTER TABLE ? DROP CONSTRAINT ?",
					m.ddlIdentifier(target.schema, target.name), m.ddlIdentifier(constraint.String)).Error
			}
			return m.DB.Exec("DROP INDEX ?", index).Error
		})
	})
}

func (m Migrator) DropIndex(value interface{}, name string) error {
	return m.changeIndex(value, name, nil)
}

func (m Migrator) RenameIndex(value interface{}, oldName, newName string) error {
	return m.changeIndex(value, oldName, &newName)
}
