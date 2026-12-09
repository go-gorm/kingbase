package kingbase

import (
	"database/sql"
	"fmt"
	"reflect"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
)

// GORM v1.31.1 Scan accepts *[]map, but attempts to scan each RETURNING
// scalar directly into a map when Dest is []map. Adapt only the create step,
// then restore Dest before associations/hooks. Maps retain their original
// identity; CreateInBatches also reaches this path with value subslices.
func createWithMapReturning(config *callbacks.Config) func(*gorm.DB) {
	create := callbacks.Create(config)
	ordinaryCreate := create
	create = func(db *gorm.DB) {
		if !createCountedDoNothing(db) {
			ordinaryCreate(db)
		}
	}
	return func(db *gorm.DB) {
		var input []map[string]interface{}
		switch dest := db.Statement.Dest.(type) {
		case []map[string]interface{}:
			input = dest
		case *[]map[string]interface{}:
			if dest == nil {
				create(db)
				return
			}
			input = *dest
		default:
			create(db)
			return
		}
		// Scan appends result maps. A batch subslice can share spare capacity
		// with the next batch; never let those appends overwrite future input.
		batch := append([]map[string]interface{}(nil), input...)
		original := db.Statement.Dest
		db.Statement.Dest = &batch
		defer func() {
			db.Statement.Dest = original
			if dest, ok := original.(*[]map[string]interface{}); ok {
				*dest = batch
			}
		}()
		create(db)
		mergeMapReturning(db)
	}
}

// Count real RETURNING rows separately from GORM v1.31.1's destination cursor.
// ScanOnConflictDoNothing advances RowsAffected when skipping caller-owned IDs;
// those cursor increments must not become affected database rows. Keep GORM's
// field scanning and statement construction, including hooks/default values.
func createCountedDoNothing(db *gorm.DB) bool {
	conflict, ok := db.Statement.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if !ok || !conflict.DoNothing || db.DryRun || db.Error != nil {
		return false
	}
	// Use the public standard value converter, then build exactly once.
	// Rebuilding an already rendered VALUES clause would invoke user
	// GormValue expressions twice and could change their values or effects.
	if db.Statement.Schema != nil {
		if !db.Statement.Unscoped {
			for _, c := range db.Statement.Schema.CreateClauses {
				db.Statement.AddClause(c)
			}
		}
		if _, exists := db.Statement.Clauses["RETURNING"]; !exists {
			var columns []clause.Column
			for _, field := range db.Statement.Schema.FieldsWithDefaultDBValue {
				if field.Readable {
					columns = append(columns, clause.Column{Name: field.DBName})
				}
			}
			if len(columns) > 0 {
				db.Statement.AddClause(clause.Returning{Columns: columns})
			}
		}
	}
	if db.Error != nil {
		return true
	}
	returning, ok := db.Statement.Clauses["RETURNING"].Expression.(clause.Returning)
	if !ok {
		return false
	}
	originalReturning := db.Statement.Clauses["RETURNING"]
	kind := db.Statement.ReflectValue.Kind()
	if len(returning.Columns) > 0 && !(len(returning.Columns) == 1 && returning.Columns[0].Name == "*") &&
		(kind == reflect.Slice || kind == reflect.Array) && db.Statement.ReflectValue.Len() > 0 {
		if db.AddError(validateConflictReturningInput(db.Statement.ReflectValue, db.Statement.Schema)) != nil {
			return true
		}
	}
	if db.Statement.SQL.Len() > 0 && len(returning.Columns) > 0 &&
		!(len(returning.Columns) == 1 && returning.Columns[0].Name == "*") &&
		(kind == reflect.Slice || kind == reflect.Array) && db.Statement.ReflectValue.Len() > 1 {
		db.AddError(fmt.Errorf("%w: prebuilt batch SQL requires an independent result destination", ErrReturningMapping))
		return true
	}
	var plan *conflictIdentityPlan
	var err error
	if db.Statement.SQL.Len() == 0 {
		db.Statement.AddClauseIfNotExists(clause.Insert{})
		db.Statement.AddClause(callbacks.ConvertToCreateValues(db.Statement))
		if db.Error != nil {
			return true
		}
		plan, err = planConflictIdentities(db, returning)
		if db.AddError(err) != nil {
			return true
		}
		if plan != nil {
			defer func() { db.Statement.Clauses["RETURNING"] = originalReturning }()
		}
		db.Statement.Build(db.Statement.BuildClauses...)
		if db.Error != nil {
			return true
		}
	} else {
		// Prebuilt single-input SQL needs the same unambiguous destination
		// scan. Partial multi-input SQL was rejected above before execution.
		plan, err = planConflictIdentities(db, returning)
		if db.AddError(err) != nil {
			return true
		}
	}
	rows, err := db.Statement.ConnPool.QueryContext(db.Statement.Context, db.Statement.SQL.String(), db.Statement.Vars...)
	if db.AddError(err) != nil {
		return true
	}
	defer rows.Close()
	counted := &countedReturningRows{Rows: rows}
	mode := gorm.ScanOnConflictDoNothing
	if len(returning.Columns) > 0 && !(len(returning.Columns) == 1 && returning.Columns[0].Name == "*") {
		mode |= gorm.ScanUpdate
	}
	if plan != nil {
		plan.scan(counted, db)
	} else {
		gorm.Scan(counted, db, mode)
	}
	// Scan may stop once all destinations have nonzero IDs. Consume the
	// remaining result to count every returned row and surface late errors.
	for counted.Next() {
	}
	db.AddError(counted.Err())
	db.AddError(counted.Close())
	db.RowsAffected = counted.count
	if db.Statement.Result != nil {
		db.Statement.Result.RowsAffected = db.RowsAffected
	}
	return true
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

// mergeMapReturning repairs GORM v1.31.1's *[]map scan shape for ordinary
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
