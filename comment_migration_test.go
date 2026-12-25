package kingbase

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"gorm.io/gorm"
)

type commentTestPool struct {
	*sql.DB
	begins int
}

func (p *commentTestPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	p.begins++
	return p.DB.BeginTx(ctx, opts)
}

type commentIndexModel struct {
	Name string `gorm:"size:64;index:idx_comment_name,comment:姓名 owner's index;index:idx_plain_name"`
}

func TestCommentMigration(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			conn, err := sql.Open(testDriverName, string(mode))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			pool := &commentTestPool{DB: conn}
			db, err := gorm.Open(New(Config{Conn: pool, Mode: mode}), &gorm.Config{DisableAutomaticPing: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Run("metadata", func(t *testing.T) {
				cols, err := db.Migrator().ColumnTypes("public.sql_models")
				if err != nil || len(cols) != 4 {
					t.Fatalf("columns=%v err=%v", cols, err)
				}
				for i, want := range []string{"identifier", "display name", "", ""} {
					if got, known := cols[i].Comment(); !known || got != want {
						t.Errorf("column %s: comment=%q known=%t want %q, true", cols[i].Name(), got, known, want)
					}
				}
			})
			for _, name := range []string{"idx_plain_name", "idx_comment_name"} {
				t.Run("dry-"+name, func(t *testing.T) {
					log := &traceLogger{}
					m := db.Session(&gorm.Session{DryRun: true, Logger: log}).Table("tenant.customers").Migrator()
					before := pool.begins
					err := m.CreateIndex(&commentIndexModel{}, name)
					got := log.joinedSQL()
					t.Logf("BeginTx=%d SQL=%s err=%v", pool.begins-before, got, err)
					if err != nil || pool.begins != before || !strings.HasPrefix(got, "CREATE INDEX ") ||
						!strings.Contains(got, name) || !strings.Contains(got, "tenant") || !strings.Contains(got, "customers") {
						t.Fatalf("offline DryRun failed: %v, SQL=%s", err, got)
					}
					if name == "idx_plain_name" {
						if strings.Contains(got, "COMMENT") || len(log.sqls) != 1 {
							t.Fatal(got)
						}
						return
					}
					if !strings.Contains(got, "'姓名 owner''s index'") {
						t.Fatalf("missing escaped comment: %s", got)
					}
					if mode == ModeOracle {
						if len(log.sqls) != 2 || !strings.HasPrefix(log.sqls[1], "COMMENT ON INDEX ") ||
							!strings.Contains(log.sqls[1], "tenant") || !strings.Contains(log.sqls[1], name) {
							t.Fatal(got)
						}
					} else if len(log.sqls) != 1 || !strings.Contains(got, " COMMENT ") {
						t.Fatal(got)
					}
				})
			}
		})
	}
}
