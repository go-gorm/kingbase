package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"kingbase.com/gokb"
)

type notePlain struct {
	ID    uint
	Title string `gorm:"size:64"`
}

type noteTitle struct {
	ID    uint
	Title string `gorm:"size:64;comment:标题"`
}

type noteRevised struct {
	ID    uint
	Title string `gorm:"size:64;comment:读者's 标题"`
}

type noteExtended struct {
	ID    uint
	Title string `gorm:"size:96;default:draft;comment:长标题"`
}

type noteWithDefault struct {
	ID    uint
	Title string `gorm:"size:64;not null;default:draft;comment:新标题"`
}

type noteUnique struct {
	ID    uint
	Title string `gorm:"size:64;unique;comment:标题"`
}

type noteIgnored struct {
	ID    uint   `gorm:"comment:主键"`
	Title string `gorm:"size:64;comment:忽略;-:migration"`
}

type customerIndex struct {
	Name string `gorm:"size:64;index:idx_name,comment:姓名索引"`
}

// Read the physical attribute number independently of ColumnTypes.
func noteComment(t *testing.T, db *gorm.DB, ns string) sql.NullString {
	t.Helper()
	var got sql.NullString
	err := db.Raw(`SELECT pg_catalog.col_description(c.oid, a.attnum)
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid
WHERE n.nspname=? AND c.relname='notes' AND a.attname='title' AND NOT a.attisdropped`, ns).Row().Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func checkNoteComment(t *testing.T, db *gorm.DB, ns, want string) {
	t.Helper()
	got := noteComment(t, db, ns)
	columns, err := db.Migrator().ColumnTypes(ns + ".notes")
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range columns {
		if col.Name() == "title" {
			value, known := col.Comment()
			t.Logf("catalog=%+v Comment()=(%q,%t)", got, value, known)
			if got != (sql.NullString{String: want, Valid: want != ""}) || !known || value != want {
				t.Errorf("expected catalog comment %q and known metadata", want)
			}
			return
		}
	}
	t.Fatal("missing title column")
}

func commentDDL(t *testing.T, db *gorm.DB, dry bool, action func(*gorm.DB) error) []string {
	t.Helper()
	var trace, ddl []string
	session := db.Session(&gorm.Session{DryRun: dry, Logger: migrationTraceLogger{Interface: logger.Discard, statements: &trace}})
	if err := action(session); err != nil {
		t.Fatal(err)
	}
	for _, q := range trace {
		word, _, _ := strings.Cut(strings.TrimSpace(q), " ")
		switch strings.ToUpper(word) {
		case "ALTER", "CREATE", "DROP", "COMMENT", "SAVEPOINT":
			ddl = append(ddl, q)
		}
	}
	t.Logf("DryRun=%t DDL=%v", dry, ddl)
	return ddl
}

func TestCommentMigration(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		notes := func(t *testing.T, run func(tx *gorm.DB, ns string)) {
			t.Helper()
			withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
				if err := tx.Table(ns + ".notes").AutoMigrate(&notePlain{}); err != nil {
					t.Fatal(err)
				}
				if err := tx.Table(ns + ".notes").Create(&notePlain{Title: "保留原值"}).Error; err != nil {
					t.Fatal(err)
				}
				run(tx, ns)
			})
		}
		t.Run("column-lifecycle", func(t *testing.T) {
			notes(t, func(tx *gorm.DB, ns string) {
				checkNoteComment(t, tx, ns, "")
				for _, step := range []struct {
					model any
					want  string
					count int
				}{
					{&noteTitle{}, "标题", 1}, {&noteTitle{}, "标题", 0},
					{&noteRevised{}, "读者's 标题", 1}, {&notePlain{}, "", 1}, {&notePlain{}, "", 0},
				} {
					ddl := commentDDL(t, tx, false, func(q *gorm.DB) error { return q.Table(ns + ".notes").AutoMigrate(step.model) })
					if len(ddl) != step.count || (step.count == 1 && (!strings.HasPrefix(ddl[0], "COMMENT ON COLUMN ") || !strings.Contains(ddl[0], ns))) {
						t.Errorf("want %d comment statements only, got %v", step.count, ddl)
					}
					checkNoteComment(t, tx, ns, step.want)
				}
				var title string
				if err := tx.Table(ns + ".notes").Select("title").Row().Scan(&title); err != nil || title != "保留原值" {
					t.Fatalf("title=%q err=%v", title, err)
				}
			})
		})
		t.Run("column-dry", func(t *testing.T) {
			notes(t, func(tx *gorm.DB, ns string) {
				ddl := commentDDL(t, tx, true, func(q *gorm.DB) error { return q.Table(ns + ".notes").AutoMigrate(&noteTitle{}) })
				if len(ddl) != 1 || !strings.HasPrefix(ddl[0], "COMMENT ON COLUMN ") || !strings.Contains(ddl[0], "'标题'") || noteComment(t, tx, ns).Valid {
					t.Fatalf("invalid comment preview: %v", ddl)
				}
			})
		})
		t.Run("existing-comment-only", func(t *testing.T) {
			withSQLProbe(t, db, func(tx *gorm.DB, ns string) {
				table := clause.Table{Name: ns + ".notes"}
				if err := tx.Table(table.Name).AutoMigrate(&noteWithDefault{}); err != nil {
					t.Fatal(err)
				}
				if err := tx.Exec("COMMENT ON COLUMN ?.title IS '旧标题'", table).Error; err != nil {
					t.Fatal(err)
				}
				ddl := commentDDL(t, tx, false, func(q *gorm.DB) error { return q.Table(table.Name).AutoMigrate(&noteWithDefault{}) })
				if len(ddl) != 1 || !strings.HasPrefix(ddl[0], "COMMENT ON COLUMN ") {
					t.Errorf("unexpected structural DDL: %v", ddl)
				}
				checkNoteComment(t, tx, ns, "新标题")
				var title string
				if err := tx.Raw("INSERT INTO ? (id) VALUES (DEFAULT) RETURNING title", table).Row().Scan(&title); err != nil || title != "draft" {
					t.Fatalf("default=%q err=%v", title, err)
				}
			})
		})
		t.Run("structure-and-comment", func(t *testing.T) {
			notes(t, func(tx *gorm.DB, ns string) {
				migrate := func(q *gorm.DB) error { return q.Table(ns + ".notes").AutoMigrate(&noteExtended{}) }
				ddl := strings.Join(commentDDL(t, tx, false, migrate), "\n")
				if strings.Count(ddl, "COMMENT ON COLUMN") != 1 || !strings.Contains(ddl, "MODIFY") || !strings.Contains(ddl, "SET DEFAULT") {
					t.Fatal(ddl)
				}
				checkNoteComment(t, tx, ns, "长标题")
				if repeat := commentDDL(t, tx, false, migrate); len(repeat) != 0 {
					t.Fatalf("repeat=%v", repeat)
				}
				var title string
				if err := tx.Raw("INSERT INTO ? (id) VALUES (DEFAULT) RETURNING title", clause.Table{Name: ns + ".notes"}).Row().Scan(&title); err != nil || title != "draft" {
					t.Fatalf("default=%q err=%v", title, err)
				}
			})
		})
		t.Run("unique-and-comment", func(t *testing.T) {
			notes(t, func(tx *gorm.DB, ns string) {
				migrate := func(q *gorm.DB) error { return q.Table(ns + ".notes").AutoMigrate(&noteUnique{}) }
				ddl := strings.Join(commentDDL(t, tx, false, migrate), "\n")
				if !strings.Contains(ddl, "UNIQUE") || strings.Contains(ddl, "MODIFY") || strings.Count(ddl, "COMMENT ON COLUMN") != 1 {
					t.Errorf("unexpected change: %s", ddl)
				}
				checkNoteComment(t, tx, ns, "标题")
				if repeat := commentDDL(t, tx, false, migrate); len(repeat) != 0 {
					t.Fatalf("repeat=%v", repeat)
				}
			})
		})
		t.Run("ignored-and-primary", func(t *testing.T) {
			notes(t, func(tx *gorm.DB, ns string) {
				ddl := commentDDL(t, tx, false, func(q *gorm.DB) error { return q.Table(ns + ".notes").AutoMigrate(&noteIgnored{}) })
				if len(ddl) != 0 || noteComment(t, tx, ns).Valid {
					t.Fatal(ddl)
				}
			})
		})
		t.Run("metadata-error", func(t *testing.T) {
			notes(t, func(tx *gorm.DB, ns string) {
				injected := errors.New("column catalog unavailable")
				pool := &metadataFaultPool{ConnPool: tx.Statement.ConnPool, match: "from information_schema.columns as c", fault: injected}
				q := tx.WithContext(context.Background())
				q.Statement.ConnPool = pool
				err := q.Table(ns + ".notes").AutoMigrate(&noteTitle{})
				t.Logf("metadata err=%v DDL=%v", err, pool.afterFailure)
				if !pool.triggered || !errors.Is(err, injected) || len(pool.afterFailure) != 0 || noteComment(t, tx, ns).Valid {
					t.Fatalf("catalog error lost or followed by DDL: %v", err)
				}
			})
		})
		testIndexComment(t, db, mode)
	})
}

// Count real transaction attempts independently from the SQL trace.
type commentBeginCounter struct {
	*sql.DB
	begins int
}

func (p *commentBeginCounter) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	p.begins++
	return p.DB.BeginTx(ctx, opts)
}

func testIndexComment(t *testing.T, db *gorm.DB, mode acceptanceMode) {
	t.Helper()
	ns := supplementalCommittedSchema(t, db)
	table := ns + ".probe"
	if err := db.Exec("CREATE TABLE ? (name varchar(64))", clause.Table{Name: table}).Error; err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	for _, auto := range []bool{false, true} {
		t.Run(fmt.Sprintf("index-dry/auto=%t", auto), func(t *testing.T) {
			pool := &commentBeginCounter{DB: conn}
			session := db.WithContext(context.Background())
			session.Statement.ConnPool = pool
			ddl := commentDDL(t, session, true, func(q *gorm.DB) error {
				if auto {
					return q.Table(table).AutoMigrate(&customerIndex{})
				}
				return q.Table(table).Migrator().CreateIndex(&customerIndex{}, "idx_name")
			})
			requireCatalogIndex(t, db, ns, "idx_name", false)
			t.Logf("BeginTx=%d, index absent", pool.begins)
			if pool.begins != 0 || len(ddl) == 0 || !strings.HasPrefix(ddl[0], "CREATE INDEX ") || !strings.Contains(ddl[0], ns) {
				t.Fatalf("unexpected transaction or DDL: begins=%d ddl=%v", pool.begins, ddl)
			}
			if mode.name == "oracle" {
				if len(ddl) != 2 || !strings.HasPrefix(ddl[1], "COMMENT ON INDEX ") || !strings.Contains(ddl[1], ns) || !strings.Contains(ddl[1], "'姓名索引'") {
					t.Fatal(ddl)
				}
			} else if len(ddl) != 1 || !strings.Contains(ddl[0], " COMMENT '姓名索引'") {
				t.Fatal(ddl)
			}
		})
	}
	if mode.name == "oracle" {
		t.Run("index-comment-rollback", func(t *testing.T) {
			// Redirect only the second DDL to a missing index. Verify CREATE
			// actually succeeded on the same connection before the server error.
			const callback = "kingbase:test_comment_missing_index"
			var visible int
			if err := db.Callback().Raw().Before("gorm:raw").Register(callback, func(q *gorm.DB) {
				text := q.Statement.SQL.String()
				if !strings.HasPrefix(text, "COMMENT ON INDEX ") {
					return
				}
				err := q.Session(&gorm.Session{NewDB: true}).Raw("SELECT count(*) FROM pg_catalog.pg_indexes WHERE schemaname=? AND tablename='probe' AND indexname='idx_name'", ns).Row().Scan(&visible)
				if err != nil {
					q.AddError(err)
					return
				}
				q.Statement.SQL.Reset()
				q.Statement.SQL.WriteString(strings.Replace(text, "idx_name", "idx_missing", 1))
			}); err != nil {
				t.Fatal(err)
			}
			defer db.Callback().Raw().Remove(callback)
			err := db.Table(table).Migrator().CreateIndex(&customerIndex{}, "idx_name")
			var server *gokb.Error
			if visible != 1 || !errors.As(err, &server) || string(server.Code) != "42P01" || !strings.Contains(server.Message, "idx_missing") {
				t.Fatalf("index visible before COMMENT=%d error=%v", visible, err)
			}
			requireCatalogIndex(t, db, ns, "idx_name", false)
			t.Logf("index visible before COMMENT=%d SQLSTATE=%s error=%v index absent after rollback", visible, server.Code, err)
		})
	}
	t.Run("index-commit", func(t *testing.T) {
		if err := db.Table(table).Migrator().CreateIndex(&customerIndex{}, "idx_name"); err != nil {
			t.Fatal(err)
		}
		requireCatalogIndex(t, db, ns, "idx_name", true)
		var got string
		err := db.Raw("SELECT obj_description(c.oid,'pg_class') FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=? AND c.relname='idx_name'", ns).Row().Scan(&got)
		if err != nil || got != "姓名索引" {
			t.Fatalf("stored index comment=%q err=%v", got, err)
		}
		t.Logf("committed index comment=%q", got)
	})
}
