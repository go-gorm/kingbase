package kingbase

import (
	"database/sql"
	"testing"
)

func TestStageProcedureOutputs(t *testing.T) {
	number := sql.NullInt64{Int64: 42, Valid: true}
	text := sql.NullString{String: "old", Valid: true}
	flag := sql.NullBool{Bool: true, Valid: true}
	fraction := sql.NullFloat64{Float64: 0.5, Valid: true}
	inout := sql.NullInt64{Int64: 7, Valid: true}
	var textPointer *sql.NullString
	plainNumber := 99
	args := []interface{}{
		sql.Out{Dest: &number}, sql.Out{Dest: &text}, sql.Out{Dest: &flag}, sql.Out{Dest: &fraction},
		sql.Out{Dest: &inout, In: true}, sql.Out{Dest: &inout}, sql.Out{Dest: textPointer}, sql.Out{Dest: &plainNumber},
	}
	staged, publish := stageProcedureOutputs(args)
	if publish == nil || staged[0] == args[0] || args[0].(sql.Out).Dest != &number {
		t.Fatal("expected fresh destinations without changing the caller's arguments")
	}
	for i := 4; i < len(args); i++ {
		if staged[i] != args[i] {
			t.Errorf("argument %d must remain on the original driver path", i+1)
		}
	}
	*staged[1].(sql.Out).Dest.(*sql.NullString) = sql.NullString{String: "new", Valid: true}
	*staged[2].(sql.Out).Dest.(*sql.NullBool) = sql.NullBool{Bool: false, Valid: true}
	if number.Int64 != 42 || !number.Valid || text.String != "old" || !text.Valid || !flag.Bool || !flag.Valid {
		t.Fatal("staging changed a caller's destination before completion")
	}
	publish()
	if number != (sql.NullInt64{}) || fraction != (sql.NullFloat64{}) {
		t.Errorf("NULL outputs kept old values: number=%+v fraction=%+v", number, fraction)
	}
	if text != (sql.NullString{String: "new", Valid: true}) || flag != (sql.NullBool{Bool: false, Valid: true}) {
		t.Errorf("non-NULL outputs were not published: text=%+v flag=%+v", text, flag)
	}
}
