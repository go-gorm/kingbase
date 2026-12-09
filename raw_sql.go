package kingbase

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const sqlBuildErrorKey = "kingbase:sql_build_error"

// Raw builds raw SQL with lexical bind recognition. Use it for SQL templates
// containing literal/comment question marks: GORM's Raw parses its template
// before Dialector callbacks run and cannot be intercepted at execution time.
func Raw(db *gorm.DB, query string, args ...interface{}) *gorm.DB {
	tx := db.Raw("?", Expr(query, args...))
	// Row has no error return. Defer this expression's bind error to the
	// executor so Row().Scan receives a normal error-bearing *sql.Row.
	if db.Error == nil && tx.Error != nil && !tx.DryRun {
		tx.Statement.Settings.Store(sqlBuildErrorKey, tx.Error)
		tx.Statement.SQL.Reset()
		tx.Statement.SQL.WriteString(query)
		if tx.Statement.SQL.Len() == 0 {
			tx.Statement.SQL.WriteByte(' ')
		}
		tx.Statement.Vars = nil
		tx.Error = nil
	}
	return tx
}

// Exec is the lexical counterpart of gorm.DB.Exec. It executes once; a write
// whose outcome is uncertain is never retried through another execution path.
func Exec(db *gorm.DB, query string, args ...interface{}) *gorm.DB {
	return db.Exec("?", Expr(query, args...))
}

// Expr can also be used with Where or Clauses. Values and structured
// GORM expressions are still passed through Statement.AddVar.
func Expr(query string, args ...interface{}) clause.Expression { return sqlExpression{query, args} }

type sqlExpression struct {
	query string
	args  []interface{}
}

func (expr sqlExpression) Build(builder clause.Builder) {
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
			addSQLNamedFields(named, reflect.ValueOf(v))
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
		if token.kind != sqlBind {
			continue
		}
		var value interface{}
		index := -1
		if token.name != "" {
			var ok bool
			value, ok = named[token.name]
			if !ok {
				// MySQL session variables and GORM's unresolved @names remain SQL.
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
		addSQLValue(builder, value, strings.HasSuffix(before, "("))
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
func addSQLNamedFields(named map[string]interface{}, value reflect.Value) {
	if !value.IsValid() {
		return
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
			addSQLNamedFields(named, value.Field(i))
		}
		named[f.Name] = value.Field(i).Interface()
	}
}
func addSQLValue(builder clause.Builder, value interface{}, inParentheses bool) {
	if sub, ok := value.(*gorm.DB); ok && sub != nil && sub.Statement.SQL.Len() > 0 {
		sqlExpression{query: sub.Statement.SQL.String(), args: sub.Statement.Vars}.Build(builder)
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
	rv := reflect.ValueOf(value)
	if inParentheses && rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) && rv.Type().Elem().Kind() != reflect.Uint8 {
		if rv.Len() == 0 {
			builder.AddVar(builder, nil)
			return
		}
		for i := 0; i < rv.Len(); i++ {
			if i > 0 {
				_ = builder.WriteByte(',')
			}
			builder.AddVar(builder, rv.Index(i).Interface())
		}
		return
	}
	builder.AddVar(builder, value)
}
