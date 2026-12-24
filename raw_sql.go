package kingbase

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Model and Table may return a DB that GORM mutates in place. Clone its
// statement before building a replacement template, keeping the transaction,
// model, settings and context but not the previous SQL's positional values.
func sqlTemplateSession(db *gorm.DB) *gorm.DB {
	tx := db.Session(&gorm.Session{Initialized: true})
	if tx.Error != nil {
		return tx
	}
	tx.Statement.SQL.Reset()
	tx.Statement.Vars = nil
	return tx
}

// Raw builds raw SQL with lexical bind recognition. Use it for SQL templates
// containing literal/comment question marks: GORM's Raw parses its template
// before Dialector callbacks run and cannot be intercepted at execution time.
func Raw(db *gorm.DB, query string, args ...interface{}) *gorm.DB {
	tx := sqlTemplateSession(db)
	if tx.Error == nil {
		tx = tx.Raw("?", Expr(query, args...))
	}
	if tx.Error != nil {
		// Retain the failed template for diagnostics, never a partial query.
		tx.Statement.SQL.Reset()
		tx.Statement.SQL.WriteString(query)
		// With no SQL, Find tries to infer a table from scalar destinations
		// and wraps a second error, hiding the original from errors.Is.
		if query == "" {
			tx.Statement.SQL.WriteByte(' ')
		}
		tx.Statement.Vars = nil
	}
	return tx
}

// Exec is the lexical counterpart of gorm.DB.Exec. It executes once; a write
// whose outcome is uncertain is never retried through another execution path.
func Exec(db *gorm.DB, query string, args ...interface{}) *gorm.DB {
	tx := sqlTemplateSession(db)
	if tx.Error != nil {
		return tx
	}
	return tx.Exec("?", Expr(query, args...))
}

// Expr can also be used with Where or Clauses. Values and structured
// GORM expressions are still passed through Statement.AddVar.
func Expr(query string, args ...interface{}) clause.Expression { return sqlExpression{query, args} }

type sqlExpression struct {
	query string
	args  []interface{}
}

func (expr sqlExpression) Build(builder clause.Builder) {
	if strings.TrimSpace(expr.query) == "" {
		builder.AddError(fmt.Errorf("%w: empty SQL template", ErrSQLCompatibility))
		return
	}
	mode := ModeOracle
	if stmt, ok := builder.(*gorm.Statement); ok {
		if d, ok := stmt.DB.Dialector.(interface{ DatabaseMode() Mode }); ok {
			mode = d.DatabaseMode()
		}
	}
	named := map[string]interface{}{}
	var positional []int
	for i, v := range expr.args {
		if n, ok := v.(sql.NamedArg); ok && n.Name != "" {
			named[n.Name] = n.Value
			continue
		}
		positional = append(positional, i)
		switch v := v.(type) {
		case map[string]interface{}:
			for k, x := range v {
				named[k] = x
			}
		default:
			addSQLNamedFields(named, reflect.ValueOf(v), nil)
		}
	}
	used := make([]bool, len(expr.args))
	next := 0
	start := 0
	for _, token := range sqlTokens(expr.query, mode) {
		if token.unclosed {
			builder.AddError(fmt.Errorf("%w: unclosed SQL quote or block comment", ErrSQLCompatibility))
			return
		}
		if !token.isBind(named) {
			continue
		}
		var value interface{}
		index := -1
		if token.name != "" {
			var ok bool
			value, ok = named[token.name]
			if !ok {
				// Preserve GORM's unresolved @names outside MySQL mode.
				if expr.query[token.start] == '@' {
					continue
				}
				if mode == ModeOracle {
					index = oracleGeneratedIndex(token.name)
				}
				if index < 0 || index >= len(expr.args) {
					builder.AddError(fmt.Errorf("kingbase: missing SQL bind %q", token.name))
					return
				}
			}
		} else if token.ordinal != 0 {
			index = token.ordinal - 1
		} else {
			if next >= len(positional) {
				builder.AddError(fmt.Errorf("kingbase: missing SQL bind argument %d", next+1))
				return
			}
			index = positional[next]
			next++
		}
		if index >= 0 {
			if index >= len(expr.args) {
				builder.AddError(fmt.Errorf("kingbase: invalid SQL bind ordinal %d", token.ordinal))
				return
			}
			value = expr.args[index]
			if n, ok := value.(sql.NamedArg); ok {
				if n.Name != "" {
					builder.AddError(fmt.Errorf("kingbase: missing SQL bind %q", token.name))
					return
				}
				value = n.Value
			}
			used[index] = true
		} else if token.ordinal < 0 {
			builder.AddError(fmt.Errorf("kingbase: invalid SQL bind ordinal"))
			return
		}
		_, _ = builder.WriteString(expr.query[start:token.start])
		before := strings.TrimSpace(expr.query[:token.start])
		addSQLValue(builder, value, strings.HasSuffix(before, "("), nil)
		if stmt, ok := builder.(*gorm.Statement); ok && stmt.Error != nil {
			return
		}
		start = token.end
	}
	_, _ = builder.WriteString(expr.query[start:])
	for i, v := range expr.args {
		if used[i] {
			continue
		}
		if n, ok := v.(sql.NamedArg); ok && n.Name != "" {
			continue
		}
		switch reflect.Indirect(reflect.ValueOf(v)).Kind() {
		case reflect.Struct, reflect.Map:
			if len(named) > 0 {
				continue
			}
		}
		builder.AddError(fmt.Errorf("kingbase: unused SQL bind argument %d", i+1))
		return
	}
}

func addSQLNamedFields(named map[string]interface{}, value reflect.Value, seen map[any]bool) {
	// An embedded pointer can lead back to its containing struct. Do not
	// recurse indefinitely while collecting names, even for positional args.
	if value.Kind() == reflect.Ptr && value.Elem().Kind() == reflect.Struct {
		ptr := value.Interface()
		if seen[ptr] {
			return
		}
		if seen == nil {
			seen = make(map[any]bool)
		}
		seen[ptr] = true
	}
	value = reflect.Indirect(value)
	if value.Kind() != reflect.Struct {
		return
	}
	typ := value.Type()
	for i := 0; i < value.NumField(); i++ {
		f := typ.Field(i)
		if f.PkgPath != "" {
			continue
		}
		if f.Anonymous {
			addSQLNamedFields(named, value.Field(i), seen)
		}
		named[f.Name] = value.Field(i).Interface()
	}
}

func addSQLValue(builder clause.Builder, value interface{}, inParentheses bool, parents []reflect.Value) {
	if sub, ok := value.(*gorm.DB); ok {
		if sub == nil || sub.Config == nil || sub.Statement == nil {
			builder.AddError(gorm.ErrInvalidDB)
			return
		}
		// GORM's AddVar copies SQL and Vars but not errors from a subquery.
		// Build lazy queries on a private DryRun session before embedding them.
		if sub.Error == nil && sub.Statement.SQL.Len() == 0 {
			sub = sub.Session(&gorm.Session{Initialized: true, DryRun: true, Logger: logger.Discard})
			sub = sub.Callback().Query().Execute(sub)
		}
		if sub.Error != nil {
			builder.AddError(sub.Error)
			return
		}
		sqlExpression{query: sub.Statement.SQL.String(), args: sub.Statement.Vars}.Build(builder)
		return
	}
	rv := reflect.ValueOf(value)
	if _, ok := value.(clause.Expression); ok {
		if rv.Kind() == reflect.Ptr && rv.IsNil() {
			builder.AddError(fmt.Errorf("%w: nil SQL expression %T", gorm.ErrInvalidValue, value))
			return
		}
		builder.AddVar(builder, value)
		return
	}
	if _, ok := value.(driver.Valuer); ok {
		builder.AddVar(builder, value)
		return
	}
	if _, ok := value.(gorm.Valuer); ok {
		builder.AddVar(builder, value)
		return
	}
	// Check nested expressions and subqueries in both IN (?) and IN ?.
	if (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) && rv.Type().Elem().Kind() != reflect.Uint8 {
		if rv.Len() == 0 {
			if inParentheses {
				builder.AddVar(builder, nil)
			} else {
				_, _ = builder.WriteString("(NULL)")
			}
			return
		}
		// A slice can contain itself through an interface. Only compare
		// ancestors so the same list may still appear in separate tuples.
		if rv.Kind() == reflect.Slice {
			for _, parent := range parents {
				if parent.Type() == rv.Type() && parent.Len() == rv.Len() && parent.Pointer() == rv.Pointer() {
					builder.AddError(fmt.Errorf("%w: cyclic SQL bind list", gorm.ErrInvalidValue))
					return
				}
			}
			parents = append(parents, rv)
		}
		if !inParentheses {
			_ = builder.WriteByte('(')
		}
		for i := 0; i < rv.Len(); i++ {
			if i > 0 {
				_ = builder.WriteByte(',')
			}
			addSQLValue(builder, rv.Index(i).Interface(), false, parents)
			if stmt, ok := builder.(*gorm.Statement); ok && stmt.Error != nil {
				return
			}
		}
		if !inParentheses {
			_ = builder.WriteByte(')')
		}
		return
	}
	builder.AddVar(builder, value)
}
