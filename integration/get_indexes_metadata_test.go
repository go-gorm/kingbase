// 本文件包含索引元信息的列顺序、主键和唯一性测试。
package integration_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TestGetIndexesMetadata 检查索引列表的列、唯一性及主键元信息。
func TestGetIndexesMetadata(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		withIndexSchemas(t, db, func(tx *gorm.DB, a, b string) {
			const comment = "owner's index 索引注释"
			for i, schema := range []string{a, b} {
				table := clause.Table{Name: schema + ".probe"}
				for _, ddl := range []string{
					"CREATE TABLE ? (id integer PRIMARY KEY, code varchar(64), age integer)",
					"CREATE INDEX kb_meta_plain ON ? (code)",
					"CREATE UNIQUE INDEX kb_meta_unique ON ? (age)",
					"CREATE INDEX kb_meta_composite ON ? (age, code)",
					"CREATE INDEX kb_meta_hash ON ? USING hash (code)",
					fmt.Sprintf("CREATE INDEX kb_meta_details ON ? USING btree (code DESC) WITH (fillfactor=%d) WHERE age > 0", 70+10*i),
				} {
					if err := tx.Exec(ddl, table).Error; err != nil {
						t.Fatal(err)
					}
				}
				if err := tx.Exec("COMMENT ON INDEX ? IS 'owner''s index 索引注释'", clause.Column{Name: schema + ".kb_meta_details"}).Error; err != nil {
					t.Fatal(err)
				}
			}

			for _, target := range []struct {
				name, schema string
				m            gorm.Migrator
				value        interface{}
				fillfactor   int
			}{
				{"explicit_table", a, tx.Migrator(), a + ".probe", 70},
				{"table_model", a, tx.Table(a + ".probe").Migrator(), &scopedIndexModel{}, 70},
				{"current_schema", b, tx.Migrator(), "probe", 80},
			} {
				t.Run(target.name, func(t *testing.T) {
					indexes, err := target.m.GetIndexes(target.value)
					if err != nil {
						t.Fatal(err)
					}
					requireIndexMetadataSet(t, indexes, "probe", map[string]expectedIndex{
						"probe_pkey":        {columns: []string{"id"}, unique: true, primary: true},
						"kb_meta_plain":     {columns: []string{"code"}},
						"kb_meta_unique":    {columns: []string{"age"}, unique: true},
						"kb_meta_composite": {columns: []string{"age", "code"}},
						"kb_meta_hash":      {columns: []string{"code"}},
						"kb_meta_details":   {columns: []string{"code"}},
					})
					for _, index := range indexes {
						want := ""
						if index.Name() == "kb_meta_details" {
							want = fmt.Sprintf("WITH (fillfactor=%d)", target.fillfactor)
						}
						if index.Option() != want {
							t.Errorf("index %s Option()=%q, want %q", index.Name(), index.Option(), want)
						}
						t.Logf("API: name=%s columns=%v option=%q", index.Name(), index.Columns(), index.Option())
					}

					var method, predicate, storedComment, options, definition string
					err = tx.Raw(`SELECT am.amname, pg_catalog.pg_get_expr(i.indpred, i.indrelid),
pg_catalog.obj_description(c.oid, 'pg_class'), pg_catalog.array_to_string(c.reloptions, ', '),
pg_catalog.pg_get_indexdef(i.indexrelid)
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_am am ON am.oid = c.relam
WHERE n.nspname = ? AND c.relname = 'kb_meta_details'`, target.schema).Row().Scan(
						&method, &predicate, &storedComment, &options, &definition)
					if err != nil {
						t.Fatal(err)
					}
					if method != "btree" || !strings.Contains(predicate, "age > 0") || storedComment != comment || options != fmt.Sprintf("fillfactor=%d", target.fillfactor) || !strings.Contains(definition, "DESC") {
						t.Fatalf("unexpected catalog metadata: method=%q predicate=%q comment=%q options=%q definition=%q", method, predicate, storedComment, options, definition)
					}
					t.Logf("catalog: method=%s predicate=%s comment=%q options=%s definition=%s", method, predicate, storedComment, options, definition)
				})
			}

			t.Run("options_refresh", func(t *testing.T) {
				if err := tx.Exec("ALTER INDEX ? SET (fillfactor=85)", clause.Column{Name: a + ".kb_meta_details"}).Error; err != nil {
					t.Fatal(err)
				}
				indexes, err := tx.Migrator().GetIndexes(a + ".probe")
				if err != nil {
					t.Fatal(err)
				}
				for _, index := range indexes {
					if index.Name() == "kb_meta_details" {
						if got := index.Option(); got != "WITH (fillfactor=85)" {
							t.Fatalf("updated Option()=%q, want WITH (fillfactor=85)", got)
						}
						return
					}
				}
				t.Fatal("updated index missing from metadata")
			})
			t.Run("missing_table", func(t *testing.T) {
				indexes, err := tx.Migrator().GetIndexes(a + ".missing")
				if err != nil || len(indexes) != 0 {
					t.Fatalf("missing table: indexes=%v error=%v", indexes, err)
				}
			})
			t.Run("canceled", func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				indexes, err := tx.WithContext(ctx).Migrator().GetIndexes(a + ".probe")
				if len(indexes) != 0 || !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled query: indexes=%v error=%v", indexes, err)
				}
			})
		})
	})
}
