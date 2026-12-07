package kingbase

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"reflect"

	"gorm.io/gorm"
)

// All CALL rows need the boundary handling below, including cached statements.
// A one-shot statement belongs to the stream and stays open until its rows
// close. GORM owns and reuses statements in an already prepared pool.
func callSQLStream(ctx context.Context, pool gorm.ConnPool, query string, args []interface{}) (*resultStream, error) {
	args, publish := stageProcedureOutputs(args)
	stream := &resultStream{}
	var err error
	if isPreparedSQLPool(pool) {
		stream.rows, err = pool.QueryContext(ctx, query, args...)
	} else {
		stream.stmt, err = pool.PrepareContext(ctx, query)
		if err != nil {
			return nil, err
		}
		stream.rows, err = stream.stmt.QueryContext(ctx, args...)
		if err != nil {
			return nil, errors.Join(err, stream.stmt.Close())
		}
	}
	if err != nil {
		return nil, err
	}
	if err := stream.describe(); err != nil {
		return nil, errors.Join(err, stream.Close())
	}
	stream.publishOutputs = publish
	return stream, nil
}
func exposeSQLRows(ctx context.Context, rows driver.Rows) (*sql.Rows, error) {
	db := sql.OpenDB(batchConnector{rows})
	result, err := db.QueryContext(ctx, "")
	_ = db.Close()
	if err != nil {
		_ = rows.Close()
	}
	return result, err
}
func exposeSQLRow(ctx context.Context, rows driver.Rows) *sql.Row {
	db := sql.OpenDB(batchConnector{rows})
	result := db.QueryRowContext(ctx, "")
	_ = db.Close()
	if result.Err() != nil {
		_ = rows.Close()
	}
	return result
}

type resultStream struct {
	rows           *sql.Rows
	stmt           *sql.Stmt
	columns        []string
	types          []*sql.ColumnType
	publishOutputs func()
	closed         bool
	pending        bool
	exhausted      bool
	closeErr       error
}

func (r *resultStream) describe() error {
	var err error
	r.columns, err = r.rows.Columns()
	if err != nil {
		return err
	}
	r.types, err = r.rows.ColumnTypes()
	return err
}
func (r *resultStream) Columns() []string { return r.columns }
func (r *resultStream) Next(dest []driver.Value) error {
	if r.closed || r.pending || r.exhausted {
		return io.EOF
	}
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		// Prefetch only the boundary, retaining this set's cached metadata.
		// This lets database/sql auto-close the final set at EOF.
		r.pending = r.rows.NextResultSet()
		if !r.pending {
			r.exhausted = true
			if err := r.rows.Err(); err != nil {
				return err
			}
		}
		return io.EOF
	}
	values := make([]interface{}, len(dest))
	targets := make([]interface{}, len(dest))
	for i := range values {
		targets[i] = &values[i]
	}
	if err := r.rows.Scan(targets...); err != nil {
		return err
	}
	for i := range dest {
		dest[i] = values[i]
	}
	return nil
}
func (r *resultStream) HasNextResultSet() bool { return !r.closed && !r.exhausted }
func (r *resultStream) NextResultSet() error {
	if r.closed || r.exhausted {
		return io.EOF
	}
	if !r.pending {
		for r.rows.Next() {
		}
		if err := r.rows.Err(); err != nil {
			return err
		}
		if !r.rows.NextResultSet() {
			r.exhausted = true
			if err := r.rows.Err(); err != nil {
				return err
			}
			return io.EOF
		}
	}
	r.pending = false
	return r.describe()
}
func (r *resultStream) Close() error {
	if r.closed {
		return r.closeErr
	}
	r.closed = true
	r.closeErr = r.rows.Close()
	if r.closeErr == nil && r.rows.Err() == nil && r.publishOutputs != nil {
		r.publishOutputs()
	}
	if r.stmt != nil {
		r.closeErr = errors.Join(r.closeErr, r.stmt.Close())
	}
	return r.closeErr
}
func (r *resultStream) ColumnTypeDatabaseTypeName(i int) string { return r.types[i].DatabaseTypeName() }
func (r *resultStream) ColumnTypeLength(i int) (int64, bool)    { return r.types[i].Length() }
func (r *resultStream) ColumnTypeNullable(i int) (bool, bool)   { return r.types[i].Nullable() }
func (r *resultStream) ColumnTypePrecisionScale(i int) (int64, int64, bool) {
	return r.types[i].DecimalSize()
}
func (r *resultStream) ColumnTypeScanType(i int) reflect.Type { return r.types[i].ScanType() }
