package kingbase

import (
	"database/sql"
	"slices"
)

// gokb skips assigning a NULL OUT value. Start each supported pure OUT with a
// fresh nullable value, and publish that value only when the call completes.
func stageProcedureOutputs(args []interface{}) ([]interface{}, func()) {
	var staged []interface{}
	var updates []func()
	for i, arg := range args {
		out, ok := arg.(sql.Out)
		if !ok || out.In {
			continue
		}
		var publish func()
		switch dest := out.Dest.(type) {
		case *sql.NullInt64:
			out.Dest, publish = stageNullableOutput(dest, args)
		case *sql.NullString:
			out.Dest, publish = stageNullableOutput(dest, args)
		case *sql.NullBool:
			out.Dest, publish = stageNullableOutput(dest, args)
		case *sql.NullFloat64:
			out.Dest, publish = stageNullableOutput(dest, args)
		}
		if publish == nil {
			continue
		}
		if staged == nil {
			staged = slices.Clone(args)
		}
		staged[i] = out
		updates = append(updates, publish)
	}
	if staged == nil {
		return args, nil
	}
	return staged, func() {
		for _, publish := range updates {
			publish()
		}
	}
}

func stageNullableOutput[T any](dest *T, args []interface{}) (interface{}, func()) {
	if dest == nil {
		return dest, nil
	}
	for _, arg := range args {
		if out, ok := arg.(sql.Out); ok && out.In && out.Dest == dest {
			// A CALL that aliases a destination with an INOUT must keep the
			// driver's input value and order of writes to that destination.
			return dest, nil
		}
	}
	value := new(T)
	return value, func() { *dest = *value }
}
