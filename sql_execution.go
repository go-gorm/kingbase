package kingbase

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// ErrSQLCompatibility reports SQL whose executable comment/hint or quoting
// cannot be normalized without changing its meaning on the selected mode.
var ErrSQLCompatibility = errors.New("kingbase: SQL cannot be forwarded safely to gokb")

func registerSQLExecutors(db *gorm.DB, mode Mode) error {
	registrations := []struct {
		name    string
		get     func(string) func(*gorm.DB)
		replace func(string, func(*gorm.DB)) error
	}{
		{"gorm:create", db.Callback().Create().Get, db.Callback().Create().Replace},
		{"gorm:query", db.Callback().Query().Get, db.Callback().Query().Replace},
		{"gorm:update", db.Callback().Update().Get, db.Callback().Update().Replace},
		{"gorm:delete", db.Callback().Delete().Get, db.Callback().Delete().Replace},
		{"gorm:row", db.Callback().Row().Get, db.Callback().Row().Replace},
		{"gorm:raw", db.Callback().Raw().Get, db.Callback().Raw().Replace},
	}
	for _, r := range registrations {
		if err := r.replace(r.name, sqlExecutor(mode, r.get(r.name))); err != nil {
			return err
		}
	}
	return nil
}
func sqlExecutor(mode Mode, execute func(*gorm.DB)) func(*gorm.DB) {
	return func(db *gorm.DB) {
		if db.DryRun || db.Error != nil {
			execute(db)
			return
		}
		original := db.Statement.ConnPool
		if _, ok := original.(*sqlExecutionPool); ok {
			execute(db)
			return
		}
		pool := &sqlExecutionPool{ConnPool: original, mode: mode}
		if err, ok := db.Statement.Settings.LoadAndDelete(sqlBuildErrorKey); ok {
			pool.bindErr, _ = err.(error)
		}
		db.Statement.ConnPool = pool
		defer func() { db.Statement.ConnPool = original }()
		execute(db)
	}
}

type sqlExecutionPool struct {
	gorm.ConnPool
	mode    Mode
	bindErr error
}

func (p *sqlExecutionPool) GetDBConn() (*sql.DB, error) {
	return (&gorm.DB{Config: &gorm.Config{ConnPool: p.ConnPool}}).DB()
}
func (p *sqlExecutionPool) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	if p.bindErr != nil {
		return nil, p.bindErr
	}
	q, v, err := executionSQL(query, args, p.mode)
	if err != nil {
		return nil, err
	}
	if isPreparedSQLPool(p.ConnPool) {
		q, err = sdkSafeSQL(q, p.mode)
		if err != nil {
			return nil, err
		}
	}
	if len(v) == 0 || sqlFirstWord(query, p.mode) != "CALL" {
		return p.ConnPool.ExecContext(ctx, q, v...)
	}
	v, publish := stageProcedureOutputs(v)
	result, err := p.ConnPool.ExecContext(ctx, q, v...)
	if err == nil && publish != nil {
		publish()
	}
	return result, err
}
func (p *sqlExecutionPool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	if p.bindErr != nil {
		return nil, p.bindErr
	}
	if len(args) == 0 {
		if parts := sqlQueryBatch(query, p.mode); len(parts) > 1 {
			return queryBatchRows(ctx, p.ConnPool, parts, p.mode)
		}
	}
	q, v, err := executionSQL(query, args, p.mode)
	if err != nil {
		return nil, err
	}
	isCall := sqlFirstWord(query, p.mode) == "CALL"
	if isPreparedSQLPool(p.ConnPool) || isCall {
		q, err = sdkSafeSQL(q, p.mode)
		if err != nil {
			return nil, err
		}
	}
	if isCall {
		stream, err := callSQLStream(ctx, p.ConnPool, q, v)
		if err != nil {
			return nil, err
		}
		return exposeSQLRows(ctx, stream)
	}
	return p.ConnPool.QueryContext(ctx, q, v...)
}
func (p *sqlExecutionPool) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	if p.bindErr != nil {
		return sqlErrorRow(ctx, p.bindErr)
	}
	if len(args) == 0 {
		if parts := sqlQueryBatch(query, p.mode); len(parts) > 1 {
			return queryBatchRow(ctx, p.ConnPool, parts, p.mode)
		}
	}
	q, v, err := executionSQL(query, args, p.mode)
	if err != nil {
		return sqlErrorRow(ctx, err)
	}
	isCall := sqlFirstWord(query, p.mode) == "CALL"
	if isPreparedSQLPool(p.ConnPool) || isCall {
		q, err = sdkSafeSQL(q, p.mode)
		if err != nil {
			return sqlErrorRow(ctx, err)
		}
	}
	if isCall {
		stream, err := callSQLStream(ctx, p.ConnPool, q, v)
		if err != nil {
			return sqlErrorRow(ctx, err)
		}
		return exposeSQLRow(ctx, stream)
	}
	return p.ConnPool.QueryRowContext(ctx, q, v...)
}
func isPreparedSQLPool(pool gorm.ConnPool) bool {
	switch pool.(type) {
	case *gorm.PreparedStmtDB, *gorm.PreparedStmtTX:
		return true
	}
	return false
}

type sqlBindError struct{ err error }

func (e sqlBindError) Connect(context.Context) (driver.Conn, error) { return nil, e.err }
func (e sqlBindError) Driver() driver.Driver                        { return e }
func (e sqlBindError) Open(string) (driver.Conn, error)             { return nil, e.err }

func sqlErrorRow(ctx context.Context, err error) *sql.Row {
	db := sql.OpenDB(sqlBindError{err})
	row := db.QueryRowContext(ctx, "")
	_ = db.Close()
	return row
}

func executionSQL(query string, args []interface{}, mode Mode) (string, []interface{}, error) {
	var err error
	if mode == ModeOracle {
		query, args, err = oracleNamedQuery(query, args)
	} else if len(args) > 0 {
		var binds []oracleBind
		for _, t := range sqlTokens(query, mode) {
			if t.kind == sqlBind {
				binds = append(binds, oracleBind{start: t.start, end: t.end, name: t.name, ordinal: t.ordinal})
			}
		}
		args, err = mysqlSQLBindValues(binds, args)
		if err == nil {
			var out strings.Builder
			start := 0
			for i, b := range binds {
				out.WriteString(query[start:b.start])
				fmt.Fprintf(&out, "$%d", i+1)
				start = b.end
			}
			out.WriteString(query[start:])
			query = out.String()
		}
	}
	if err != nil {
		return "", nil, err
	}
	if len(args) == 0 {
		return query, args, nil
	}
	query, err = sdkSafeSQL(query, mode)
	return query, args, err
}
func mysqlSQLBindValues(binds []oracleBind, args []interface{}) ([]interface{}, error) {
	named := map[string]interface{}{}
	for _, v := range args {
		if n, ok := v.(sql.NamedArg); ok && n.Name != "" {
			named[n.Name] = n.Value
		}
	}
	used := make([]bool, len(args))
	next := 0
	values := make([]interface{}, len(binds))
	for i, b := range binds {
		if b.name != "" {
			v, ok := named[b.name]
			if !ok {
				return nil, fmt.Errorf("kingbase: missing MySQL bind %q", b.name)
			}
			values[i] = v
			continue
		}
		index := b.ordinal - 1
		if b.ordinal == 0 {
			for next < len(args) {
				if n, ok := args[next].(sql.NamedArg); !ok || n.Name == "" {
					break
				}
				next++
			}
			index = next
			next++
		}
		if index < 0 || index >= len(args) {
			return nil, fmt.Errorf("kingbase: missing MySQL bind argument")
		}
		v := args[index]
		if n, ok := v.(sql.NamedArg); ok {
			if n.Name != "" {
				return nil, fmt.Errorf("kingbase: invalid positional MySQL bind")
			}
			v = n.Value
		}
		values[i] = v
		used[index] = true
	}
	for i, v := range args {
		if n, ok := v.(sql.NamedArg); ok && n.Name != "" {
			continue
		}
		if !used[i] {
			return nil, fmt.Errorf("kingbase: unused MySQL bind argument %d", i+1)
		}
	}
	return values, nil
}

// Only the transport SQL is normalized. Statement.SQL/logs retain the original
// template. Ordinary comments become whitespace; hints and executable comments
// are preserved, and rejected if the SDK would reinterpret their contents.
func sdkSafeSQL(query string, mode Mode) (string, error) {
	var out strings.Builder
	start := 0
	tokens := sqlTokens(query, mode)
	for _, t := range tokens {
		if t.unclosed {
			return "", fmt.Errorf("%w: unclosed SQL quote or block comment", ErrSQLCompatibility)
		}
		replacement := ""
		change := false
		raw := query[t.start:t.end]
		switch t.kind {
		case sqlComment:
			hint := strings.HasPrefix(raw, "/*+") || strings.HasPrefix(raw, "/*!") || strings.HasPrefix(raw, "--+")
			if hint {
				if strings.ContainsAny(raw, "?:@$'") {
					return "", fmt.Errorf("%w: bind-like text in an executable comment or optimizer hint", ErrSQLCompatibility)
				}
			} else {
				var b strings.Builder
				for _, r := range raw {
					if r == '\n' || r == '\r' {
						b.WriteRune(r)
					} else {
						b.WriteByte(' ')
					}
				}
				replacement = b.String()
				change = true
			}
		case sqlQuotedIdentifier:
			if len(raw) < 2 || raw[len(raw)-1] != raw[0] {
				return "", fmt.Errorf("%w: unclosed quoted identifier", ErrSQLCompatibility)
			}
			if strings.ContainsAny(raw[1:len(raw)-1], "?:@$'") {
				if t.start >= 2 && strings.EqualFold(query[t.start-2:t.start], "U&") {
					return "", fmt.Errorf("%w: bind-like text in a Unicode identifier", ErrSQLCompatibility)
				}
				if mode == ModeMySQL && raw[0] == '"' && !knownIdentifierPosition(query, t) {
					return "", fmt.Errorf("%w: use backticks for MySQL identifiers or single quotes for text", ErrSQLCompatibility)
				}
				quote := string(raw[0])
				name := strings.ReplaceAll(raw[1:len(raw)-1], quote+quote, quote)
				replacement = unicodeSQLIdentifier(name)
				change = true
			}
		case sqlString:
			if raw[0] == 'e' || raw[0] == 'E' {
				// gokb tracks quote parity, but not backslash escapes. Replacing
				// only escaped quotes with SQL quote doubling preserves E values.
				var literal strings.Builder
				literal.WriteString(raw[:2])
				for i := 2; i < len(raw); i++ {
					if raw[i] == '\\' && i+1 < len(raw) {
						if raw[i+1] == '\'' {
							literal.WriteString("''")
						} else {
							literal.WriteString(raw[i : i+2])
						}
						i++
					} else {
						literal.WriteByte(raw[i])
					}
				}
				replacement = literal.String()
				change = true
			} else if raw[0] == '$' {
				end := strings.IndexByte(raw[1:], '$') + 2
				replacement = sqlLiteral(raw[end : len(raw)-end])
				change = true
			} else if raw[0] == 'q' || raw[0] == 'Q' {
				if len(raw) < 5 || raw[len(raw)-1] != '\'' {
					return "", fmt.Errorf("%w: unclosed q literal", ErrSQLCompatibility)
				}
				replacement = sqlLiteral(raw[3 : len(raw)-2])
				change = true
			}
		}
		if change {
			out.WriteString(query[start:t.start])
			out.WriteString(replacement)
			start = t.end
		}
	}
	out.WriteString(query[start:])
	return out.String(), nil
}
func unicodeSQLIdentifier(name string) string {
	var b strings.Builder
	b.WriteString(`U&"`)
	for _, r := range name {
		switch r {
		case ':', '?', '@', '$', '\'':
			fmt.Fprintf(&b, `\%04X`, r)
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`""`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
func sqlLiteral(value string) string {
	value = strings.ReplaceAll(value, "'", "''")
	if strings.Contains(value, `\`) {
		return "E'" + strings.ReplaceAll(value, `\`, `\\`) + "'"
	}
	return "'" + value + "'"
}
func knownIdentifierPosition(query string, t sqlToken) bool {
	withoutComments := func(part string) string {
		var out strings.Builder
		start := 0
		for _, token := range sqlTokens(part, ModeMySQL) {
			if token.kind == sqlComment {
				out.WriteString(part[start:token.start])
				out.WriteByte(' ')
				start = token.end
			}
		}
		out.WriteString(part[start:])
		return strings.TrimSpace(out.String())
	}
	before := withoutComments(query[:t.start])
	after := withoutComments(query[t.end:])
	if strings.HasSuffix(before, ".") || strings.HasPrefix(after, ".") {
		return true
	}
	words := strings.Fields(before)
	if len(words) == 0 {
		return false
	}
	switch strings.ToUpper(words[len(words)-1]) {
	case "AS", "FROM", "JOIN", "INTO", "UPDATE", "TABLE", "INDEX", "CONSTRAINT":
		return true
	}
	return false
}
