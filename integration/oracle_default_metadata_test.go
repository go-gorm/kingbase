package integration_test

import (
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
)

// The catalog distinguishes a quoted string containing NULL from a SQL NULL
// default. In Oracle compatibility an empty default depends on the session.
func TestOracleNullDefaultMetadata(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		if mode.mode != kingbase.ModeOracle {
			t.Skip("Oracle default semantics")
		}
		type columnDefault struct {
			value string
			valid bool
		}
		for _, flag := range []string{"on", "off"} {
			t.Run(flag, func(t *testing.T) {
				withModelSchema(t, db, func(tx *gorm.DB) {
					if err := tx.Exec("SET LOCAL ora_input_emptystr_isnull = " + flag).Error; err != nil {
						t.Fatal(err)
					}
					if err := tx.Exec(`CREATE TABLE kb_oracle_defaults (
						plain varchar(16), explicit_null varchar(16) DEFAULT NULL,
						empty_default varchar(16) DEFAULT '', literal_null varchar(16) DEFAULT 'NULL',
						ordinary varchar(16) DEFAULT '123')`).Error; err != nil {
						t.Fatal(err)
					}
					columns, err := tx.Migrator().ColumnTypes("kb_oracle_defaults")
					if err != nil {
						t.Fatal(err)
					}
					want := map[string]columnDefault{
						"plain": {}, "explicit_null": {}, "empty_default": {valid: flag == "off"},
						"literal_null": {value: "NULL", valid: true}, "ordinary": {value: "123", valid: true},
					}
					for _, column := range columns {
						value, valid := column.DefaultValue()
						if expected, ok := want[column.Name()]; !ok || expected != (columnDefault{value, valid}) {
							t.Errorf("%s default = (%q, %t), want %+v", column.Name(), value, valid, expected)
						}
						delete(want, column.Name())
					}
					if len(want) != 0 {
						t.Fatalf("missing columns: %v", want)
					}
				})
			})
		}
	})
}

func TestOracleNullDefaultMigrationIsIdempotent(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		if mode.mode != kingbase.ModeOracle {
			t.Skip("Oracle default semantics")
		}
		type noDefault struct {
			Name string `gorm:"size:16"`
		}
		type emptyDefault struct {
			Name string `gorm:"size:16;default:''"`
		}
		for _, flag := range []string{"on", "off"} {
			t.Run(flag, func(t *testing.T) {
				withModelSchema(t, db, func(tx *gorm.DB) {
					if err := tx.Exec("SET LOCAL ora_input_emptystr_isnull = " + flag).Error; err != nil {
						t.Fatal(err)
					}
					if err := tx.Table("kb_oracle_default_migration").AutoMigrate(&noDefault{}); err != nil {
						t.Fatal(err)
					}
					if err := tx.Exec("ALTER TABLE kb_oracle_default_migration ALTER COLUMN name SET DEFAULT NULL").Error; err != nil {
						t.Fatal(err)
					}
					var statements []string
					trace := tx.Session(&gorm.Session{Logger: migrationTraceLogger{Interface: tx.Logger, statements: &statements}})
					repeat := func(model interface{}) {
						t.Helper()
						statements = nil
						if err := trace.Table("kb_oracle_default_migration").AutoMigrate(model); err != nil {
							t.Fatal(err)
						}
						for _, statement := range statements {
							if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(statement)), "ALTER TABLE") {
								t.Errorf("%T repeatedly altered an equivalent default: %s", model, statement)
							}
						}
					}
					repeat(&noDefault{})
					if err := tx.Exec("ALTER TABLE kb_oracle_default_migration ALTER COLUMN name SET DEFAULT 'before'").Error; err != nil {
						t.Fatal(err)
					}
					if err := tx.Table("kb_oracle_default_migration").AutoMigrate(&emptyDefault{}); err != nil {
						t.Fatal(err)
					}
					columns, err := tx.Migrator().ColumnTypes("kb_oracle_default_migration")
					if err != nil || len(columns) != 1 {
						t.Fatalf("migrated columns=%v error=%v", columns, err)
					}
					if value, valid := columns[0].DefaultValue(); value != "" || valid != (flag == "off") {
						t.Errorf("migrated default=(%q,%t), want (%q,%t)", value, valid, "", flag == "off")
					}
					repeat(&emptyDefault{})
				})
			})
		}
	})
}
