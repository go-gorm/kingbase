// 本文件包含唯一约束名称、元信息错误和 DryRun 语句测试。
package integration_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kingbase.com/gokb"
)

type uniqueNamePlain struct {
	ID     int64  `gorm:"primaryKey;autoIncrement:false"`
	Code   string `gorm:"size:64"`
	Region string `gorm:"size:32"`
}

// TableName 返回该测试模型使用的固定表名。
func (uniqueNamePlain) TableName() string { return "probe" }

type uniqueNameRequired struct {
	ID     int64  `gorm:"primaryKey;autoIncrement:false"`
	Code   string `gorm:"size:64;unique"`
	Region string `gorm:"size:32"`
}

// TableName 返回该测试模型使用的固定表名。
func (uniqueNameRequired) TableName() string { return "probe" }

type uniqueNameIndex struct {
	ID     int64  `gorm:"primaryKey;autoIncrement:false"`
	Code   string `gorm:"size:64;uniqueIndex:kb_r6_custom"`
	Region string `gorm:"size:32"`
}

// TableName 返回该测试模型使用的固定表名。
func (uniqueNameIndex) TableName() string { return "probe" }

type uniqueNameState struct {
	Indexes []struct {
		Name string
		OID  int64 `gorm:"column:oid"`
	}
	Constraints []string
}

// readUniqueNameState 读取测试表的唯一约束和索引状态。
func readUniqueNameState(t *testing.T, db *gorm.DB, schema string) uniqueNameState {
	t.Helper()
	var state uniqueNameState
	if err := db.Raw(`SELECT idx.relname AS name, i.indexrelid::bigint AS oid
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class tbl ON tbl.oid=i.indrelid
JOIN pg_catalog.pg_namespace ns ON ns.oid=tbl.relnamespace
JOIN pg_catalog.pg_class idx ON idx.oid=i.indexrelid
WHERE ns.nspname=? AND tbl.relname='probe' AND i.indisunique AND NOT i.indisprimary
ORDER BY idx.relname`, schema).Scan(&state.Indexes).Error; err != nil {
		t.Fatal(err)
	}
	for _, index := range state.Indexes {
		if index.OID <= 0 {
			t.Fatalf("index %q has no valid catalog OID: %d", index.Name, index.OID)
		}
	}
	if err := db.Raw(`SELECT con.conname FROM pg_catalog.pg_constraint con
JOIN pg_catalog.pg_class tbl ON tbl.oid=con.conrelid
JOIN pg_catalog.pg_namespace ns ON ns.oid=tbl.relnamespace
WHERE ns.nspname=? AND tbl.relname='probe' AND con.contype='u'
ORDER BY con.conname`, schema).Scan(&state.Constraints).Error; err != nil {
		t.Fatal(err)
	}
	return state
}

// TestUniqueConstraintNames 检查唯一约束名称解析和迁移。
func TestUniqueConstraintNames(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, tc := range []struct {
			name                    string
			indexes, constraints    int
			constraint              string
			wantError, sameOriginal bool
		}{
			{"custom_constraint", 1, 1, "kb_r6_custom", false, true},
			{"custom_index", 1, 1, "kb_r6_custom", false, true},
			{"default_constraint", 1, 1, "default", false, true},
			{"missing", 1, 1, "default", false, false},
			{"occupied_custom_index", 1, 1, "kb_r6_custom", false, true},
			{"occupied_custom_constraint", 1, 1, "kb_r6_custom", false, true},
			{"occupied_missing", 0, 0, "", true, true},
			{"default_name_other_column", 1, 1, "default", true, true},
			{"partial_index", 2, 1, "default", false, false},
			{"expression_index", 2, 1, "default", false, false},
			{"composite_index", 2, 1, "default", false, false},
			{"descending_index", 2, 1, "default", false, false},
			{"unique_index_only", 1, 0, "", false, true},
			{"plain_custom_constraint", 1, 1, "kb_r6_custom", false, true},
			{"duplicate_data", 0, 0, "", true, true},
			{"partial_duplicate_data", 1, 0, "", true, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				withIndexSchemas(t, db, func(tx *gorm.DB, a, b string) {
					table := a + ".probe"
					defaultName := db.NamingStrategy.UniqueName("probe", "code")
					exec := func(sql string, args ...interface{}) {
						t.Helper()
						if err := tx.Exec(sql, args...).Error; err != nil {
							t.Fatal(err)
						}
					}
					exec("CREATE TABLE ? (id bigint PRIMARY KEY, code varchar(64), region varchar(32))", clause.Table{Name: table})
					code2 := "keep-2"
					if strings.Contains(tc.name, "duplicate_data") {
						code2 = "keep-1"
					}
					exec("INSERT INTO ? (id,code,region) VALUES (1,?,'us'),(2,?,'us')", clause.Table{Name: table}, "keep-1", code2)
					if strings.HasPrefix(tc.name, "occupied_") {
						exec("CREATE TABLE ? (code varchar(64))", clause.Table{Name: a + ".other"})
						exec("CREATE UNIQUE INDEX ? ON ? (code)", clause.Column{Name: defaultName}, clause.Table{Name: a + ".other"})
					}
					// A same-named constraint on the current schema's other table
					// must not satisfy the explicit target in schema a.
					exec("CREATE TABLE ? (code varchar(64), CONSTRAINT ? UNIQUE(code))", clause.Table{Name: b + ".probe"}, clause.Column{Name: defaultName})
					switch tc.name {
					case "custom_constraint", "occupied_custom_constraint", "plain_custom_constraint":
						exec("ALTER TABLE ? ADD CONSTRAINT kb_r6_custom UNIQUE(code)", clause.Table{Name: table})
					case "custom_index", "occupied_custom_index", "unique_index_only":
						exec("CREATE UNIQUE INDEX kb_r6_custom ON ? (code)", clause.Table{Name: table})
					case "default_constraint":
						exec("ALTER TABLE ? ADD CONSTRAINT ? UNIQUE(code)", clause.Table{Name: table}, clause.Column{Name: defaultName})
					case "default_name_other_column":
						exec("ALTER TABLE ? ADD CONSTRAINT ? UNIQUE(id)", clause.Table{Name: table}, clause.Column{Name: defaultName})
					case "partial_index", "partial_duplicate_data":
						exec("CREATE UNIQUE INDEX kb_r6_partial ON ? (code) WHERE region='cn'", clause.Table{Name: table})
					case "expression_index":
						exec("CREATE UNIQUE INDEX kb_r6_expression ON ? (lower(code))", clause.Table{Name: table})
					case "composite_index":
						exec("CREATE UNIQUE INDEX kb_r6_composite ON ? (code,region)", clause.Table{Name: table})
					case "descending_index":
						exec("CREATE UNIQUE INDEX kb_r6_descending ON ? (code DESC)", clause.Table{Name: table})
					}
					before := readUniqueNameState(t, tx, a)
					model := interface{}(&uniqueNameRequired{})
					if tc.name == "unique_index_only" {
						model = &uniqueNameIndex{}
					} else if tc.name == "plain_custom_constraint" {
						model = &uniqueNamePlain{}
					}
					var first uniqueNameState
					for attempt := 1; attempt <= 2; attempt++ {
						var statements []string
						logged := tx.Session(&gorm.Session{Logger: migrationTraceLogger{Interface: tx.Logger, statements: &statements}})
						err := logged.Transaction(func(inner *gorm.DB) error { return inner.Table(table).AutoMigrate(model) })
						if (err != nil) != tc.wantError {
							t.Errorf("attempt %d error=%v, want error=%t", attempt, err, tc.wantError)
						}
						if tc.wantError && strings.Contains(tc.name, "duplicate_data") {
							var sdkError *gokb.Error
							if !errors.As(err, &sdkError) || string(sdkError.Code) != "23505" {
								t.Errorf("duplicate data error=%v, want SQLSTATE 23505", err)
							}
						}
						state := readUniqueNameState(t, tx, a)
						t.Logf("attempt=%d error=%v state=%+v", attempt, err, state)
						if len(state.Indexes) != tc.indexes || len(state.Constraints) != tc.constraints {
							t.Errorf("indexes=%d constraints=%d; want %d,%d", len(state.Indexes), len(state.Constraints), tc.indexes, tc.constraints)
						}
						wantName := tc.constraint
						if wantName == "default" {
							wantName = defaultName
						}
						if wantName != "" && !reflect.DeepEqual(state.Constraints, []string{wantName}) {
							t.Errorf("constraints=%v, want [%s]", state.Constraints, wantName)
						}
						if tc.sameOriginal && !reflect.DeepEqual(before.Indexes, state.Indexes) {
							t.Errorf("original indexes changed: before=%v after=%v", before.Indexes, state.Indexes)
						}
						if attempt == 1 {
							first = state
							continue
						}
						if !reflect.DeepEqual(first, state) {
							t.Errorf("repeated migration changed objects: first=%+v second=%+v", first, state)
						}
						if !tc.wantError {
							for _, sql := range statements {
								upper := strings.ToUpper(strings.TrimSpace(sql))
								if strings.HasPrefix(upper, "ALTER ") || strings.HasPrefix(upper, "CREATE ") || strings.HasPrefix(upper, "DROP ") {
									t.Errorf("repeated migration emitted DDL: %s", sql)
								}
							}
						}
					}
					var rows []uniqueNamePlain
					if err := tx.Table(table).Order("id").Find(&rows).Error; err != nil || !reflect.DeepEqual(rows, []uniqueNamePlain{{1, "keep-1", "us"}, {2, code2, "us"}}) {
						t.Errorf("existing data changed: rows=%v error=%v", rows, err)
					}
					if !tc.wantError {
						err := tx.Transaction(func(inner *gorm.DB) error {
							return inner.Exec("INSERT INTO ? (id,code,region) VALUES (3,'keep-1','us')", clause.Table{Name: table}).Error
						})
						var sdkError *gokb.Error
						if !errors.As(err, &sdkError) || string(sdkError.Code) != "23505" {
							t.Errorf("uniqueness no longer enforced: %v", err)
						}
					}
				})
			})
		}
	})
}

// TestUniqueConstraintMetadataErrors 检查唯一约束元信息错误的传播。
func TestUniqueConstraintMetadataErrors(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, match := range []string{"from pg_catalog.pg_constraint as con", "from pg_catalog.pg_index as ind", "from pg_catalog.pg_class as obj"} {
			t.Run(match, func(t *testing.T) {
				withIndexSchemas(t, db, func(tx *gorm.DB, a, _ string) {
					if err := tx.Exec("CREATE TABLE ? (id bigint PRIMARY KEY, code varchar(64), region varchar(32))", clause.Table{Name: a + ".probe"}).Error; err != nil {
						t.Fatal(err)
					}
					injected := errors.New("unique metadata query failed")
					pool := &metadataFaultPool{ConnPool: tx.Statement.ConnPool, match: match, fault: injected}
					faulted := tx.Session(&gorm.Session{Context: context.Background()})
					faulted.Statement.ConnPool = pool
					err := faulted.Table(a + ".probe").AutoMigrate(&uniqueNameRequired{})
					if !pool.triggered || !errors.Is(err, injected) || len(pool.afterFailure) != 0 {
						t.Fatalf("error=%v triggered=%t DDL_after_error=%v", err, pool.triggered, pool.afterFailure)
					}
					if state := readUniqueNameState(t, tx, a); len(state.Indexes) != 0 || len(state.Constraints) != 0 {
						t.Fatalf("metadata error created unique objects: %+v", state)
					}
				})
			})
		}
	})
}

// TestUniqueConstraintDryRun 检查唯一约束的 DryRun 构建。
func TestUniqueConstraintDryRun(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		withIndexSchemas(t, db, func(tx *gorm.DB, a, _ string) {
			table := a + ".probe"
			for _, ddl := range []string{
				"CREATE TABLE ? (id bigint PRIMARY KEY, code varchar(64), region varchar(32))",
				"CREATE UNIQUE INDEX kb_r6_custom ON ? (code)",
			} {
				if err := tx.Exec(ddl, clause.Table{Name: table}).Error; err != nil {
					t.Fatal(err)
				}
			}
			before := readUniqueNameState(t, tx, a)
			var statements []string
			dry := tx.Table(table).Session(&gorm.Session{DryRun: true, Logger: migrationTraceLogger{Interface: tx.Logger, statements: &statements}})
			stmt := &gorm.Statement{DB: dry}
			if err := stmt.Parse(&uniqueNameRequired{}); err != nil {
				t.Fatal(err)
			}
			if err := dry.Migrator().(kingbase.Migrator).MigrateColumnUnique(&uniqueNameRequired{}, stmt.Schema.FieldsByDBName["code"], nil); err != nil {
				t.Fatal(err)
			}
			if after := readUniqueNameState(t, tx, a); !reflect.DeepEqual(before, after) {
				t.Fatalf("DryRun changed objects: before=%+v after=%+v", before, after)
			}
			found := false
			for _, sql := range statements {
				found = found || strings.Contains(sql, "UNIQUE USING INDEX")
			}
			if !found {
				t.Fatalf("DryRun did not print the planned index attachment: %v", statements)
			}
		})
	})
}
