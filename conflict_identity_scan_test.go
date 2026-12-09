// 本文件包含冲突写入生成主键的扫描目标测试。
package kingbase

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const returningScanTestDriver = "kingbase_returning_scan_test"

type returningScanDriver struct{}
type returningScanConn struct{ recordingConn }

// init 注册本文件使用的模拟 database/sql 驱动。
func init() { sql.Register(returningScanTestDriver, returningScanDriver{}) }

// Open 创建该测试驱动使用的模拟连接。
func (returningScanDriver) Open(string) (driver.Conn, error) {
	return &returningScanConn{}, nil
}

// QueryContext 提供或拦截测试查询结果，验证查询与错误路径。
func (*returningScanConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return &recordingRows{columns: []string{"id"}, values: [][]driver.Value{{int64(17)}}}, nil
}

type returningScanTarget struct {
	ID int64 `gorm:"primaryKey;autoIncrement:false"`
}

type returningScanKey string

// Call scan directly so its own checks are tested independently of Create's
// validation and the upstream value converter.
func TestConflictIdentityScanDestinations(t *testing.T) {
	pool, err := sql.Open(returningScanTestDriver, "")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, tc := range []struct {
		name    string
		input   interface{}
		wantErr bool
	}{
		{"nil-pointer", []*returningScanTarget{nil}, true},
		{"integer-map-key", []map[int]interface{}{{}}, true},
		{"incompatible-map-value", []map[string]string{{}}, true},
		{"different-struct", []struct{ Other string }{{}}, true},
		{"unsettable-array", [1]returningScanTarget{{}}, true},
		{"unsettable-nil-map", [1]map[string]interface{}{nil}, true},
		{"invalid-input", nil, true},
		{"non-collection", returningScanTarget{}, true},
		{"struct-slice", []returningScanTarget{{}}, false},
		{"pointer-slice", []*returningScanTarget{{}}, false},
		{"pointer-array", [1]*returningScanTarget{{}}, false},
		{"string-map", []map[string]interface{}{{}}, false},
		{"nil-map", []map[string]interface{}{nil}, false},
		{"named-string-map-key", []map[returningScanKey]interface{}{{}}, false},
		{"compatible-map-value", []map[string]int64{{}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(New(Config{Conn: pool, Mode: ModeMySQL}), &gorm.Config{DisableAutomaticPing: true})
			if err != nil {
				t.Fatal(err)
			}
			db = db.Session(&gorm.Session{NewDB: true, Initialized: true})
			if err := db.Statement.Parse(&returningScanTarget{}); err != nil {
				t.Fatal(err)
			}
			rows, err := pool.QueryContext(context.Background(), "return one identity")
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			input := reflect.ValueOf(tc.input)
			plan := &conflictIdentityPlan{input: input, columns: 1, single: true, returning: clause.Returning{Columns: []clause.Column{{Name: "id"}}}}
			var panicked interface{}
			func() {
				defer func() { panicked = recover() }()
				plan.scan(&countedReturningRows{Rows: rows}, db)
			}()
			if panicked != nil {
				t.Fatalf("scan panicked instead of returning an error: %v", panicked)
			}
			if tc.wantErr {
				if !errors.Is(db.Error, ErrReturningMapping) {
					t.Fatalf("invalid destination error=%v, want ErrReturningMapping", db.Error)
				}
			} else {
				if db.Error != nil {
					t.Fatal(db.Error)
				}
				target := reflect.Indirect(input.Index(0))
				var id interface{}
				if target.Kind() == reflect.Map {
					id = target.MapIndex(reflect.ValueOf("id").Convert(target.Type().Key())).Interface()
				} else {
					id = target.FieldByName("ID").Interface()
				}
				if id != int64(17) {
					t.Fatalf("wrong returned identity: %v", id)
				}
			}
		})
	}
}
