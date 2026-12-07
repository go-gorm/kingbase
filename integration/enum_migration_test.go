// 本文件包含MySQL 枚举列变化的迁移和诊断测试。
package integration_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"kingbase.com/gokb"
)

type enumInitial struct {
	ID     int    `gorm:"primaryKey;autoIncrement:false"`
	Status string `gorm:"type:enum('Alpha','beta','READY');not null;default:Alpha;comment:enum initial"`
}

// TableName 返回该测试模型使用的固定表名。
func (enumInitial) TableName() string { return "gorm_kb_accept_enum_migration" }

type enumExpanded struct {
	ID     int    `gorm:"primaryKey;autoIncrement:false"`
	Status string `gorm:"type:enum('Alpha','beta','READY','PAUSED');not null;default:READY;comment:enum expanded"`
}

// TableName 返回该测试模型使用的固定表名。
func (enumExpanded) TableName() string { return (enumInitial{}).TableName() }

type enumReordered struct {
	ID     int    `gorm:"primaryKey;autoIncrement:false"`
	Status string `gorm:"type:enum('READY','beta','ALPHA','PAUSED');not null;default:READY;comment:enum expanded"`
}

// TableName 返回该测试模型使用的固定表名。
func (enumReordered) TableName() string { return (enumInitial{}).TableName() }

type enumEscaped struct {
	ID     int    `gorm:"primaryKey;autoIncrement:false"`
	Status string `gorm:"type:enum('a,b','can''t',E'path\\\\value',E'\\q',E'\\x41',E'\\u4E2D')"`
}

// TableName 返回该测试模型使用的固定表名。
func (enumEscaped) TableName() string { return "gorm_kb_accept_enum_escaped" }

// assertEnumDefinition 检查枚举列的实际定义。
func assertEnumDefinition(t *testing.T, db *gorm.DB, model interface{}, wanted string) {
	t.Helper()
	columns, err := db.Migrator().ColumnTypes(model)
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range columns {
		if column.Name() == "status" {
			definition, known := column.ColumnType()
			if !known || definition != wanted {
				t.Fatalf("ENUM definition: got=(%q,%t) want=%q", definition, known, wanted)
			}
			return
		}
	}
	t.Fatal("ENUM definition: missing status")
}

// assertNoEnumDDL 检查兼容枚举列不会触发多余 DDL。
func assertNoEnumDDL(t *testing.T, db *gorm.DB, model interface{}) {
	t.Helper()
	var statements []string
	tx := db.Session(&gorm.Session{Logger: migrationTraceLogger{Interface: db.Logger, statements: &statements}})
	if err := tx.AutoMigrate(model); err != nil {
		t.Fatal(err)
	}
	for _, statement := range statements {
		upper := strings.ToUpper(strings.TrimSpace(statement))
		for _, prefix := range []string{"ALTER ", "CREATE ", "DROP ", "COMMENT "} {
			if strings.HasPrefix(upper, prefix) {
				t.Fatalf("unchanged ENUM emitted DDL: %s", statement)
			}
		}
	}
}

// TestMySQLEnumMigration 检查 MySQL 枚举列迁移和成员变化。
func TestMySQLEnumMigration(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		if mode.name != "mysql" {
			t.Skip("MySQL inline ENUM")
		}
		resetAcceptanceTables(t, db, &enumInitial{})
		input := []enumInitial{{1, "Alpha"}, {2, "beta"}, {3, "READY"}}
		if err := db.Create(&input).Error; err != nil {
			t.Fatal(err)
		}
		assertNoEnumDDL(t, db, &enumInitial{})
		if err := db.AutoMigrate(&enumExpanded{}); err != nil {
			t.Fatalf("expand ENUM: %v", err)
		}
		assertEnumDefinition(t, db, &enumExpanded{}, "enum('Alpha','beta','READY','PAUSED')")
		if err := db.Create(&enumExpanded{4, "PAUSED"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&enumExpanded{ID: 5}).Error; err != nil {
			t.Fatal(err)
		}
		assertNoEnumDDL(t, db, &enumExpanded{})
		if err := db.AutoMigrate(&enumReordered{}); err != nil {
			t.Fatalf("change member case and order: %v", err)
		}
		columns, err := db.Migrator().ColumnTypes(&enumReordered{})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, column := range columns {
			if column.Name() == "status" {
				found = true
				kind, known := column.ColumnType()
				if !known || kind != "enum('READY','beta','ALPHA','PAUSED')" || column.DatabaseTypeName() != "enum" {
					t.Fatalf("ENUM metadata = %q,%t type=%q", kind, known, column.DatabaseTypeName())
				}
				if value, known := column.DefaultValue(); !known || value != "READY" {
					t.Fatalf("ENUM default=(%q,%t)", value, known)
				}
				if value, known := column.Nullable(); !known || value {
					t.Fatalf("ENUM nullable=(%t,%t)", value, known)
				}
				if value, known := column.Comment(); !known || value != "enum expanded" {
					t.Fatalf("ENUM comment=(%q,%t)", value, known)
				}
			}
		}
		if !found {
			t.Fatal("status metadata missing")
		}
		var rows []enumInitial
		if err := db.Order("id").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		wanted := []enumInitial{{1, "ALPHA"}, {2, "beta"}, {3, "READY"}, {4, "PAUSED"}, {5, "READY"}}
		if !reflect.DeepEqual(rows, wanted) {
			t.Fatalf("ENUM persisted rows=%v want=%v", rows, wanted)
		}
		assertNoEnumDDL(t, db, &enumReordered{})
		t.Run("quoted-and-escaped-members", func(t *testing.T) {
			resetAcceptanceTables(t, db, &enumEscaped{})
			input := []enumEscaped{{1, "a,b"}, {2, "can't"}, {3, `path\value`}, {4, "q"}, {5, "A"}, {6, "中"}}
			if err := db.Create(&input).Error; err != nil {
				t.Fatal(err)
			}
			assertNoEnumDDL(t, db, &enumEscaped{})
			var actual []enumEscaped
			if err := db.Order("id").Find(&actual).Error; err != nil {
				t.Fatal(err)
			}
			wanted := []enumEscaped{{1, "a,b"}, {2, "can't"}, {3, `path\value`}, {4, "q"}, {5, "A"}, {6, "中"}}
			if !reflect.DeepEqual(actual, wanted) {
				t.Fatalf("escaped ENUM round trip=%q want=%q", actual, wanted)
			}
		})
	})
}

type enumConflicting struct {
	ID     int
	Status string `gorm:"type:enum('Alpha','alpha','READY')"`
}

// TableName 返回该测试模型使用的固定表名。
func (enumConflicting) TableName() string { return "gorm_kb_accept_enum_conflicting" }

// TestMySQLEnumConflictDiagnostic 检查不兼容枚举迁移的诊断。
func TestMySQLEnumConflictDiagnostic(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		if mode.name != "mysql" {
			t.Skip("MySQL inline ENUM")
		}
		var enabled string
		if err := db.Raw("SHOW enable_ci").Scan(&enabled).Error; err != nil {
			t.Fatal(err)
		}
		if !strings.EqualFold(enabled, "on") {
			t.Skip("requires the case-insensitive target instance")
		}
		model := &enumConflicting{}
		if err := db.Migrator().DropTable(model); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Migrator().DropTable(model); err != nil {
				t.Error(err)
			}
		})
		for _, translated := range []bool{false, true} {
			configured := db.Session(&gorm.Session{})
			configured.Config.TranslateError = translated
			err := configured.AutoMigrate(model)
			var server *gokb.Error
			if !errors.Is(err, kingbase.ErrEnumLabelConflict) || !errors.As(err, &server) || string(server.Code) != "23505" || server.Constraint != "_enum_typid_label_index" {
				t.Fatalf("ENUM conflict diagnostic, translated=%t: %v", translated, err)
			}
			var count int64
			if queryErr := db.Raw("SELECT count(*) FROM information_schema.tables WHERE table_schema=CURRENT_SCHEMA() AND table_name=?", model.TableName()).Scan(&count).Error; queryErr != nil || count != 0 {
				t.Fatalf("conflicting ENUM created a table: count=%d err=%v", count, queryErr)
			}
		}
	})
}
