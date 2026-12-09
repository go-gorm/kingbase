// 本文件包含改列及默认值修改失败时的原子性测试。
package integration_test

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kingbase.com/gokb"
)

type alterAtomicInitial struct {
	ID   uint   `gorm:"primaryKey"`
	Name string `gorm:"size:16;not null;default:old;comment:before"`
}

// TableName 返回该测试模型使用的固定表名。
func (alterAtomicInitial) TableName() string { return "gorm_kb_accept_alter_atomicity" }

type alterAtomicUpgrade struct {
	ID   uint   `gorm:"primaryKey"`
	Name string `gorm:"size:64;default:new;comment:after"`
}

// TableName 返回该测试模型使用的固定表名。
func (alterAtomicUpgrade) TableName() string { return (alterAtomicInitial{}).TableName() }

type alterAtomicBadDefault struct {
	ID   uint   `gorm:"primaryKey"`
	Name string `gorm:"size:64;default:gorm_kb_alter_missing_default_1128();comment:after"`
}

// TableName 返回该测试模型使用的固定表名。
func (alterAtomicBadDefault) TableName() string { return (alterAtomicInitial{}).TableName() }

type alterAtomicDefinition struct {
	Length   int64
	Nullable string
	Default  sql.NullString
	Comment  sql.NullString
}

// Read the server catalog independently of the migrator under test. Defaults
// and comments can be NULL after an unsuccessful MySQL MODIFY COLUMN.
func readAlterAtomicDefinition(t *testing.T, db *gorm.DB) alterAtomicDefinition {
	t.Helper()
	var got alterAtomicDefinition
	err := db.Raw(`SELECT c.character_maximum_length, c.is_nullable, c.column_default,
       pg_catalog.col_description(tbl.oid, c.ordinal_position::integer)
FROM information_schema.columns c
JOIN pg_catalog.pg_namespace ns ON ns.nspname = c.table_schema
JOIN pg_catalog.pg_class tbl ON tbl.relnamespace = ns.oid AND tbl.relname = c.table_name AND tbl.relkind = 'r'
WHERE c.table_schema = CURRENT_SCHEMA() AND c.table_name = ? AND c.column_name = 'name'`,
		(alterAtomicInitial{}).TableName()).Row().Scan(&got.Length, &got.Nullable, &got.Default, &got.Comment)
	if err != nil {
		t.Fatalf("read column definition: %v", err)
	}
	return got
}

// prepareAlterAtomicFixture 创建改列原子性夹具并读取初始列定义。
func prepareAlterAtomicFixture(t *testing.T, db *gorm.DB) alterAtomicDefinition {
	t.Helper()
	resetAcceptanceTables(t, db, &alterAtomicInitial{})
	if err := db.Create(&alterAtomicInitial{Name: "preserved"}).Error; err != nil {
		t.Fatal(err)
	}
	before := readAlterAtomicDefinition(t, db)
	if before.Length != 16 || before.Nullable != "NO" || !before.Default.Valid || before.Comment != (sql.NullString{String: "before", Valid: true}) {
		t.Fatalf("unexpected initial column: %+v", before)
	}
	return before
}

// requireAlterAtomicData 检查改列后已有行的数据保持预期。
func requireAlterAtomicData(t *testing.T, db *gorm.DB, want string) {
	t.Helper()
	var names []string
	if err := db.Table((alterAtomicInitial{}).TableName()).Order("id").Pluck("name", &names).Error; err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != want {
		t.Fatalf("existing data: %v, want [%s]", names, want)
	}
}

// requireAlterDefaultError 检查不合法默认值的数据库错误。
func requireAlterDefaultError(t *testing.T, err error) {
	t.Helper()
	var sdkError *gokb.Error
	if !errors.As(err, &sdkError) || string(sdkError.Code) != "42883" {
		t.Fatalf("missing-default-function error lost: %v", err)
	}
}

// TestAlterColumnAtomicity 检查修改列失败后数据及列定义的原子性。
func TestAlterColumnAtomicity(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, api := range []string{"direct", "auto-migrate"} {
			alter := func(tx *gorm.DB, model interface{}) error {
				if api == "auto-migrate" {
					return tx.AutoMigrate(model)
				}
				return tx.Migrator().AlterColumn(model, "Name")
			}
			t.Run("success/"+api, func(t *testing.T) {
				prepareAlterAtomicFixture(t, db)
				if err := alter(db, &alterAtomicUpgrade{}); err != nil {
					t.Fatal(err)
				}
				after := readAlterAtomicDefinition(t, db)
				if after.Length != 64 || after.Nullable != "YES" || after.Comment != (sql.NullString{String: "after", Valid: true}) {
					t.Fatalf("incomplete successful alteration: %+v", after)
				}
				requireAlterAtomicData(t, db, "preserved")
				// Let the server apply its default, rather than GORM filling it.
				var defaultName string
				if err := db.Raw("INSERT INTO ? (id) VALUES (DEFAULT) RETURNING name", clause.Table{Name: (alterAtomicInitial{}).TableName()}).Row().Scan(&defaultName); err != nil || defaultName != "new" {
					t.Fatalf("server default: name=%q error=%v", defaultName, err)
				}
				var statements []string
				repeat := db.Session(&gorm.Session{Logger: migrationTraceLogger{Interface: db.Logger, statements: &statements}})
				if err := repeat.AutoMigrate(&alterAtomicUpgrade{}); err != nil {
					t.Fatal(err)
				}
				for _, statement := range statements {
					upper := strings.ToUpper(strings.TrimSpace(statement))
					if strings.HasPrefix(upper, "ALTER ") || strings.HasPrefix(upper, "COMMENT ") {
						t.Fatalf("repeat migration changed the column: %s", statement)
					}
				}
				t.Logf("committed length=%d nullable=%s default=%q comment=%q; existing data preserved; repeat migration emitted no column DDL", after.Length, after.Nullable, defaultName, after.Comment.String)
			})
			t.Run("default-failure/"+api, func(t *testing.T) {
				before := prepareAlterAtomicFixture(t, db)
				err := alter(db, &alterAtomicBadDefault{})
				requireAlterDefaultError(t, err)
				after := readAlterAtomicDefinition(t, db)
				if after != before {
					t.Fatalf("default failure left a partial alteration: before=%+v after=%+v error=%v", before, after, err)
				}
				requireAlterAtomicData(t, db, "preserved")
				t.Logf("SQLSTATE=42883; entire column restored: %+v; existing data preserved", after)
			})
			t.Run("comment-failure/"+api, func(t *testing.T) {
				before := prepareAlterAtomicFixture(t, db)
				injected := errors.New("injected column comment failure")
				const callbackName = "kingbase:test_alter_comment_failure"
				triggered := false
				// The type/default DDL executes on the real database. Fail only
				// the final comment through GORM's public callback API.
				if err := db.Callback().Raw().Before("gorm:raw").Register(callbackName, func(tx *gorm.DB) {
					if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(tx.Statement.SQL.String())), "COMMENT ON COLUMN ") {
						triggered = true
						tx.AddError(injected)
					}
				}); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := db.Callback().Raw().Remove(callbackName); err != nil {
						t.Error(err)
					}
				}()
				err := alter(db, &alterAtomicUpgrade{})
				if !triggered || !errors.Is(err, injected) {
					t.Fatalf("comment failure not preserved: triggered=%t error=%v", triggered, err)
				}
				after := readAlterAtomicDefinition(t, db)
				if after != before {
					t.Fatalf("comment failure left a partial alteration: before=%+v after=%+v", before, after)
				}
				requireAlterAtomicData(t, db, "preserved")
				t.Logf("final comment error preserved; preceding real DDL rolled back: %+v; existing data preserved", after)
			})
		}
		t.Run("outer-transaction-rollback", func(t *testing.T) {
			before := prepareAlterAtomicFixture(t, db)
			rollback := errors.New("rollback the owning transaction")
			err := db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Migrator().AlterColumn(&alterAtomicUpgrade{}, "Name"); err != nil {
					return err
				}
				if got := readAlterAtomicDefinition(t, tx); got.Length != 64 {
					t.Fatalf("outer transaction did not see alteration: %+v", got)
				}
				return rollback
			})
			if !errors.Is(err, rollback) || readAlterAtomicDefinition(t, db) != before {
				t.Fatalf("AlterColumn escaped the owning transaction: %v", err)
			}
			requireAlterAtomicData(t, db, "preserved")
			t.Log("successful AlterColumn remained under caller transaction control and rolled back with it")
		})
		t.Run("outer-transaction-recover", func(t *testing.T) {
			before := prepareAlterAtomicFixture(t, db)
			if err := db.Transaction(func(tx *gorm.DB) error {
				err := tx.Migrator().AlterColumn(&alterAtomicBadDefault{}, "Name")
				requireAlterDefaultError(t, err)
				if got := readAlterAtomicDefinition(t, tx); got != before {
					t.Fatalf("failed nested alteration was not restored: %+v", got)
				}
				return tx.Model(&alterAtomicInitial{}).Where("name = ?", "preserved").Update("name", "outer-committed").Error
			}); err != nil {
				t.Fatalf("outer transaction unusable after failed AlterColumn: %v", err)
			}
			if got := readAlterAtomicDefinition(t, db); got != before {
				t.Fatalf("outer commit retained failed alteration: %+v", got)
			}
			requireAlterAtomicData(t, db, "outer-committed")
			t.Log("failed AlterColumn rolled back to its savepoint; outer transaction remained usable and committed its own update")
		})
		t.Run("dry-run", func(t *testing.T) {
			before := prepareAlterAtomicFixture(t, db)
			var statements []string
			dry := db.Session(&gorm.Session{DryRun: true, Logger: migrationTraceLogger{Interface: db.Logger, statements: &statements}})
			if err := dry.Migrator().AlterColumn(&alterAtomicUpgrade{}, "Name"); err != nil {
				t.Fatal(err)
			}
			if len(statements) != 3 || !strings.Contains(strings.ToUpper(statements[1]), "SET DEFAULT") || !strings.HasPrefix(strings.ToUpper(statements[2]), "COMMENT ON COLUMN") {
				t.Fatalf("DryRun did not generate the complete alteration: %v", statements)
			}
			if got := readAlterAtomicDefinition(t, db); got != before {
				t.Fatalf("DryRun changed the column: %+v", got)
			}
			requireAlterAtomicData(t, db, "preserved")
			t.Log("DryRun generated all three statements without changing the real column or data")
		})
		if db.Migrator().HasTable(&alterAtomicInitial{}) {
			t.Fatal("AlterColumn fixtures were not cleaned up")
		}
	})
}
