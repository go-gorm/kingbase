package kingbase

import (
	"database/sql"
	"fmt"
	"reflect"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
)

// ConvertToCreateValues uses an exact type switch for maps. Anything else
// in a slice is treated as a struct and accessed with reflect.Value.Field.
// Prebuilt SQL skips conversion and can still scan into compatible typed maps.
func validateCreateMapInput(db *gorm.DB) {
	stmt := db.Statement
	if db.Error != nil || stmt.SQL.Len() != 0 || !stmt.ReflectValue.IsValid() {
		return
	}
	switch stmt.Dest.(type) {
	case map[string]interface{}, *map[string]interface{}, []map[string]interface{}, *[]map[string]interface{}:
		return
	}
	typ := stmt.ReflectValue.Type()
	if typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
		typ = typ.Elem()
		if typ.Kind() == reflect.Ptr {
			typ = typ.Elem()
		}
	}
	if typ.Kind() == reflect.Map {
		db.AddError(fmt.Errorf("%w: cannot build INSERT from %T; use map[string]any or []map[string]any", ErrReturningMapping, stmt.Dest))
	}
}

// GORM appends RETURNING rows to a map slice. Keep that temporary slice
// private: CreateInBatches copies every element of Dest into the caller.
func createWithMapReturning(config *callbacks.Config) func(*gorm.DB) {
	ordinaryCreate := callbacks.Create(config)
	return func(db *gorm.DB) {
		if db.Error != nil || createConflictReturning(db) {
			return
		}
		original := db.Statement.Dest
		var input []map[string]interface{}
		switch dest := original.(type) {
		case []map[string]interface{}:
			input = dest
		case *[]map[string]interface{}:
			input = *dest
		default:
			ordinaryCreate(db)
			return
		}
		// Cap the slice at the batch boundary so Scan cannot append into
		// the next batch, even when the caller supplied spare capacity.
		batch := input[:len(input):len(input)]
		db.Statement.Dest = &batch
		defer func() { db.Statement.Dest = original }()
		ordinaryCreate(db)
		mergeMapReturning(db)
		copy(input, batch) // also propagate initialization of nil maps
	}
}

func returningAll(returning clause.Returning) bool {
	return len(returning.Columns) == 0 || (len(returning.Columns) == 1 && returning.Columns[0].Name == "*")
}

// DO NOTHING and conditional updates may return only a subset of the input.
// Map batches also need an explicit destination for each returned row, even
// for unconditional updates. Count actual rows separately from GORM's cursor.
func createConflictReturning(db *gorm.DB) bool {
	stmt := db.Statement
	conflict, ok := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if !ok || db.DryRun {
		return false
	}
	input := stmt.ReflectValue
	batch := input.Kind() == reflect.Slice || input.Kind() == reflect.Array
	maps := batch && input.Len() > 0 && reflect.Indirect(input.Index(0)).Kind() == reflect.Map
	conditional := batch && len(conflict.Where.Exprs) > 0
	// Save on a slice requests UpdateAll. Only ConvertToCreateValues knows
	// whether any selected columns can actually be updated.
	maySkip := batch && conflict.UpdateAll && stmt.SQL.Len() == 0
	if !conflict.DoNothing && !maps && !conditional && !maySkip {
		return false
	}
	// Delegate before touching the statement. A field's create clause may
	// itself supply RETURNING, so its presence precludes an early decision.
	_, explicit := stmt.Clauses["RETURNING"]
	hasDefaults := stmt.Schema != nil && len(stmt.Schema.FieldsWithDefaultDBValue) > 0
	hasCreateClauses := stmt.Schema != nil && !stmt.Unscoped && len(stmt.Schema.CreateClauses) > 0
	if !explicit && !hasDefaults && !hasCreateClauses {
		return false
	}
	if hasCreateClauses {
		for _, c := range stmt.Schema.CreateClauses {
			stmt.AddClause(c)
		}
		if db.Error != nil {
			return true
		}
	}
	if _, exists := stmt.Clauses["RETURNING"]; !exists && stmt.Schema != nil {
		var columns []clause.Column
		for _, field := range stmt.Schema.FieldsWithDefaultDBValue {
			if field.Readable {
				columns = append(columns, clause.Column{Name: field.DBName})
			}
		}
		if len(columns) > 0 {
			stmt.AddClause(clause.Returning{Columns: columns})
		}
	}
	ret, hasReturning := stmt.Clauses["RETURNING"]
	returning, _ := ret.Expression.(clause.Returning)
	prebuilt := stmt.SQL.Len() > 0
	// Keep the early input check for known partial results, before GORM
	// accesses model fields. Ordinary UpdateAll may still update every row.
	needsMatch := func(c clause.OnConflict) bool {
		if !hasReturning || !batch || input.Len() == 0 {
			return false
		}
		if maps {
			return true
		}
		if c.DoNothing {
			return !returningAll(returning)
		}
		return conditional
	}
	checked := needsMatch(conflict)
	if checked && db.AddError(validateConflictReturningInput(input, stmt.Schema)) != nil {
		return true
	}
	// Convert and build only once: user GormValue expressions may have effects.
	if !prebuilt {
		stmt.AddClauseIfNotExists(clause.Insert{})
		stmt.AddClause(callbacks.ConvertToCreateValues(stmt))
		if db.Error != nil {
			return true
		}
		conflict, _ = stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	}
	var plan *conflictIdentityPlan
	if needsMatch(conflict) {
		if !checked && db.AddError(validateConflictReturningInput(input, stmt.Schema)) != nil {
			return true
		}
		if prebuilt && input.Len() > 1 {
			db.AddError(fmt.Errorf("%w: prebuilt batch SQL requires an independent result destination", ErrReturningMapping))
			return true
		}
		originalReturning := stmt.Clauses["RETURNING"]
		defer func() { stmt.Clauses["RETURNING"] = originalReturning }()
		var err error
		plan, err = planConflictIdentities(db, returning)
		if db.AddError(err) != nil {
			return true
		}
	}
	if !prebuilt {
		stmt.Build(stmt.BuildClauses...)
		if db.Error != nil {
			return true
		}
	}
	if !hasReturning {
		// Re-entering callbacks.Create would apply model clauses a second
		// time. RawExec runs the built INSERT and fills RowsAffected/WithResult.
		callbacks.RawExec(db)
		return true
	}
	rows, err := stmt.ConnPool.QueryContext(stmt.Context, stmt.SQL.String(), stmt.Vars...)
	if db.AddError(err) != nil {
		return true
	}
	defer rows.Close()
	counted := &countedReturningRows{Rows: rows}
	if plan != nil {
		plan.scan(counted, db)
	} else {
		// Real UpdateAll updates in place, including RETURNING *. A struct
		// DO NOTHING RETURNING * instead yields the returned subset.
		mode := gorm.ScanUpdate
		if conflict.DoNothing {
			mode = gorm.ScanOnConflictDoNothing
			if !returningAll(returning) {
				mode |= gorm.ScanUpdate
			}
		}
		gorm.Scan(counted, db, mode)
	}
	// Scan may stop once all destinations have nonzero IDs. Consume the
	// remaining result to count every returned row and surface late errors.
	for counted.Next() {
	}
	db.AddError(counted.Err())
	db.AddError(counted.Close())
	recordConflictRows(db, counted.count, batch)
	return true
}

func recordConflictRows(db *gorm.DB, count int64, batch bool) {
	db.RowsAffected = count
	result := db.Statement.Result
	if result == nil {
		return
	}
	if !batch {
		result.RowsAffected = count
		return
	}
	// WithResult resets once per operation. CreateInBatches shares it across
	// sub-statements, including a final all-skipped batch.
	result.RowsAffected += count
	// Inside an existing transaction GORM ignores the failed nested Begin,
	// but its temporary error also reached the shared result. Never clear
	// a real execution, scan or close error.
	if db.Error != nil || db.SkipDefaultTransaction || result.Error != gorm.ErrInvalidTransaction {
		return
	}
	pool := db.Statement.ConnPool
	if wrapped, ok := pool.(*sqlExecutionPool); ok {
		pool = wrapped.ConnPool
	}
	if _, inTx := pool.(gorm.TxCommitter); inTx {
		result.Error = nil
	}
}

type countedReturningRows struct {
	*sql.Rows
	count int64
}

// GORM applies MapColumns by modifying the slice returned by Columns.
// A per-row scan must not mutate the SDK header or remap a prior row's labels.
func (rows *countedReturningRows) Columns() ([]string, error) {
	columns, err := rows.Rows.Columns()
	if err != nil {
		return nil, err
	}
	return append([]string(nil), columns...), nil
}

func (rows *countedReturningRows) Next() bool {
	if rows.Rows.Next() {
		rows.count++
		return true
	}
	return false
}

// mergeMapReturning repairs GORM's *[]map scan shape for ordinary
// INSERT ... RETURNING: Scan appends result-only maps after the input maps.
// Row order is usable only when every inserted input returned one result, so
// conflict clauses are deliberately excluded.
func mergeMapReturning(db *gorm.DB) {
	if db.Error != nil || db.DryRun || db.RowsAffected <= 0 {
		return
	}
	if _, hasConflict := db.Statement.Clauses["ON CONFLICT"]; hasConflict {
		return
	}
	batch, ok := db.Statement.Dest.(*[]map[string]interface{})
	if !ok || batch == nil {
		return
	}
	count := int(db.RowsAffected)
	if count > len(*batch)/2 || len(*batch) != 2*count {
		return
	}
	for i := 0; i < count; i++ {
		if (*batch)[i] == nil {
			(*batch)[i] = make(map[string]interface{})
		}
		for key, value := range (*batch)[count+i] {
			(*batch)[i][key] = value
		}
	}
	*batch = (*batch)[:count]
}
