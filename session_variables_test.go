package kingbase

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestSessionVariables(t *testing.T) {
	db, d := openDryRun(t, ModeMySQL)
	for _, tc := range []struct {
		name, query      string
		args             []any
		built, explained string
		want             []any
	}{
		{"user", "SELECT @v, ?", []any{42}, "SELECT @v, ?", "SELECT @v, 42", []any{42}},
		{"at-and-colon", "SELECT @v, :answer, @answer", []any{sql.Named("answer", 42)}, "SELECT @v, ?, ?", "SELECT @v, 42, 42", []any{42, 42}},
		{"name-case", "SELECT @v, @V", []any{sql.Named("V", 42)}, "SELECT @v, ?", "SELECT @v, 42", []any{42}},
		{"nil-name", "SELECT @v, ?", []any{sql.Named("v", nil), 42}, "SELECT ?, ?", "SELECT NULL, 42", []any{nil, 42}},
		{"system", "SELECT @@version, @version", []any{sql.Named("version", 31)}, "SELECT @@version, ?", "SELECT @@version, 31", []any{31}},
		{"qualified", "SELECT @@session.autocommit, @v.name, @v", []any{sql.Named("v", 11)}, "SELECT @@session.autocommit, @v.name, ?", "SELECT @@session.autocommit, @v.name, 11", []any{11}},
		{"special-names", "SELECT @1, @_v, @用户, ?", []any{42}, "SELECT @1, @_v, @用户, ?", "SELECT @1, @_v, @用户, 42", []any{42}},
		{"literal-comment", "SELECT '@v', ? /* @@v @v ? */", []any{42}, "SELECT '@v', ? /* @@v @v ? */", "SELECT '@v', 42 /* @@v @v ? */", []any{42}},
		{"map", "SELECT @v, @answer", []any{map[string]any{"answer": 42}}, "SELECT @v, ?", "SELECT @v, 42", []any{42}},
		{"struct", "SELECT @v, @Answer", []any{struct{ Answer int }{42}}, "SELECT @v, ?", "SELECT @v, 42", []any{42}},
		{"ordinals", "SELECT $2, @v, $1", []any{11, 22}, "SELECT ?, @v, ?", "SELECT 22, @v, 11", []any{22, 11}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := Raw(db, tc.query, tc.args...)
			if q.Error != nil || q.Statement.SQL.String() != tc.built || !reflect.DeepEqual(q.Statement.Vars, tc.want) {
				t.Fatalf("sql=%s vars=%v err=%v", q.Statement.SQL.String(), q.Statement.Vars, q.Error)
			}
			if got := d.Explain(q.Statement.SQL.String(), q.Statement.Vars...); got != tc.explained {
				t.Fatalf("Explain=%q want=%q", got, tc.explained)
			}
		})
	}
	t.Run("transport-named", func(t *testing.T) {
		const query = "SELECT @v, :other, @v, ?"
		args := []any{sql.Named("other", 31), sql.Named("v", 11), 42}
		q, values, err := executionSQL(query, args, ModeMySQL)
		if err != nil || q != "SELECT $1, $2, $3, $4" || !reflect.DeepEqual(values, []any{11, 31, 11, 42}) || d.Explain(query, args...) != "SELECT 11, 31, 11, 42" {
			t.Fatalf("sql=%q args=%v err=%v", q, values, err)
		}
	})
	t.Run("required-colon", func(t *testing.T) {
		for _, args := range [][]any{nil, {sql.Named("other", 42)}} {
			if _, _, err := executionSQL("SELECT @v, :answer", args, ModeMySQL); err == nil || !strings.Contains(err.Error(), `missing MySQL bind "answer"`) || errors.Is(err, ErrSQLCompatibility) {
				t.Fatalf("unexpected binding error: %v", err)
			}
		}
	})
	t.Run("unbound-user", func(t *testing.T) {
		const query = "SELECT @v, @@version, @1, @_v"
		got, args, err := executionSQL(query, nil, ModeMySQL)
		if err != nil || got != query || len(args) != 0 {
			t.Fatalf("sql=%q args=%v err=%v", got, args, err)
		}
	})
	t.Run("never-forward-mixed", func(t *testing.T) {
		pool := &rawErrorPool{}
		root, err := gorm.Open(New(Config{Conn: pool, Mode: ModeMySQL}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		for _, prepared := range []bool{false, true} {
			session := root.Session(&gorm.Session{PrepareStmt: prepared})
			if prepared {
				defer session.ConnPool.(*gorm.PreparedStmtDB).Close()
			}
			for _, query := range []string{"SELECT @v, ?", "SELECT @@version, ?", "SELECT @1, ?", "SELECT @'v', ?"} {
				row := Raw(session, query, 42).Row()
				if row == nil || !errors.Is(row.Err(), ErrSQLCompatibility) {
					t.Errorf("unprotected Row: %s prepared=%v", query, prepared)
				}
				if rows, err := Raw(session, query, 42).Rows(); rows != nil || !errors.Is(err, ErrSQLCompatibility) {
					t.Errorf("Rows: %s err=%v", query, err)
				}
			}
			if err := Exec(session, "SET @v = ?", 42).Error; !errors.Is(err, ErrSQLCompatibility) {
				t.Errorf("Exec error=%v", err)
			}
		}
		if pool.calls != 0 {
			t.Fatalf("unsafe statement reached pool %d times", pool.calls)
		}
	})
}
