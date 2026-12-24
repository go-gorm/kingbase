package kingbase

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type createProbePool struct {
	capturePool
	queries int
}

// Count conversions separately from SQL rendering. The probe fails all
// QueryContext calls so an accidental retry is observable as well.
func TestUpdateAllReturningBuildOnce(t *testing.T) {
	type item struct {
		ID    uint
		Score int
	}
	type fixedID struct {
		ID uint `gorm:"primaryKey;autoIncrement:false"`
	}
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		for _, tc := range []string{"skip", "update", "dry-run", "no-returning"} {
			t.Run(string(mode)+"/"+tc, func(t *testing.T) {
				pool := &createProbePool{}
				conversions, builds := 0, 0
				db, err := gorm.Open(New(Config{Conn: pool, Mode: mode}), &gorm.Config{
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
				var q *gorm.DB
				switch tc {
				case "no-returning":
					q = db.Save(&[]fixedID{{11}, {12}})
				case "update":
					q = db.Save(&[]item{{11, 1}, {12, 2}})
				default:
					q = db.Select("ID").Save(&[]item{{11, 1}, {12, 2}})
				}
				c, ok := q.Statement.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
				if !ok || c.DoNothing != (tc != "update") || conversions != 1 || builds != 1 {
					t.Fatalf("clause=%+v conversions=%d builds=%d", c, conversions, builds)
				}
				wantExec, wantQuery := 0, 0
				switch tc {
				case "no-returning":
					wantExec = 1
				case "skip", "update":
					wantQuery = 1
				}
				if len(pool.calls) != wantExec || pool.queries != wantQuery || (q.Error != nil) != (wantQuery != 0) {
					t.Fatalf("exec=%d query=%d error=%v", len(pool.calls), pool.queries, q.Error)
				}
			})
		}
	}
}

func (pool *createProbePool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	pool.queries++
	return pool.capturePool.QueryContext(ctx, query, args...)
}

func (pool *createProbePool) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	pool.queries++
	return pool.capturePool.QueryRowContext(ctx, query, args...)
}

func TestInvalidCreateMapsNeverReachDriver(t *testing.T) {
	type item struct {
		ID   uint
		Code string
	}
	type namedMap map[string]any
	type namedSlice []map[string]any
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		for _, without := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/without-returning=%t", mode, without), func(t *testing.T) {
				pool := &createProbePool{}
				db, err := gorm.Open(New(Config{Conn: pool, Mode: mode, WithoutReturning: without}), &gorm.Config{DisableAutomaticPing: true, SkipDefaultTransaction: true})
				if err != nil {
					t.Fatal(err)
				}
				for _, input := range []any{
					[]map[string]string{{"code": "A"}}, &[]namedMap{{"code": "A"}}, namedSlice{{"code": "A"}},
					[]*map[string]any{{"code": "A"}}, [1]map[string]any{{"code": "A"}}, namedMap{"code": "A"},
				} {
					for _, conflict := range []bool{false, true} {
						query := db.Model(&item{})
						if conflict {
							query = query.Clauses(clause.OnConflict{DoNothing: true}, clause.Returning{})
						}
						result := query.Create(input)
						if !errors.Is(result.Error, ErrReturningMapping) || result.RowsAffected != 0 || len(pool.calls) != 0 || pool.queries != 0 {
							t.Fatalf("%T conflict=%t: err=%v affected=%d exec=%d query=%d", input, conflict, result.Error, result.RowsAffected, len(pool.calls), pool.queries)
						}
					}
				}
			})
		}
	}
}
