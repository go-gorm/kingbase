package kingbase

import (
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

type conflictIdentityPlan struct {
	fields      []*schema.Field
	input       reflect.Value
	positions   map[string][]int
	returning   clause.Returning
	columns     int
	literalKeys bool
	single      bool
}

// Validate destinations before INSERT and again at scan entry. Prebuilt SQL
// bypasses GORM's value converter, so its input checks cannot protect scan.
func validateConflictReturningInput(input reflect.Value, model *schema.Schema) error {
	if (input.Kind() != reflect.Slice && input.Kind() != reflect.Array) || input.Len() == 0 {
		return fmt.Errorf("%w: a nonempty input slice or array is required", ErrReturningMapping)
	}
	for index := 0; index < input.Len(); index++ {
		target := reflect.Indirect(input.Index(index))
		switch target.Kind() {
		case reflect.Map:
			if target.Type().Key().Kind() != reflect.String {
				return fmt.Errorf("%w: input %d requires string map keys", ErrReturningMapping, index)
			}
			if target.IsNil() && !target.CanSet() {
				return fmt.Errorf("%w: input %d is a nil map that cannot be initialized", ErrReturningMapping, index)
			}
		case reflect.Struct:
			if model == nil || target.Type() != model.ModelType || !target.CanSet() {
				return fmt.Errorf("%w: input %d requires a writable struct matching the model", ErrReturningMapping, index)
			}
		default:
			return fmt.Errorf("%w: input %d is not a struct or map destination", ErrReturningMapping, index)
		}
	}
	return nil
}

// In an upsert, an existing row may have a different primary key from the
// proposed insert. Only explicit, unchanged conflict columns identify both.
// The database checks that ON CONFLICT has a matching unique index.
func conflictUpdateFields(model *schema.Schema, conflict clause.OnConflict) ([]*schema.Field, error) {
	if len(conflict.Columns) == 0 || conflict.OnConstraint != "" {
		return nil, fmt.Errorf("%w: batch updates require explicit conflict columns", ErrReturningMapping)
	}
	fields := make([]*schema.Field, 0, len(conflict.Columns))
	for _, column := range conflict.Columns {
		field := model.FieldsByDBName[column.Name]
		if field == nil || column.Raw || column.Table != "" || column.Alias != "" {
			return nil, fmt.Errorf("%w: unknown or computed conflict column %q", ErrReturningMapping, column.Name)
		}
		for _, assignment := range conflict.DoUpdates {
			target := assignment.Column
			if target.Raw || model.FieldsByDBName[target.Name] == nil || strings.EqualFold(target.Name, field.DBName) {
				return nil, fmt.Errorf("%w: update may change conflict column %q", ErrReturningMapping, column.Name)
			}
		}
		fields = append(fields, field)
	}
	return fields, nil
}

// Match actual returned rows to their inputs. Only DO NOTHING may reserve
// missing integer identities: a skipped row will never return its old ID.
func planConflictIdentities(db *gorm.DB, returning clause.Returning) (*conflictIdentityPlan, error) {
	stmt := db.Statement
	input := stmt.ReflectValue
	// A returned row from a single input has an unambiguous destination.
	// Do not use ScanOnConflictDoNothing's nonzero-field heuristic or append
	// result-only maps, and do not require a knowable/generated primary key.
	if input.Len() == 1 {
		return &conflictIdentityPlan{input: input, returning: returning, columns: len(returning.Columns), single: true}, nil
	}
	if stmt.Schema == nil {
		return nil, fmt.Errorf("%w: a model is required", ErrReturningMapping)
	}
	// ConvertToCreateValues may have expanded UpdateAll into assignments.
	conflict, ok := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if !ok {
		return nil, fmt.Errorf("%w: missing conflict policy", ErrReturningMapping)
	}
	fields := stmt.Schema.PrimaryFields
	if !conflict.DoNothing {
		var err error
		fields, err = conflictUpdateFields(stmt.Schema, conflict)
		if err != nil {
			return nil, err
		}
	} else if len(fields) == 0 {
		return nil, fmt.Errorf("%w: a primary key is required", ErrReturningMapping)
	}
	for _, column := range returning.Columns {
		name := strings.TrimSpace(column.Name)
		if !returningAll(returning) && (name == "*" || strings.HasSuffix(name, ".*")) {
			return nil, fmt.Errorf("%w: mixed wildcard RETURNING", ErrReturningMapping)
		}
	}
	values, ok := stmt.Clauses["VALUES"].Expression.(clause.Values)
	if !ok || len(values.Values) != input.Len() {
		return nil, fmt.Errorf("%w: input and VALUES differ", ErrReturningMapping)
	}
	// Preserve the empty-batch rejection in valuesClauseBuilder. Reserving
	// identities for RETURNING * would otherwise manufacture an insert column.
	if returningAll(returning) && len(values.Columns) == 0 {
		return nil, fmt.Errorf("%w: batch RETURNING * requires an insert column", gorm.ErrInvalidData)
	}
	copyValues := clause.Values{Columns: append([]clause.Column(nil), values.Columns...), Values: make([][]interface{}, len(values.Values))}
	for i, row := range values.Values {
		copyValues.Values[i] = append([]interface{}(nil), row...)
	}
	keys := make([][]interface{}, input.Len())
	for i := range keys {
		keys[i] = make([]interface{}, len(fields))
	}
	allocated := make([]bool, input.Len())
	literalKeys := true
	for f, field := range fields {
		column := -1
		for i, col := range copyValues.Columns {
			if col.Name == field.DBName {
				column = i
				break
			}
		}
		absent := column < 0
		if absent {
			if !conflict.DoNothing {
				return nil, fmt.Errorf("%w: missing conflict column %q", ErrReturningMapping, field.DBName)
			}
			column = len(copyValues.Columns)
			copyValues.Columns = append(copyValues.Columns, clause.Column{Name: field.DBName})
			for i := range copyValues.Values {
				copyValues.Values[i] = append(copyValues.Values[i], nil)
			}
		}
		var missing []int
		for i, row := range copyValues.Values {
			if absent || defaultConflictKey(row[column]) {
				missing = append(missing, i)
				continue
			}
			if !literalConflictKey(row[column]) {
				literalKeys = false
			}
			value, err := resolveConflictKey(db, row[column], 0)
			if err != nil {
				return nil, fmt.Errorf("%w: matching column %q: %w", ErrReturningMapping, field.DBName, err)
			}
			if !conflict.DoNothing && value == nil {
				return nil, fmt.Errorf("%w: NULL conflict column %q", ErrReturningMapping, field.DBName)
			}
			if defaultConflictKey(value) {
				missing = append(missing, i)
				continue
			}
			keys[i][f] = value
			copyValues.Values[i][column] = value
		}
		if len(missing) > 0 {
			if !conflict.DoNothing {
				return nil, fmt.Errorf("%w: DEFAULT conflict column %q", ErrReturningMapping, field.DBName)
			}
			ids, err := reserveConflictIdentities(db, field, len(missing))
			if err != nil {
				return nil, err
			}
			for n, index := range missing {
				keys[index][f] = ids[n]
				copyValues.Values[index][column] = ids[n]
				allocated[index] = true
			}
		}
	}
	plan := &conflictIdentityPlan{fields: fields, input: input, positions: map[string][]int{}, returning: returning, columns: len(returning.Columns), literalKeys: literalKeys}
	for i, parts := range keys {
		key, err := conflictTuple(fields, parts)
		if err != nil {
			return nil, err
		}
		if len(plan.positions[key]) > 0 && (!conflict.DoNothing || returningAll(returning)) {
			return nil, fmt.Errorf("%w: duplicate matching keys in batch", ErrReturningMapping)
		}
		plan.positions[key] = append(plan.positions[key], i)
	}
	for i, generated := range allocated {
		if generated {
			key, _ := conflictTuple(fields, keys[i])
			if len(plan.positions[key]) > 1 {
				return nil, fmt.Errorf("%w: generated identities repeat within the conflict batch", ErrReturningMapping)
			}
		}
	}
	internal := append([]clause.Column(nil), returning.Columns...)
	if len(internal) == 0 {
		internal = []clause.Column{{Name: "*", Raw: true}}
	}
	for _, field := range fields {
		alias := "__kb_returning_identity"
		for {
			collision := false
			for name := range stmt.Schema.FieldsByDBName {
				if strings.EqualFold(name, alias) {
					collision = true
				}
			}
			for _, col := range internal {
				if strings.EqualFold(col.Name, alias) || strings.EqualFold(col.Alias, alias) {
					collision = true
				}
			}
			for name, mapped := range stmt.ColumnMapping {
				if strings.EqualFold(name, alias) || strings.EqualFold(mapped, alias) {
					collision = true
				}
			}
			if !collision {
				break
			}
			alias += "_"
		}
		internal = append(internal, clause.Column{Name: field.DBName, Alias: alias})
	}
	stmt.AddClause(copyValues)
	returnClause := stmt.Clauses["RETURNING"]
	returnClause.Expression = clause.Returning{Columns: internal}
	stmt.Clauses["RETURNING"] = returnClause
	return plan, nil
}

func (plan *conflictIdentityPlan) scan(rows *countedReturningRows, db *gorm.DB) {
	if db.AddError(validateConflictReturningInput(plan.input, db.Statement.Schema)) != nil {
		return
	}
	columns, err := rows.Columns()
	if db.AddError(err) != nil {
		return
	}
	// RETURNING * expands on the server. Only the trailing matching
	// columns are private, including when the table has extra columns.
	if returningAll(plan.returning) {
		plan.columns = len(columns) - len(plan.fields)
	}
	if plan.columns <= 0 || len(columns) != plan.columns+len(plan.fields) {
		db.AddError(fmt.Errorf("%w: unexpected RETURNING identity column count", ErrReturningMapping))
		return
	}
	for rows.Next() {
		values := make([]interface{}, len(columns))
		destinations := make([]interface{}, len(columns))
		for i := range values {
			destinations[i] = &values[i]
		}
		if db.AddError(rows.Scan(destinations...)) != nil {
			return
		}
		positions := []int{0}
		if plan.single {
			if rows.count > 1 {
				db.AddError(fmt.Errorf("%w: a single input returned multiple rows", ErrReturningMapping))
				return
			}
		} else {
			key, err := conflictTuple(plan.fields, values[plan.columns:])
			if db.AddError(err) != nil {
				return
			}
			positions = plan.positions[key]
			delete(plan.positions, key)
		}
		if len(positions) == 0 {
			db.AddError(fmt.Errorf("%w: RETURNING identity has no matching input", ErrReturningMapping))
			return
		}
		for _, index := range positions {
			if index < 0 || index >= plan.input.Len() {
				db.AddError(fmt.Errorf("%w: RETURNING input position is out of range", ErrReturningMapping))
				return
			}
		}

		// Identical caller-supplied primary keys already have the correct ID.
		// Never guess which object should receive additional server fields.
		if len(positions) > 1 {
			pkOnly := plan.literalKeys
			mapInput := reflect.Indirect(plan.input.Index(0)).Kind() == reflect.Map
			for i, column := range plan.returning.Columns {
				name := columns[i]
				if mapped, ok := db.Statement.ColumnMapping[name]; ok {
					name = mapped
				}
				primary := false
				for _, field := range plan.fields {
					if column.Name == field.DBName && column.Alias == "" && !column.Raw {
						// MapColumns must still target this same known key. A
						// different map key or struct field requests extra output.
						primary = name == field.DBName
						if !mapInput {
							primary = db.Statement.Schema.LookUpField(name) == field
						}
						break
					}
				}
				if !primary {
					pkOnly = false
				}
			}
			if !pkOnly {
				db.AddError(fmt.Errorf("%w: ambiguous duplicate primary keys in partial RETURNING", ErrReturningMapping))
				return
			}
			continue
		}
		index := positions[0]
		target := reflect.Indirect(plan.input.Index(index))
		if target.Kind() == reflect.Map {
			if target.IsNil() {
				target.Set(reflect.MakeMap(target.Type()))
			}
			for i := 0; i < plan.columns; i++ {
				name := columns[i]
				if mapped, ok := db.Statement.ColumnMapping[name]; ok {
					name = mapped
				}
				value := reflect.ValueOf(values[i])
				if !value.IsValid() {
					value = reflect.Zero(target.Type().Elem())
				}
				if !value.Type().AssignableTo(target.Type().Elem()) {
					db.AddError(fmt.Errorf("%w: RETURNING column %q cannot be assigned to map value type %s", ErrReturningMapping, name, target.Type().Elem()))
					return
				}
				target.SetMapIndex(reflect.ValueOf(name).Convert(target.Type().Key()), value)
			}
			continue
		}
		decoded := reflect.New(db.Statement.Schema.ModelType)
		scan := db.Session(&gorm.Session{NewDB: true, Initialized: true})
		scan.Statement.Schema = db.Statement.Schema
		scan.Statement.Dest = decoded.Interface()
		scan.Statement.ReflectValue = decoded.Elem()
		scan.Statement.ColumnMapping = db.Statement.ColumnMapping
		gorm.Scan(rows, scan, gorm.ScanInitialized|gorm.ScanUpdate)
		if scan.Error != nil {
			db.AddError(fmt.Errorf("%w: decode RETURNING row: %w", ErrReturningMapping, scan.Error))
			return
		}
		for i := 0; i < plan.columns; i++ {
			name := columns[i]
			if mapped, ok := db.Statement.ColumnMapping[name]; ok {
				name = mapped
			}
			field := db.Statement.Schema.LookUpField(name)
			if field == nil || !field.Readable {
				continue
			}
			value := field.ReflectValueOf(db.Statement.Context, decoded.Elem()).Interface()
			if err := field.Set(db.Statement.Context, target, value); err != nil {
				db.AddError(fmt.Errorf("%w: RETURNING column %q: %w", ErrReturningMapping, name, err))
				return
			}
		}
	}
}
