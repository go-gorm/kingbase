package kingbase

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

// Exercise both ways Statement.AddClause can apply a field's create clauses.
type createProbeText string
type createModifier struct{}
type mergeCount int

func (createProbeText) CreateClauses(*schema.Field) []clause.Interface {
	return []clause.Interface{createModifier{}, mergeCount(1)}
}

func (createModifier) Name() string               { return "probe:modify" }
func (createModifier) Build(clause.Builder)       {}
func (createModifier) MergeClause(*clause.Clause) {}
func (c createModifier) ModifyStatement(stmt *gorm.Statement) {
	value, _ := stmt.Settings.Load(c.Name())
	n, _ := value.(int)
	stmt.Settings.Store(c.Name(), n+1)
	if err, ok := stmt.Settings.Load("probe:error"); ok {
		stmt.AddError(err.(error))
	}
}

func (mergeCount) Name() string         { return "probe:merge" }
func (mergeCount) Build(clause.Builder) {}
func (n mergeCount) MergeClause(c *clause.Clause) {
	prev, _ := c.Expression.(mergeCount)
	c.Expression = prev + n
}

func TestCreateClauseOnce(t *testing.T) {
	type auditRow struct {
		Code createProbeText `gorm:"size:32;primaryKey"`
	}
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		for _, tc := range []string{"ordinary", "do-nothing", "map-slice", "conditional", "update-all", "dry-run", "unscoped", "disabled", "prebuilt", "modifier-error"} {
			t.Run(string(mode)+"/"+tc, func(t *testing.T) {
				pool := &createProbePool{}
				conversions, builds := 0, 0
				db, err := gorm.Open(New(Config{Conn: pool, Mode: mode, WithoutReturning: tc == "disabled"}), &gorm.Config{
					DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: logger.Discard,
					DryRun:  tc == "dry-run",
					NowFunc: func() time.Time { conversions++; return time.Now() },
				})
				if err != nil {
					t.Fatal(err)
				}
				values := db.ClauseBuilders["VALUES"]
				db.ClauseBuilders["VALUES"] = func(c clause.Clause, b clause.Builder) {
					builds++
					values(c, b)
				}
				info := gorm.WithResult()
				q := db.Model(&auditRow{}).Clauses(info)
				var dest any = &auditRow{"A"}
				conflict := clause.OnConflict{DoNothing: true}
				wantClauses, wantBuild, wantExec := 1, 1, 1
				var wantErr error
				switch tc {
				case "map-slice":
					dest = []map[string]any{{"code": "A"}, {"code": "B"}}
				case "conditional":
					dest = &[]auditRow{{"A"}, {"B"}}
					conflict = clause.OnConflict{
						Columns: []clause.Column{{Name: "code"}}, DoUpdates: clause.AssignmentColumns([]string{"code"}),
						Where: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "1=0"}}},
					}
				case "update-all":
					dest = &[]auditRow{{"A"}, {"B"}}
					conflict = clause.OnConflict{UpdateAll: true}
				case "dry-run":
					wantExec = 0
				case "unscoped":
					q = q.Unscoped()
					wantClauses = 0
				case "prebuilt":
					q.Statement.SQL.WriteString("INSERT INTO audit_rows(code) VALUES ('A') ON CONFLICT DO NOTHING")
					wantBuild = 0
				case "modifier-error":
					wantErr = errors.New("stop create")
					q = q.Set("probe:error", wantErr)
					wantBuild, wantExec = 0, 0
				}
				if tc != "ordinary" {
					q = q.Clauses(conflict)
				}
				q = q.Create(dest)
				modified, _ := q.Statement.Settings.Load("probe:modify")
				n, _ := modified.(int)
				merged, _ := q.Statement.Clauses["probe:merge"].Expression.(mergeCount)
				t.Logf("modify=%d merge=%d conversions=%d builds=%d exec=%d query=%d", n, merged, conversions, builds, len(pool.calls), pool.queries)
				if n != wantClauses || int(merged) != wantClauses || conversions != wantBuild || builds != wantBuild ||
					len(pool.calls) != wantExec || pool.queries != 0 || !errors.Is(q.Error, wantErr) || !errors.Is(info.Error, wantErr) ||
					q.RowsAffected != int64(wantExec) || info.RowsAffected != q.RowsAffected || (info.Result != nil) != (wantExec == 1) {
					t.Fatalf("want clauses=%d builds=%d exec=%d err=%v, got rows=%d err=%v result=%+v", wantClauses, wantBuild, wantExec, wantErr, q.RowsAffected, q.Error, info)
				}
			})
		}
	}
}
