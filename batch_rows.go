package kingbase

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"reflect"

	"gorm.io/gorm"
)

// A public database/sql driver bridge exposes sequential query results as one
// *sql.Rows. It never accesses SDK internals. An owned transaction pins the
// physical connection and retains the atomic boundary of a simple SQL batch.
func queryBatchRows(ctx context.Context, pool gorm.ConnPool, parts []string, mode Mode) (*sql.Rows, error) {
	request, err := newBatchRows(ctx, pool, parts, mode)
	if err != nil {
		return nil, err
	}
	return exposeSQLRows(ctx, request)
}
func queryBatchRow(ctx context.Context, pool gorm.ConnPool, parts []string, mode Mode) *sql.Row {
	request, err := newBatchRows(ctx, pool, parts, mode)
	if err != nil {
		return sqlErrorRow(ctx, err)
	}
	return exposeSQLRow(ctx, request)
}

type batchOwner interface {
	Commit() error
	Rollback() error
}
type batchRows struct {
	ctx         context.Context
	pool        gorm.ConnPool
	owner       batchOwner
	mode        Mode
	parts       []string
	index       int
	rows        *sql.Rows
	columns     []string
	columnTypes []*sql.ColumnType
	finished    bool
	finishErr   error
}

func newBatchRows(ctx context.Context, pool gorm.ConnPool, parts []string, mode Mode) (*batchRows, error) {
	r := &batchRows{ctx: ctx, pool: pool, parts: parts, mode: mode}
	if _, existing := pool.(batchOwner); !existing {
		switch p := pool.(type) {
		case gorm.TxBeginner:
			tx, err := p.BeginTx(ctx, nil)
			if err != nil {
				return nil, err
			}
			r.pool = tx
			r.owner = tx
		case gorm.ConnPoolBeginner:
			tx, err := p.BeginTx(ctx, nil)
			if err != nil {
				return nil, err
			}
			owner, ok := tx.(batchOwner)
			if !ok {
				return nil, fmt.Errorf("%w: query batches require a transaction-capable connection", ErrSQLCompatibility)
			}
			r.pool = tx
			r.owner = owner
		default:
			return nil, fmt.Errorf("%w: query batches require a transaction-capable connection", ErrSQLCompatibility)
		}
	}
	if err := r.open(); err != nil {
		_ = r.finish(err)
		return nil, err
	}
	return r, nil
}
func (r *batchRows) open() error {
	p := &sqlExecutionPool{ConnPool: r.pool, mode: r.mode}
	rows, err := p.QueryContext(r.ctx, r.parts[r.index])
	if err != nil {
		return err
	}
	r.rows = rows
	r.columns, err = rows.Columns()
	if err != nil {
		_ = rows.Close()
		return err
	}
	r.columnTypes, err = rows.ColumnTypes()
	if err != nil {
		_ = rows.Close()
	}
	return err
}
func (r *batchRows) Columns() []string { return r.columns }
func (r *batchRows) Next(dest []driver.Value) error {
	if r.finished {
		return io.EOF
	}
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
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
func (r *batchRows) HasNextResultSet() bool { return !r.finished && r.index+1 < len(r.parts) }
func (r *batchRows) NextResultSet() error {
	if !r.HasNextResultSet() {
		return io.EOF
	}
	if err := r.drainCurrent(); err != nil {
		_ = r.finish(err)
		return err
	}
	r.index++
	if err := r.open(); err != nil {
		_ = r.finish(err)
		return err
	}
	return nil
}
func (r *batchRows) drainCurrent() error {
	if r.rows == nil {
		return nil
	}
	for r.rows.Next() {
	}
	err := r.rows.Err()
	return errors.Join(err, r.rows.Close())
}
func (r *batchRows) finish(err error) error {
	if r.finished {
		return r.finishErr
	}
	r.finished = true
	if r.owner != nil {
		if err == nil {
			err = r.owner.Commit()
		} else {
			rollbackErr := r.owner.Rollback()
			if rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}
	r.finishErr = err
	return err
}
func (r *batchRows) Close() error {
	if r.finished {
		return r.finishErr
	}
	for {
		if err := r.drainCurrent(); err != nil {
			return r.finish(err)
		}
		if r.index+1 == len(r.parts) {
			return r.finish(nil)
		}
		r.index++
		if err := r.open(); err != nil {
			return r.finish(err)
		}
	}
}
func (r *batchRows) ColumnTypeDatabaseTypeName(i int) string {
	if i < len(r.columnTypes) {
		return r.columnTypes[i].DatabaseTypeName()
	}
	return ""
}
func (r *batchRows) ColumnTypeLength(i int) (int64, bool) {
	if i < len(r.columnTypes) {
		return r.columnTypes[i].Length()
	}
	return 0, false
}
func (r *batchRows) ColumnTypeNullable(i int) (bool, bool) {
	if i < len(r.columnTypes) {
		return r.columnTypes[i].Nullable()
	}
	return false, false
}
func (r *batchRows) ColumnTypePrecisionScale(i int) (int64, int64, bool) {
	if i < len(r.columnTypes) {
		return r.columnTypes[i].DecimalSize()
	}
	return 0, 0, false
}
func (r *batchRows) ColumnTypeScanType(i int) reflect.Type {
	if i < len(r.columnTypes) {
		return r.columnTypes[i].ScanType()
	}
	return reflect.TypeOf((*interface{})(nil)).Elem()
}

type batchConnector struct{ rows driver.Rows }

func (c batchConnector) Connect(context.Context) (driver.Conn, error) {
	return &batchConn{rows: c.rows}, nil
}
func (c batchConnector) Driver() driver.Driver { return c }
func (c batchConnector) Open(string) (driver.Conn, error) {
	return nil, errors.New("kingbase: batch connector must use OpenDB")
}

type batchConn struct{ rows driver.Rows }

func (c *batchConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("kingbase: batch bridge does not prepare SQL")
}
func (c *batchConn) Begin() (driver.Tx, error) {
	return nil, errors.New("kingbase: batch bridge owns no public transaction")
}
func (c *batchConn) Close() error { return c.rows.Close() }
func (c *batchConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return c.rows, nil
}
