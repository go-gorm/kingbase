// 本文件包含索引选项及引用唯一约束的单元测试。
package kingbase

import (
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// TestIndexOptionColumn 检查索引选项中的列定义构建。
func TestIndexOptionColumn(t *testing.T) {
	field := &schema.Field{DBName: "code"}
	for _, tc := range []struct {
		name   string
		option schema.IndexOption
		want   string
	}{
		{"ordinary-column", schema.IndexOption{Field: field}, "code"},
		{"nil-field", schema.IndexOption{}, ""},
		{"empty-column-name", schema.IndexOption{Field: &schema.Field{}}, ""},
		{"expression", schema.IndexOption{Field: field, Expression: "lower(code)"}, ""},
		{"prefix", schema.IndexOption{Field: field, Length: 8}, ""},
		{"negative-prefix", schema.IndexOption{Field: field, Length: -1}, ""},
		{"sort-and-collation", schema.IndexOption{Field: field, Sort: "DESC", Collate: "C"}, "code"},
		{"expression-without-field", schema.IndexOption{Expression: "lower(code)"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name, ok := indexOptionColumn(tc.option)
			if name != tc.want || ok != (tc.want != "") {
				t.Fatalf("index column=(%q,%t), want (%q,%t)", name, ok, tc.want, tc.want != "")
			}
		})
	}
}

// TestReferenceUniqueConstraintInvalidMetadata 检查引用唯一约束时拒绝无效元信息。
func TestReferenceUniqueConstraintInvalidMetadata(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			pool := &capturePool{}
			db, err := gorm.Open(New(Config{Conn: pool, Mode: mode}), &gorm.Config{DisableAutomaticPing: true})
			if err != nil {
				t.Fatal(err)
			}
			reference, err := schema.Parse(&struct {
				Ref string `gorm:"uniqueIndex:idx_guard_reference"`
			}{}, &sync.Map{}, db.NamingStrategy)
			if err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				name       string
				constraint *schema.Constraint
				wantError  string
			}{
				{"nil-constraint", nil, ""},
				{"no-references", &schema.Constraint{}, ""},
				{"missing-schema", &schema.Constraint{References: []*schema.Field{{DBName: "ref"}}}, "reference schema"},
				{"nil-reference", &schema.Constraint{ReferenceSchema: reference, References: []*schema.Field{nil}}, "referenced column"},
				{"empty-reference-name", &schema.Constraint{ReferenceSchema: reference, References: []*schema.Field{{}}}, "referenced column"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var got error
					var panicked interface{}
					func() {
						defer func() { panicked = recover() }()
						got = db.Migrator().(Migrator).ensureReferenceUniqueConstraint(&gorm.Statement{DB: db}, tc.constraint)
					}()
					if panicked != nil {
						t.Fatalf("invalid reference metadata caused panic: %v", panicked)
					}
					if tc.wantError == "" {
						if got != nil {
							t.Fatal(got)
						}
					} else if got == nil || !strings.Contains(got.Error(), tc.wantError) {
						t.Fatalf("invalid reference metadata: error=%v want %q", got, tc.wantError)
					}
					pool.mu.Lock()
					defer pool.mu.Unlock()
					if len(pool.calls) != 0 {
						t.Fatalf("invalid metadata executed SQL: %+v", pool.calls)
					}
				})
			}
		})
	}
}
