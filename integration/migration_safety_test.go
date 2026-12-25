// 本文件包含元信息失败、唯一列变化和迁移中止测试。
package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
)

type migrationGuardBase struct {
	ID   uint   `gorm:"primaryKey"`
	Code string `gorm:"size:64"`
	Name string `gorm:"size:64"`
}

// TableName 返回该测试模型使用的固定表名。
func (migrationGuardBase) TableName() string { return "gorm_kb_accept_migration_guard" }

type migrationGuardUpgrade struct {
	ID   uint   `gorm:"primaryKey"`
	Code string `gorm:"size:64;unique"`
	// Exercise HasConstraint explicitly, even when Name has no UNIQUE to remove.
	Name string `gorm:"size:64;index:idx_kb_migration_guard_name;check:chk_kb_guard_name,name IS NOT NULL"`
}

// TableName 返回该测试模型使用的固定表名。
func (migrationGuardUpgrade) TableName() string { return (migrationGuardBase{}).TableName() }

type metadataFaultPool struct {
	gorm.ConnPool
	mu           sync.Mutex
	match        string
	fault        error
	triggered    bool
	afterFailure []string
}

// QueryContext 提供或拦截测试查询结果，验证查询与错误路径。
func (p *metadataFaultPool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	p.mu.Lock()
	fail := strings.Contains(strings.ToLower(query), p.match)
	if fail {
		p.triggered = true
	}
	p.mu.Unlock()
	if fail {
		return nil, p.fault
	}
	return p.ConnPool.QueryContext(ctx, query, args...)
}

// ExecContext 记录或拦截写入 SQL，验证执行及错误路径。
func (p *metadataFaultPool) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	p.mu.Lock()
	blocked := false
	if p.triggered {
		upper := strings.ToUpper(strings.TrimSpace(query))
		for _, prefix := range []string{"CREATE ", "ALTER ", "DROP ", "COMMENT ", "TRUNCATE "} {
			if strings.HasPrefix(upper, prefix) {
				p.afterFailure = append(p.afterFailure, query)
				blocked = true
				break
			}
		}
	}
	p.mu.Unlock()
	if blocked {
		return nil, errors.New("unsafe DDL reached the connection after metadata failure")
	}
	return p.ConnPool.ExecContext(ctx, query, args...)
}

// TestMigrationMetadataFailureStopsDDL 检查元信息查询失败时停止 DDL。
func TestMigrationMetadataFailureStopsDDL(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, item := range []struct{ name, match string }{
			{"table", "from information_schema.tables where"},
			{"column", "from information_schema.columns as c"},
			{"constraint", "from information_schema.table_constraints where"},
			{"index", "from pg_catalog.pg_indexes"},
		} {
			t.Run(item.name, func(t *testing.T) {
				resetAcceptanceTables(t, db, &migrationGuardBase{})
				original := migrationGuardBase{Code: "original", Name: "preserved"}
				if err := db.Create(&original).Error; err != nil {
					t.Fatal(err)
				}
				injected := errors.New("injected " + item.name + " metadata read failure")
				pool := &metadataFaultPool{ConnPool: db.Statement.ConnPool, match: item.match, fault: injected}
				faulted := db.Session(&gorm.Session{Context: context.Background()})
				faulted.Statement.ConnPool = pool
				err := faulted.AutoMigrate(&migrationGuardUpgrade{})
				if !pool.triggered {
					t.Fatalf("metadata fault was not exercised: %s", item.name)
				}
				if !errors.Is(err, injected) {
					t.Fatalf("metadata failure was lost: got=%v want=%v", err, injected)
				}
				if len(pool.afterFailure) != 0 {
					t.Fatalf("DDL attempted after metadata failure: %v", pool.afterFailure)
				}
				var stored migrationGuardBase
				if err := db.First(&stored, original.ID).Error; err != nil || stored.Code != "original" || stored.Name != "preserved" {
					t.Fatalf("existing data changed: %+v err=%v", stored, err)
				}
				if err := db.AutoMigrate(&migrationGuardUpgrade{}); err != nil {
					t.Fatalf("failed migration polluted original DB session: %v", err)
				}
			})
		}
	})
}

type uniqueColumnInitial struct {
	ID   uint
	Name string `gorm:"size:64"`
}

// TableName 返回该测试模型使用的固定表名。
func (uniqueColumnInitial) TableName() string { return "gorm_kb_accept_new_unique_column" }

type uniqueColumnUpgrade struct {
	ID   uint
	Name string  `gorm:"size:64"`
	Code *string `gorm:"size:64;unique;comment:business code"`
}

// TableName 返回该测试模型使用的固定表名。
func (uniqueColumnUpgrade) TableName() string { return (uniqueColumnInitial{}).TableName() }

// TestNewUniqueColumnMigratesConstraint 检查新增唯一字段时建立约束。
func TestNewUniqueColumnMigratesConstraint(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{TranslateError: true}, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		resetAcceptanceTables(t, db, &uniqueColumnInitial{})
		old := []uniqueColumnInitial{{Name: "first"}, {Name: "second"}}
		if err := db.Create(&old).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(&uniqueColumnUpgrade{}); err != nil {
			t.Fatal(err)
		}
		name := db.NamingStrategy.UniqueName((uniqueColumnInitial{}).TableName(), "code")
		if !db.Migrator().HasConstraint(&uniqueColumnUpgrade{}, name) {
			t.Fatalf("first migration omitted new unique constraint %q", name)
		}
		code := "unique-value"
		if err := db.Create(&uniqueColumnUpgrade{Name: "new", Code: &code}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&uniqueColumnUpgrade{Name: "duplicate", Code: &code}).Error; !errors.Is(err, gorm.ErrDuplicatedKey) {
			t.Fatalf("new unique column did not enforce uniqueness: %v", err)
		}
		var rows []uniqueColumnUpgrade
		if err := db.Order("id").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) != 3 || rows[0].Name != "first" || rows[1].Name != "second" || rows[0].Code != nil || rows[1].Code != nil {
			t.Fatalf("old data not preserved: %+v", rows)
		}
		var statements []string
		tx := db.Session(&gorm.Session{Logger: migrationTraceLogger{Interface: db.Logger, statements: &statements}})
		if err := tx.AutoMigrate(&uniqueColumnUpgrade{}); err != nil {
			t.Fatal(err)
		}
		for _, statement := range statements {
			upper := strings.ToUpper(strings.TrimSpace(statement))
			for _, prefix := range []string{"CREATE ", "ALTER ", "DROP ", "COMMENT "} {
				if strings.HasPrefix(upper, prefix) {
					t.Fatalf("repeat unique migration emitted DDL: %s", statement)
				}
			}
		}
		t.Run("overridden-table", func(t *testing.T) {
			const table = "gorm_kb_accept_unique_override"
			if err := db.Migrator().DropTable(table); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Migrator().DropTable(table); err != nil {
					t.Error(err)
				}
			})
			target := db.Table(table)
			if err := target.AutoMigrate(&uniqueColumnInitial{}); err != nil {
				t.Fatal(err)
			}
			if err := target.AutoMigrate(&uniqueColumnUpgrade{}); err != nil {
				t.Fatal(err)
			}
			overrideName := db.NamingStrategy.UniqueName(table, "code")
			if !target.Migrator().HasConstraint(&uniqueColumnUpgrade{}, overrideName) {
				t.Fatal("table override lost model unique constraint")
			}
		})
	})
}

// TestMetadataExistsAPIsReturnErrors 检查对象存在性查询正确返回元信息错误。
func TestMetadataExistsAPIsReturnErrors(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, test := range []struct {
			name, match string
			call        func(kingbase.Migrator) error
		}{
			{"table", "from information_schema.tables where", func(m kingbase.Migrator) error { _, err := m.HasTableWithError(&migrationGuardBase{}); return err }},
			{"column", "from information_schema.columns where", func(m kingbase.Migrator) error {
				_, err := m.HasColumnWithError(&migrationGuardBase{}, "code")
				return err
			}},
			{"constraint", "from information_schema.table_constraints where", func(m kingbase.Migrator) error {
				_, err := m.HasConstraintWithError(&migrationGuardBase{}, "missing")
				return err
			}},
			{"index", "from pg_catalog.pg_indexes", func(m kingbase.Migrator) error {
				_, err := m.HasIndexWithError(&migrationGuardBase{}, "missing")
				return err
			}},
			{"database", "select current_database()", func(m kingbase.Migrator) error { _, err := m.CurrentDatabaseWithError(); return err }},
		} {
			t.Run(test.name, func(t *testing.T) {
				injected := errors.New("explicit metadata API failure")
				pool := &metadataFaultPool{ConnPool: db.Statement.ConnPool, match: test.match, fault: injected}
				faulted := db.Session(&gorm.Session{Context: context.Background()})
				faulted.Statement.ConnPool = pool
				if err := test.call(faulted.Migrator().(kingbase.Migrator)); !errors.Is(err, injected) || !pool.triggered {
					t.Fatalf("explicit metadata error lost: %v triggered=%t", err, pool.triggered)
				}
			})
		}
	})
}

type uniqueColumnConflictingDefault struct {
	ID   uint
	Name string `gorm:"size:64"`
	Code string `gorm:"size:64;unique;default:collision"`
}

// TableName 返回该测试模型使用的固定表名。
func (uniqueColumnConflictingDefault) TableName() string { return (uniqueColumnInitial{}).TableName() }

// TestNewUniqueColumnRejectsConflictingDefault 检查新增唯一列与默认值冲突时返回错误。
func TestNewUniqueColumnRejectsConflictingDefault(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{TranslateError: true}, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		resetAcceptanceTables(t, db, &uniqueColumnInitial{})
		if err := db.Create(&[]uniqueColumnInitial{{Name: "first"}, {Name: "second"}}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(&uniqueColumnConflictingDefault{}); !errors.Is(err, gorm.ErrDuplicatedKey) {
			t.Fatalf("conflicting unique upgrade reported success/wrong error: %v", err)
		}
		var rows []uniqueColumnInitial
		if err := db.Order("id").Find(&rows).Error; err != nil || len(rows) != 2 || rows[0].Name != "first" || rows[1].Name != "second" {
			t.Fatalf("failed unique upgrade changed data: %+v err=%v", rows, err)
		}
	})
}
