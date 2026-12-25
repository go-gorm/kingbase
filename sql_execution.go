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

// ErrSQLCompatibility reports an empty template or SQL whose executable
// comment/hint or quoting cannot be normalized without changing its meaning.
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
	return db.Callback().Row().After("gorm:row").Register("kingbase:row_error", rowBuildError)
}

// RowQuery skips QueryRowContext on an earlier error or an error from
// BuildQuerySQL. Row has no error return, so provide a scannable error row.
// Rows/Scan already return db.Error and DryRun never produces a real row.
func rowBuildError(db *gorm.DB) {
	if db.DryRun || db.Error == nil {
		return
	}
	if rows, _ := db.Get("rows"); rows == false {
		db.Statement.Dest = sqlErrorRow(context.WithoutCancel(db.Statement.Context), db.Error)
	}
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
		db.Statement.ConnPool = pool
		defer func() { db.Statement.ConnPool = original }()
		execute(db)
	}
}

type sqlExecutionPool struct {
	gorm.ConnPool
	mode Mode
}

func (p *sqlExecutionPool) GetDBConn() (*sql.DB, error) {
	return (&gorm.DB{Config: &gorm.Config{ConnPool: p.ConnPool}}).DB()
}

// gokb counts @ even in a prepared statement with no arguments. Choose
// the direct path before execution, keeping the caller's connection or
// transaction. CALL result streams still require a prepared statement.
func (p *sqlExecutionPool) transport(query string, args []interface{}, prepareCall bool) (gorm.ConnPool, string, []interface{}, error) {
	q, values, err := executionSQL(query, args, p.mode)
	if err != nil {
		return nil, "", nil, err
	}
	pool := p.ConnPool
	if len(values) == 0 && !prepareCall && p.mode == ModeMySQL && isPreparedSQLPool(pool) && strings.Contains(q, "@") {
		for _, t := range sqlTokens(q, ModeMySQL) {
			if t.kind == sqlMySQLVariable {
				pool = directSQLPool(pool)
				break
			}
		}
	}
	if len(values) == 0 && (isPreparedSQLPool(pool) || prepareCall) {
		q, err = sdkSafeSQL(q, p.mode)
	}
	return pool, q, values, err
}

func (p *sqlExecutionPool) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	pool, q, v, err := p.transport(query, args, false)
	if err != nil {
		return nil, err
	}
	if len(v) == 0 || sqlFirstWord(query, p.mode) != "CALL" {
		return pool.ExecContext(ctx, q, v...)
	}
	v, publish := stageProcedureOutputs(v)
	result, err := pool.ExecContext(ctx, q, v...)
	if err == nil && publish != nil {
		publish()
	}
	return result, err
}

// gokb marks a statement as sent before KES accepts the parse. Reusing it
// after a syntax error would report a missing statement instead. Select the
// original connection or transaction on a per-query copy, never retry SQL.
func (p *sqlExecutionPool) queryPlan(query string, args []interface{}) (*sqlExecutionPool, []string) {
	if len(args) != 0 {
		return p, nil
	}
	if !isPreparedSQLPool(p.ConnPool) {
		return p, sqlQueryBatch(query, p.mode)
	}
	parts, direct := classifySQLBatch(query, p.mode)
	if direct {
		return &sqlExecutionPool{ConnPool: directSQLPool(p.ConnPool), mode: p.mode}, nil
	}
	return p, parts
}

func directSQLPool(pool gorm.ConnPool) gorm.ConnPool {
	switch prepared := pool.(type) {
	case *gorm.PreparedStmtTX:
		return prepared.Tx
	case *gorm.PreparedStmtDB:
		return prepared.ConnPool
	default:
		return pool
	}
}

func (p *sqlExecutionPool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	p, parts := p.queryPlan(query, args)
	if len(parts) > 1 {
		return queryBatchRows(ctx, p.ConnPool, parts, p.mode)
	}
	isCall := sqlFirstWord(query, p.mode) == "CALL"
	pool, q, v, err := p.transport(query, args, isCall)
	if err != nil {
		return nil, err
	}
	if isCall {
		stream, err := callSQLStream(ctx, pool, q, v)
		if err != nil {
			return nil, err
		}
		return exposeSQLRows(ctx, stream)
	}
	return pool.QueryContext(ctx, q, v...)
}
func (p *sqlExecutionPool) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	p, parts := p.queryPlan(query, args)
	if len(parts) > 1 {
		return queryBatchRow(ctx, p.ConnPool, parts, p.mode)
	}
	isCall := sqlFirstWord(query, p.mode) == "CALL"
	pool, q, v, err := p.transport(query, args, isCall)
	if err != nil {
		return sqlErrorRow(ctx, err)
	}
	if isCall {
		stream, err := callSQLStream(ctx, pool, q, v)
		if err != nil {
			return sqlErrorRow(ctx, err)
		}
		return exposeSQLRow(ctx, stream)
	}
	return pool.QueryRowContext(ctx, q, v...)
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
	} else if len(args) > 0 || strings.Contains(query, ":") {
		var binds []sqlToken
		binds, args, err = mysqlSQLBindings(query, args)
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

// Execution and Explain use exactly the same marker positions and values.
// Only execution applies gokb transport restrictions to the remaining SQL.
func mysqlSQLBindings(query string, args []interface{}) ([]sqlToken, []interface{}, error) {
	named := map[string]interface{}{}
	for _, v := range args {
		if n, ok := v.(sql.NamedArg); ok && n.Name != "" {
			named[n.Name] = n.Value
		}
	}
	tokens := sqlTokens(query, ModeMySQL)
	binds := tokens[:0]
	for _, t := range tokens {
		if t.isBind(named) {
			binds = append(binds, t)
		}
	}
	used := make([]bool, len(args))
	next := 0
	values := make([]interface{}, len(binds))
	for i, b := range binds {
		if b.name != "" {
			v, ok := named[b.name]
			if !ok {
				return nil, nil, fmt.Errorf("kingbase: missing MySQL bind %q", b.name)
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
			return nil, nil, fmt.Errorf("kingbase: missing MySQL bind argument")
		}
		v := args[index]
		if n, ok := v.(sql.NamedArg); ok {
			if n.Name != "" {
				return nil, nil, fmt.Errorf("kingbase: invalid positional MySQL bind")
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
			return nil, nil, fmt.Errorf("kingbase: unused MySQL bind argument %d", i+1)
		}
	}
	return binds, values, nil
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
		case sqlMySQLVariable:
			return "", fmt.Errorf("%w: gokb would interpret a MySQL variable as a parameter; use a separate unbound statement on the same connection", ErrSQLCompatibility)
		case sqlComment:
			if sqlDirectiveComment(raw) {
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
