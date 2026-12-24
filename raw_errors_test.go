package kingbase

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Count all four driver entry points, including preparation and QueryRow.
type rawErrorPool struct {
	nopPool
	calls int
}

func (p *rawErrorPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	p.calls++
	return nil, errors.New("unexpected prepare")
}
func (p *rawErrorPool) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	p.calls++
	return nil, errors.New("unexpected exec")
}
func (p *rawErrorPool) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	p.calls++
	return nil, errors.New("unexpected query")
}
func (p *rawErrorPool) QueryRowContext(ctx context.Context, _ string, _ ...any) *sql.Row {
	p.calls++
	return sqlErrorRow(ctx, errors.New("unexpected query row"))
}

func TestInvalidSQLStopsBeforeDriver(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			pool := &rawErrorPool{}
			db, err := gorm.Open(New(Config{Conn: pool, Mode: mode}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			cause := errors.New("upstream failure")
			upstream := db.Model(&sqlModel{})
			upstream.AddError(cause)
			for _, tc := range []struct {
				name, query string
				args        []any
				message     string
				target      error
			}{
				{"missing-named", "SELECT :missing", nil, `missing SQL bind "missing"`, nil},
				{"missing-position", "SELECT ?, ?", []any{1}, "missing SQL bind argument 2", nil},
				{"invalid-position", "SELECT $0", []any{42}, "invalid SQL bind ordinal", nil},
				{"past-end", "SELECT $3", []any{42}, "invalid SQL bind ordinal", nil},
				{"unused", "SELECT 1", []any{42}, "unused SQL bind argument 1", nil},
				{"unclosed", "SELECT /*", nil, "unclosed", ErrSQLCompatibility},
				{"empty", "", nil, "empty", ErrSQLCompatibility},
				{"blank", "   ", nil, "empty", ErrSQLCompatibility},
				{"blank-expression", "SELECT 42 ?", []any{Expr("   ")}, "empty", ErrSQLCompatibility},
				{"nested-upstream", "SELECT (?)", []any{upstream}, "upstream", cause},
				{"nested-bind", "SELECT (?)", []any{Raw(db, "SELECT 7", 12)}, "unused SQL bind", nil},
				{"nested-where", "SELECT (?)", []any{db.Table("items").Select("id").Where(Expr("id = ?"))}, "missing SQL bind", nil},
				{"nil-subquery", "SELECT (?)", []any{(*gorm.DB)(nil)}, "", gorm.ErrInvalidDB},
				{"nil-expression", "SELECT ?", []any{(*clause.Expr)(nil)}, "", gorm.ErrInvalidValue},
				{"nil-in-list", "SELECT 1 IN ?", []any{[]any{1, (*gorm.DB)(nil)}}, "", gorm.ErrInvalidDB},
				{"failed-in-list", "SELECT 1 IN (?)", []any{[]any{1, upstream}}, "upstream", cause},
			} {
				t.Run(tc.name, func(t *testing.T) {
					defer func() {
						if p := recover(); p != nil {
							t.Fatalf("invalid SQL panicked: %v", p)
						}
					}()
					pool.calls = 0
					base := db.Table("items")
					var n int
					check := func(action string, err error) {
						t.Helper()
						if err == nil || !strings.Contains(err.Error(), tc.message) || (tc.target != nil && !errors.Is(err, tc.target)) {
							t.Errorf("%s: unexpected error %v", action, err)
						}
					}
					for _, src := range []*gorm.DB{db, db.Model(&sqlModel{}), base} {
						raw := Raw(src, tc.query, tc.args...)
						row := raw.Row()
						if row == nil {
							t.Fatalf("nil Row, raw error=%v", raw.Error)
						}
						check("Row.Err", row.Err())
						check("Row.Scan", row.Scan(&n))
						rows, e := Raw(src, tc.query, tc.args...).Rows()
						if rows != nil {
							rows.Close()
							t.Fatal("unexpected rows")
						}
						check("Rows", e)
						check("Scan", Raw(src, tc.query, tc.args...).Scan(&n).Error)
						check("Find", Raw(src, tc.query, tc.args...).Find(&n).Error)
						check("Exec", Exec(src, tc.query, tc.args...).Error)
						check("DryRun", Raw(src.Session(&gorm.Session{DryRun: true}), tc.query, tc.args...).Error)
						if src.Error != nil || src.Statement.ConnPool != pool || src.Statement.SQL.Len() != 0 || len(src.Statement.Vars) != 0 {
							t.Fatalf("source changed: %v", src.Error)
						}
					}
					if pool.calls != 0 {
						t.Fatalf("invalid SQL reached driver %d times", pool.calls)
					}
				})
			}
		})
	}
}

func TestSQLTemplateErrorIsolation(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			pool := &rawErrorPool{}
			db, err := gorm.Open(New(Config{Conn: pool, Mode: mode}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			item := &sqlModel{}
			base := db.WithContext(ctx).Model(item).Table("items").Set("test:scope", 42)
			bad := Raw(base, "SELECT :missing")
			scope, _ := bad.Get("test:scope")
			if bad.Error == nil || bad.Statement.Model != item || bad.Statement.Table != "items" || scope != 42 || bad.Statement.Context != ctx || bad.Statement.ConnPool != pool {
				t.Fatalf("lost error or session state: error=%v scope=%v", bad.Error, scope)
			}
			// Reading an existing error must not substitute context.Canceled,
			// clear the failure or execute the original template on a retry.
			for i := 0; i < 2; i++ {
				row := bad.Row()
				if row == nil || !errors.Is(row.Err(), bad.Error) {
					t.Fatalf("lost bind error on attempt %d", i)
				}
			}
			cause := errors.New("earlier failure")
			base.AddError(cause)
			for _, q := range []*gorm.DB{Raw(base, "SELECT :missing"), Exec(base, "SELECT :missing")} {
				if q.Error != cause || base.Error != cause {
					t.Fatalf("overwrote upstream error: %v", q.Error)
				}
			}
			if pool.calls != 0 {
				t.Fatalf("driver calls=%d", pool.calls)
			}
		})
	}
}

func TestSQLBindCycles(t *testing.T) {
	type Params struct {
		*Params
		Answer int
	}
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			db, _ := openDryRun(t, mode)
			args := &Params{Answer: 42}
			args.Params = args
			q := Raw(db, "SELECT :Answer", args)
			if q.Error != nil || len(q.Statement.Vars) != 1 || q.Statement.Vars[0] != 42 {
				t.Fatalf("vars=%v error=%v", q.Statement.Vars, q.Error)
			}
			if err := Raw(db, "SELECT :missing", args).Error; err == nil || !strings.Contains(err.Error(), "missing SQL bind") {
				t.Fatalf("missing name: %v", err)
			}
			list := make([]any, 1)
			list[0] = list
			if err := Raw(db, "SELECT 1 IN ?", list).Error; !errors.Is(err, gorm.ErrInvalidValue) {
				t.Fatalf("cyclic list: %v", err)
			}
			pair := []int{1, 2}
			q = Raw(db, "SELECT (1, 2) IN ?", []any{pair, pair})
			if q.Error != nil || len(q.Statement.Vars) != 4 {
				t.Fatalf("reused list: vars=%v error=%v", q.Statement.Vars, q.Error)
			}
		})
	}
}
