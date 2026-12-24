package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
	"kingbase.com/gokb"
)

type auditCode string
type countCreateClause struct{}

func (auditCode) CreateClauses(*schema.Field) []clause.Interface {
	return []clause.Interface{countCreateClause{}}
}

func (countCreateClause) Name() string               { return "review:count" }
func (countCreateClause) Build(clause.Builder)       {}
func (countCreateClause) MergeClause(*clause.Clause) {}
func (c countCreateClause) ModifyStatement(stmt *gorm.Statement) {
	value, _ := stmt.Settings.Load(c.Name())
	n, _ := value.(int)
	stmt.Settings.Store(c.Name(), n+1)
	if _, enabled := stmt.Settings.Load("review:return-code"); enabled {
		stmt.AddClause(clause.Returning{Columns: []clause.Column{{Name: "code"}}})
	}
}

// Count dispatches to the real pool and snapshot the statement before GORM
// clears it. The transport may translate bind markers for the SDK.
type createDispatch struct {
	gorm.ConnPool
	stmt           *gorm.Statement
	execs, queries int
	sql            string
	vars           []any
}

func (p *createDispatch) capture() {
	p.sql = p.stmt.SQL.String()
	p.vars = slices.Clone(p.stmt.Vars)
}

func (p *createDispatch) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	p.execs++
	p.capture()
	return p.ConnPool.ExecContext(ctx, query, args...)
}

func (p *createDispatch) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	p.queries++
	p.capture()
	return p.ConnPool.QueryContext(ctx, query, args...)
}

func TestCreateClauseOnce(t *testing.T) {
	type auditRow struct {
		Code auditCode `gorm:"size:32;primaryKey"`
	}
	type generatedRow struct {
		ID   uint
		Code auditCode `gorm:"size:32;unique"`
	}
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		ns := supplementalCommittedSchema(t, db)
		fixed, generated := ns+".fixed_codes", ns+".generated_ids"
		if err := db.Exec("CREATE TABLE ? (code varchar(32) PRIMARY KEY CHECK (code <> 'bad'))", clause.Table{Name: fixed}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Table(generated).Migrator().CreateTable(&generatedRow{}); err != nil {
			t.Fatal(err)
		}
		skip := clause.OnConflict{DoNothing: true}
		t.Run("default-transaction", func(t *testing.T) {
			q := db.Table(fixed).Clauses(skip).Create(&auditRow{"A"})
			n, _ := q.Statement.Settings.Load("review:count")
			var stored int64
			if err := db.Table(fixed).Count(&stored).Error; err != nil {
				t.Fatal(err)
			}
			t.Logf("modify=%v affected=%d stored=%d", n, q.RowsAffected, stored)
			if q.Error != nil || n != 1 || q.RowsAffected != 1 || stored != 1 {
				t.Fatalf("expected one modification and one committed row, err=%v", q.Error)
			}
		})
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("prepared=%t", prepared), func(t *testing.T) {
				session := db.Session(&gorm.Session{PrepareStmt: prepared, SkipDefaultTransaction: true})
				if prepared {
					defer session.ConnPool.(*gorm.PreparedStmtDB).Close()
				}
				for _, tc := range []struct {
					name      string
					dest      any
					seedA     bool
					returning string
					wantRows  int64
					wantCodes []string
				}{
					{"insert", &auditRow{"A"}, false, "", 1, []string{"A"}},
					{"skip", &auditRow{"A"}, true, "", 0, []string{"A"}},
					{"batch", &[]auditRow{{"A"}, {"B"}}, true, "", 1, []string{"A", "B"}},
					{"explicit", &auditRow{"A"}, false, "explicit", 1, []string{"A"}},
					{"extension", &[]auditRow{{"A"}, {"B"}}, true, "extension", 1, []string{"A", "B"}},
					{"extension-update-all", &[]auditRow{{"A"}, {"B"}}, true, "extension", 1, []string{"A", "B"}},
					{"auto-id", &generatedRow{Code: "A"}, false, "auto", 1, []string{"A"}},
					{"auto-skip", &generatedRow{Code: "A"}, true, "auto", 0, []string{"A"}},
					{"check-error", &auditRow{"bad"}, false, "", 0, nil},
				} {
					t.Run(tc.name, func(t *testing.T) {
						table := fixed
						if tc.returning == "auto" {
							table = generated
						}
						wantQuery := 0
						if tc.returning != "" {
							wantQuery = 1
						}
						if err := db.Exec("DELETE FROM ?", clause.Table{Name: table}).Error; err != nil {
							t.Fatal(err)
						}
						if tc.seedA {
							if err := db.Exec("INSERT INTO ? (code) VALUES ('A')", clause.Table{Name: table}).Error; err != nil {
								t.Fatal(err)
							}
						}
						build := func(dry bool) *gorm.DB {
							conflict := skip
							if tc.name == "extension-update-all" {
								conflict = clause.OnConflict{UpdateAll: true}
							}
							q := session.Session(&gorm.Session{DryRun: dry}).Table(table).Clauses(conflict)
							switch tc.returning {
							case "explicit":
								q = q.Clauses(clause.Returning{Columns: []clause.Column{{Name: "code"}}})
							case "extension":
								q = q.Set("review:return-code", true)
							}
							return q
						}
						dry := build(true).Create(tc.dest)
						dryCount, _ := dry.Statement.Settings.Load("review:count")
						info := gorm.WithResult()
						q := build(false).Clauses(info)
						pool := &createDispatch{ConnPool: q.Statement.ConnPool, stmt: q.Statement}
						q.Statement.ConnPool = pool
						q = q.Create(tc.dest)
						n, _ := q.Statement.Settings.Load("review:count")
						same := dry.Statement.SQL.String() == pool.sql && slices.Equal(dry.Statement.Vars, pool.vars)
						t.Logf("dry=%v modify=%v exec=%d query=%d affected=%d sameSQLAndVars=%t SQL=%s vars=%v", dryCount, n, pool.execs, pool.queries, q.RowsAffected, same, pool.sql, pool.vars)
						if dry.Error != nil || dryCount != 1 || n != 1 || pool.queries != wantQuery || pool.execs != 1-wantQuery ||
							strings.Count(pool.sql, " RETURNING ") != wantQuery || q.RowsAffected != tc.wantRows || info.RowsAffected != tc.wantRows {
							t.Errorf("want one modification, query=%d rows=%d, dry=%v err=%v result=%+v", wantQuery, tc.wantRows, dry.Error, q.Error, info)
						}
						// Batch matching appends the identity and converts the
						// named string keys to driver values before binding.
						if tc.returning == "extension" {
							if !strings.HasPrefix(pool.sql, dry.Statement.SQL.String()+",") || !strings.Contains(pool.sql, "__kb_returning_identity") ||
								!slices.Equal(dry.Statement.Vars, []any{auditCode("A"), auditCode("B")}) || !slices.Equal(pool.vars, []any{"A", "B"}) {
								t.Errorf("unexpected batch projection or keys, DryRun=%s vars=%#v bound=%#v", dry.Statement.SQL.String(), dry.Statement.Vars, pool.vars)
							}
						} else if !same {
							t.Errorf("DryRun SQL=%s vars=%v", dry.Statement.SQL.String(), dry.Statement.Vars)
						}
						if tc.name == "check-error" {
							var server *gokb.Error
							if !errors.As(q.Error, &server) || string(server.Code) != "23514" || !errors.Is(info.Error, server) || info.Result != nil {
								t.Fatalf("expected check violation, got %v result=%+v", q.Error, info)
							}
							t.Logf("SQLSTATE=%s", server.Code)
						} else if q.Error != nil || info.Error != nil || (info.Result != nil) != (wantQuery == 0) {
							t.Fatalf("err=%v result=%+v", q.Error, info)
						}
						var codes []string
						if err := db.Table(table).Order("code").Pluck("code", &codes).Error; err != nil || !slices.Equal(codes, tc.wantCodes) {
							t.Fatalf("stored=%v want=%v err=%v", codes, tc.wantCodes, err)
						}
						t.Logf("stored=%v input=%v", codes, tc.dest)
						if batch, ok := tc.dest.(*[]auditRow); ok && !slices.Equal(*batch, []auditRow{{"A"}, {"B"}}) {
							t.Fatalf("batch changed: %v", batch)
						}
						if row, ok := tc.dest.(*generatedRow); ok {
							var id uint
							if err := db.Table(table).Select("id").Row().Scan(&id); err != nil || id == 0 ||
								(tc.name == "auto-id" && row.ID != id) || (tc.name == "auto-skip" && row.ID != 0) {
								t.Fatalf("stored id=%d input=%v err=%v", id, row, err)
							}
							t.Logf("stored ID=%d returned ID=%d", id, row.ID)
						}
					})
				}
			})
		}
	})
}
