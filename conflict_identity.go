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

// Match each actual returned primary-key tuple to its original input. Missing
// ordinary integer identities are reserved before the single bulk INSERT;
// skipped caller objects keep their old IDs and sequence gaps remain normal.
func planConflictIdentities(db *gorm.DB, returning clause.Returning) (*conflictIdentityPlan, error) {
	stmt := db.Statement
	if len(returning.Columns) == 0 || (len(returning.Columns) == 1 && returning.Columns[0].Name == "*") {
		return nil, nil
	}
	input := stmt.ReflectValue
	if input.Kind() != reflect.Slice && input.Kind() != reflect.Array {
		return nil, nil
	}
	if input.Len() == 0 {
		return nil, nil
	}
	if reflect.Indirect(input.Index(0)).Kind() == reflect.Map {
		input = reflect.Indirect(reflect.ValueOf(stmt.Dest))
	}
	// A returned row from a single input has an unambiguous destination.
	// Do not use ScanOnConflictDoNothing's nonzero-field heuristic or append
	// result-only maps, and do not require a knowable/generated primary key.
	if input.Len() == 1 {
		return &conflictIdentityPlan{input: input, returning: returning, columns: len(returning.Columns), single: true}, nil
	}
	if stmt.Schema == nil || len(stmt.Schema.PrimaryFields) == 0 {
		return nil, fmt.Errorf("%w: a primary key is required", ErrReturningMapping)
	}
	for _, column := range returning.Columns {
		name := strings.TrimSpace(column.Name)
		if name == "*" || strings.HasSuffix(name, ".*") {
			return nil, fmt.Errorf("%w: mixed wildcard RETURNING", ErrReturningMapping)
		}
	}
	values, ok := stmt.Clauses["VALUES"].Expression.(clause.Values)
	if !ok || len(values.Values) != input.Len() {
		return nil, fmt.Errorf("%w: input and VALUES differ", ErrReturningMapping)
	}
	copyValues := clause.Values{Columns: append([]clause.Column(nil), values.Columns...), Values: make([][]interface{}, len(values.Values))}
	for i, row := range values.Values {
		copyValues.Values[i] = append([]interface{}(nil), row...)
	}
	fields := stmt.Schema.PrimaryFields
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
				return nil, fmt.Errorf("%w: primary key %q: %w", ErrReturningMapping, field.DBName, err)
			}
			if defaultConflictKey(value) {
				missing = append(missing, i)
				continue
			}
			keys[i][f] = value
			copyValues.Values[i][column] = value
		}
		if len(missing) > 0 {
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
	if len(columns) != plan.columns+len(plan.fields) {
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
