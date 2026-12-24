// 本文件包含方言初始化、模拟驱动、SQL 构建和元信息查询测试。
package kingbase

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
	"kingbase.com/gokb"
)

const testDriverName = "gorm_kingbase_recording_driver"

var testQueries = struct {
	sync.Mutex
	items []string
}{}

// init 注册本文件使用的模拟 database/sql 驱动。
func init() {
	sql.Register(testDriverName, recordingDriver{})
}

type recordingDriver struct{}

// Open 创建该测试驱动使用的模拟连接。
func (recordingDriver) Open(name string) (driver.Conn, error) {
	return &recordingConn{mode: name}, nil
}

type recordingConn struct{ mode string }

// Prepare 提供模拟连接的预处理接口，验证预处理或拒绝路径。
func (*recordingConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare is not implemented by the test connection")
}

// Close 实现模拟资源关闭及生命周期检查。
func (*recordingConn) Close() error { return nil }

// Begin 提供模拟连接的事务入口。
func (*recordingConn) Begin() (driver.Tx, error) {
	return nil, errors.New("transactions are not implemented")
}

// Ping 提供模拟连接的存活检查结果。
func (*recordingConn) Ping(context.Context) error { return nil }

// QueryContext 提供或拦截测试查询结果，验证查询与错误路径。
func (conn *recordingConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	testQueries.Lock()
	testQueries.items = append(testQueries.items, query)
	testQueries.Unlock()

	lowerQuery := strings.ToLower(query)
	normalized, values := recordingArguments(query, args)
	if strings.Contains(strings.ToUpper(query), "SHOW DATABASE_MODE") {
		return &recordingRows{columns: []string{"database_mode"}, values: [][]driver.Value{{conn.mode}}}, nil
	}
	if strings.Contains(lowerQuery, "from information_schema.columns as c") {
		if err := recordingFilter(normalized, values, "c.table_schema", "c.table_name", 2); err != nil {
			return nil, err
		}
		// Reproduce V9R1C10's NULL EXTRA: the catalog identity fallback must
		// actually be present in the executed query to report auto-increment.
		autoMarker := ""
		if strings.Contains(normalized, "a.attidentity") {
			autoMarker = "auto_increment"
		}
		if normalizeMode(Mode(conn.mode)) == ModeOracle {
			autoMarker = "YES"
		}
		rows := &recordingRows{
			columns: []string{
				"column_name", "data_type", "character_maximum_length",
				"numeric_precision", "numeric_scale", "datetime_precision",
				"column_default", "is_nullable", "auto_marker", "comment",
			},
			values: [][]driver.Value{
				{"id", "bigint", nil, int64(64), int64(0), nil, nil, "NO", autoMarker, "identifier"},
				{"name", "character varying", int64(64), nil, nil, nil, "'guest'::character varying", "YES", "", "display name"},
				{"active", "boolean", nil, nil, nil, nil, nil, "YES", "", nil},
				{"amount", "numeric", nil, int64(12), int64(4), nil, nil, "YES", "", nil},
			},
		}
		if values[1] != "sql_models" || (values[0] != "public" && values[0] != "tenant") {
			rows.values = nil
		} else if values[0] == "tenant" {
			rows.values = rows.values[:2]
			rows.values[0][7], rows.values[0][8] = "YES", ""
			rows.values[1][2] = int64(128)
		}
		return rows, nil
	}
	if strings.Contains(lowerQuery, "from information_schema.table_constraints as tc") {
		if err := recordingFilter(normalized, values, "tc.constraint_schema", "tc.table_name", 2); err != nil {
			return nil, err
		}
		rows := &recordingRows{
			columns: []string{"column_name", "constraint_type", "column_count"},
			values: [][]driver.Value{
				{"id", "PRIMARY KEY", int64(1)},
				{"name", "UNIQUE", int64(1)},
				{"name", "UNIQUE", int64(2)},
				{"active", "UNIQUE", int64(2)},
			},
		}
		if values[1] != "sql_models" || values[0] != "public" {
			rows.values = nil
		}
		return rows, nil
	}
	if strings.Contains(normalized, "con.conname as unique_name from pg_catalog.pg_index as ind") {
		if err := recordingFilter(normalized, values, "ns.nspname", "tbl.relname", 3); err != nil {
			return nil, err
		}
		if !strings.Contains(normalized, "and idx.relname = ?") {
			return nil, fmt.Errorf("missing index name filter: %s", normalized)
		}
		quote := "`"
		if normalizeMode(Mode(conn.mode)) == ModeOracle {
			quote = `"`
		}
		rows := &recordingRows{columns: []string{"index_name", "unique_name"}}
		if (values[0] == "public" && values[1] == "ddl_models" && (values[2] == "idx_old" || values[2] == "idx_new")) ||
			(values[0] == "tenant.part"+quote+"x" && values[1] == "probe" && values[2] == "owner"+quote+"s.idx") {
			rows.values = [][]driver.Value{{values[2], nil}}
		}
		return rows, nil
	}
	if strings.Contains(lowerQuery, "from pg_catalog.pg_index as ind") {
		if err := recordingFilter(normalized, values, "ns.nspname", "tbl.relname", 2); err != nil {
			return nil, err
		}
		rows := &recordingRows{
			columns: []string{"table_name", "index_name", "is_unique", "is_primary", "column_name", "index_options"},
			values: [][]driver.Value{
				{"sql_models", "idx_sql_models_name_active", true, false, "name", "fillfactor=70"},
				{"sql_models", "idx_sql_models_name_active", true, false, "active", "fillfactor=70"},
				{"sql_models", "sql_models_name_key", true, false, "name", ""},
				{"sql_models", "sql_models_pkey", true, true, "id", nil},
			},
		}
		if values[1] != "sql_models" || (values[0] != "public" && values[0] != "tenant") {
			rows.values = nil
		} else if values[0] == "tenant" {
			rows.values = [][]driver.Value{{"sql_models", "tenant_name_idx", false, false, "name", nil}}
		}
		return rows, nil
	}
	if strings.Contains(lowerQuery, "select table_schema, table_name, table_type") {
		if err := recordingFilter(normalized, values, "table_schema", "table_name", 2); err != nil {
			return nil, err
		}
		rows := &recordingRows{
			columns: []string{"table_schema", "table_name", "table_type"},
			values:  [][]driver.Value{{"public", "sql_models", "BASE TABLE"}},
		}
		if values[1] == "sql_models" && (values[0] == "public" || values[0] == "tenant") {
			rows.values[0][0] = values[0]
		} else {
			rows.values = nil
		}
		return rows, nil
	}
	if strings.Contains(lowerQuery, "select table_name from information_schema.tables") {
		if err := recordingFilter(normalized, values, "table_schema", "table_type", 2); err != nil {
			return nil, err
		}
		rows := &recordingRows{
			columns: []string{"table_name"},
			values:  [][]driver.Value{{"sql_models"}},
		}
		if values[0] != "public" || values[1] != "BASE TABLE" {
			rows.values = nil
		}
		return rows, nil
	}
	if normalized == "select current_database()" {
		return &recordingRows{columns: []string{"current_database"}, values: [][]driver.Value{{"test"}}}, nil
	}
	if strings.Contains(lowerQuery, "current_schema()") && !strings.Contains(lowerQuery, "from") {
		return &recordingRows{columns: []string{"current_schema"}, values: [][]driver.Value{{"public"}}}, nil
	}
	if strings.Contains(lowerQuery, "from information_schema.table_constraints") && strings.Contains(lowerQuery, "constraint_type = 'unique'") {
		if err := recordingFilter(normalized, values, "constraint_schema", "table_name", 3); err != nil {
			return nil, err
		}
		// The DryRun index probe uses a regular index unless a test explicitly
		// creates a constraint-backed one.
		return &recordingRows{columns: []string{"count"}, values: [][]driver.Value{{int64(0)}}}, nil
	}
	if strings.Contains(lowerQuery, "count(*)") {
		schemaColumn, tableColumn := "table_schema", "table_name"
		switch {
		case strings.Contains(lowerQuery, "from information_schema.table_constraints"):
			schemaColumn = "constraint_schema"
		case strings.Contains(lowerQuery, "from pg_catalog.pg_indexes"):
			schemaColumn, tableColumn = "schemaname", "tablename"
		}
		if err := recordingFilter(normalized, values, schemaColumn, tableColumn, len(values)); err != nil {
			return nil, err
		}
		count := int64(0)
		if len(values) >= 2 && (values[0] == "public" || values[0] == "tenant") {
			switch {
			case strings.Contains(lowerQuery, "from information_schema.tables"):
				// ddl_models is the existing-table fixture used by the Oracle
				// DryRun DropTable path; no CREATE is executed in DryRun.
				if (len(values) == 2 || (len(values) == 3 && values[2] == "BASE TABLE")) && (values[1] == "sql_models" || (values[0] == "public" && values[1] == "ddl_models")) {
					count = 1
				}
			case strings.Contains(lowerQuery, "from information_schema.columns"):
				if values[1] == "sql_models" && len(values) == 3 && (values[2] == "id" || values[2] == "name" || (values[0] == "public" && (values[2] == "active" || values[2] == "amount"))) {
					count = 1
				}
			case strings.Contains(lowerQuery, "from information_schema.table_constraints"):
				if values[0] == "public" && values[1] == "sql_models" && len(values) == 3 && (values[2] == "sql_models_pkey" || values[2] == "sql_models_name_key") {
					count = 1
				}
			case strings.Contains(lowerQuery, "from pg_catalog.pg_indexes"):
				if values[1] == "sql_models" && len(values) == 3 && ((values[0] == "public" && (values[2] == "idx_sql_models_name_active" || values[2] == "sql_models_name_key" || values[2] == "sql_models_pkey")) || (values[0] == "tenant" && values[2] == "tenant_name_idx")) {
					count = 1
				}
			}
		}
		return &recordingRows{columns: []string{"count"}, values: [][]driver.Value{{count}}}, nil
	}
	return nil, fmt.Errorf("unexpected recording query: %s", query)
}

var recordingBindNumber = regexp.MustCompile(`(?::p?\d+|\$\d+)`)

// recordingArguments 提取模拟查询参数及其顺序。
func recordingArguments(query string, args []driver.NamedValue) (string, []string) {
	normalized := strings.Join(strings.Fields(strings.ToLower(query)), " ")
	normalized = recordingBindNumber.ReplaceAllString(normalized, "?")
	values := make([]string, len(args))
	for i, arg := range args {
		values[i] = fmt.Sprint(arg.Value)
	}
	if strings.Contains(normalized, "current_schema()") && strings.Contains(normalized, " from ") {
		normalized = strings.ReplaceAll(normalized, "current_schema()", "?")
		values = append([]string{"public"}, values...)
	}
	return normalized, values
}

// recordingFilter 检查元信息查询的 schema、表名和参数条件。
func recordingFilter(query string, args []string, schemaColumn, tableColumn string, count int) error {
	want := "where " + schemaColumn + " = ? and " + tableColumn + " = ?"
	if !strings.Contains(query, want) || strings.Contains(query, " or ") || len(args) != count || count < 2 {
		return fmt.Errorf("recording metadata requires %q and %d arguments; got %q %v", want, count, query, args)
	}
	return nil
}

type recordingRows struct {
	columns []string
	values  [][]driver.Value
	index   int
}

// Columns 返回模拟结果集的列名称。
func (rows *recordingRows) Columns() []string { return rows.columns }

// Close 实现模拟资源关闭及生命周期检查。
func (*recordingRows) Close() error { return nil }

// Next 填充模拟结果集的下一行或返回结束标记。
func (rows *recordingRows) Next(dest []driver.Value) error {
	if rows.index >= len(rows.values) {
		return io.EOF
	}
	copy(dest, rows.values[rows.index])
	rows.index++
	return nil
}

type nopPool struct{}

// PrepareContext 提供模拟连接池的预处理接口。
func (nopPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("not implemented")
}

// ExecContext 记录或拦截写入 SQL，验证执行及错误路径。
func (nopPool) ExecContext(context.Context, string, ...interface{}) (sql.Result, error) {
	return nil, errors.New("not implemented")
}

// QueryContext 提供或拦截测试查询结果，验证查询与错误路径。
func (nopPool) QueryContext(context.Context, string, ...interface{}) (*sql.Rows, error) {
	return nil, errors.New("not implemented")
}

// QueryRowContext 提供模拟连接池的单行查询接口。
func (nopPool) QueryRowContext(context.Context, string, ...interface{}) *sql.Row { return &sql.Row{} }

type sqlModel struct {
	ID        uint `gorm:"primaryKey"`
	Name      string
	Active    bool
	CreatedAt time.Time
}

// openDryRun 创建指定模式的 DryRun 数据库与方言实例。
func openDryRun(t *testing.T, mode Mode) (*gorm.DB, *Dialector) {
	t.Helper()
	dialector := New(Config{Conn: nopPool{}, Mode: mode}).(*Dialector)
	db, err := gorm.Open(dialector, &gorm.Config{
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
		DryRun:                 true,
	})
	if err != nil {
		t.Fatalf("open dry-run DB: %v", err)
	}
	return db, dialector
}

// TestAutoModeDetection 自动识别数据库兼容模式并保存探测结果。
func TestAutoModeDetection(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			sqlDB, err := sql.Open(testDriverName, string(mode))
			if err != nil {
				t.Fatal(err)
			}
			defer sqlDB.Close()

			dialector := New(Config{Conn: sqlDB, Mode: ModeAuto}).(*Dialector)
			_, err = gorm.Open(dialector, &gorm.Config{DisableAutomaticPing: true})
			if err != nil {
				t.Fatalf("initialize auto mode: %v", err)
			}
			if got := dialector.DatabaseMode(); got != mode {
				t.Fatalf("detected mode = %q, want %q", got, mode)
			}
		})
	}
}

// TestAutoModeRejectsUnsupportedMode 拒绝数据库返回的不支持的兼容模式。
func TestAutoModeRejectsUnsupportedMode(t *testing.T) {
	sqlDB, err := sql.Open(testDriverName, "sqlserver")
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	_, err = gorm.Open(New(Config{Conn: sqlDB, Mode: ModeAuto}), &gorm.Config{DisableAutomaticPing: true})
	if err == nil || !strings.Contains(err.Error(), "unsupported database_mode") {
		t.Fatalf("expected unsupported-mode error, got %v", err)
	}
}

// TestModeSpecificSQL 检查两种模式的占位符、分页和保存点 SQL。
func TestModeSpecificSQL(t *testing.T) {
	tests := []struct {
		mode       Mode
		createPart []string
		queryPart  []string
	}{
		{
			mode:       ModeMySQL,
			createPart: []string{"INSERT INTO `sql_models`", "VALUES (?,?,?)", "RETURNING `id`"},
			queryPart:  []string{"FROM `sql_models`", "name = ?", "LIMIT ?"},
		},
		{
			mode:       ModeOracle,
			createPart: []string{`INSERT INTO "sql_models"`, "VALUES (:p1,:p2,:p3)", `RETURNING "id"`},
			queryPart:  []string{`FROM "sql_models"`, "name = :p1", "FETCH NEXT 1 ROW ONLY"},
		},
	}

	for _, tt := range tests {
		t.Run(string(tt.mode), func(t *testing.T) {
			db, _ := openDryRun(t, tt.mode)
			created := db.Create(&sqlModel{Name: "alice", Active: true})
			if created.Error != nil {
				t.Fatalf("build create SQL: %v", created.Error)
			}
			assertContainsAll(t, created.Statement.SQL.String(), tt.createPart...)

			queried := db.Where("name = ?", "alice").First(&sqlModel{})
			if queried.Error != nil {
				t.Fatalf("build query SQL: %v", queried.Error)
			}
			assertContainsAll(t, queried.Statement.SQL.String(), tt.queryPart...)
		})
	}
}

// TestDataTypeCompatibility 检查字段属性生成的模式相关数据库类型。
func TestDataTypeCompatibility(t *testing.T) {
	type typeModel struct {
		ID      uint `gorm:"primaryKey"`
		Tiny    int8
		Small   int16
		Regular int32
		Big     int64
		Flag    bool
		Amount  float64 `gorm:"precision:12;scale:4"`
		Code    string  `gorm:"size:64"`
		Notes   string
		Payload []byte
		At      time.Time `gorm:"precision:3"`
	}

	tests := []struct {
		mode Mode
		want map[string]string
	}{
		{ModeMySQL, map[string]string{
			"ID": "bigint AUTO_INCREMENT", "Tiny": "tinyint", "Small": "smallint",
			"Regular": "integer", "Big": "bigint", "Flag": "boolean",
			"Amount": "decimal(12,4)", "Code": "varchar(64)", "Notes": "longtext",
			"Payload": "longblob", "At": "datetime(3)",
		}},
		{ModeOracle, map[string]string{
			"ID": "bigint GENERATED BY DEFAULT AS IDENTITY", "Tiny": "tinyint", "Small": "smallint",
			"Regular": "integer", "Big": "bigint", "Flag": "boolean",
			"Amount": "NUMBER(12,4)", "Code": "VARCHAR2(64)", "Notes": "VARCHAR2(4000)",
			"Payload": "BLOB", "At": "TIMESTAMP(3) WITH TIME ZONE",
		}},
	}

	for _, tt := range tests {
		t.Run(string(tt.mode), func(t *testing.T) {
			_, dialector := openDryRun(t, tt.mode)
			parsed, err := schema.Parse(&typeModel{}, &sync.Map{}, schema.NamingStrategy{})
			if err != nil {
				t.Fatal(err)
			}
			for fieldName, want := range tt.want {
				field := parsed.LookUpField(fieldName)
				if got := dialector.DataTypeOf(field); got != want {
					t.Errorf("%s type = %q, want %q", fieldName, got, want)
				}
			}
		})
	}
}

// TestMigratorUsesCurrentSchemaAndModeMetadata 检查当前 schema 和模式对应的元信息查询。
func TestMigratorUsesCurrentSchemaAndModeMetadata(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		t.Run(string(mode), func(t *testing.T) {
			testQueries.Lock()
			testQueries.items = nil
			testQueries.Unlock()

			sqlDB, err := sql.Open(testDriverName, string(mode))
			if err != nil {
				t.Fatal(err)
			}
			defer sqlDB.Close()
			dialector := New(Config{Conn: sqlDB, Mode: mode})
			db, err := gorm.Open(dialector, &gorm.Config{DisableAutomaticPing: true})
			if err != nil {
				t.Fatal(err)
			}
			if !db.Migrator().HasTable(&sqlModel{}) {
				t.Fatal("recording metadata query should report table exists")
			}

			testQueries.Lock()
			queries := strings.Join(testQueries.items, "\n")
			testQueries.Unlock()
			assertContainsAll(t, queries, "information_schema.tables", "CURRENT_SCHEMA()")
			if !strings.Contains(queries, "$1") {
				t.Fatalf("metadata execution should use native $N binding: %s", queries)
			}
			dry := db.Session(&gorm.Session{DryRun: true}).Where("id = ?", 42).Find(&sqlModel{})
			if mode == ModeMySQL && !strings.Contains(dry.Statement.SQL.String(), "?") {
				t.Fatalf("MySQL statement template should keep question marks: %s", dry.Statement.SQL.String())
			}
			if mode == ModeOracle && !strings.Contains(dry.Statement.SQL.String(), ":p1") {
				t.Fatalf("Oracle statement template should keep named binds: %s", dry.Statement.SQL.String())
			}
		})
	}
}

// TestModeSpecificIndexAndColumnMetadata 检查索引及列元信息的模式差异。
func TestModeSpecificIndexAndColumnMetadata(t *testing.T) {
	for _, tt := range []struct {
		mode            Mode
		wantIndexView   string
		wantIdentityCol string
	}{
		{ModeMySQL, "pg_catalog.pg_indexes", "c.extra"},
		{ModeOracle, "pg_catalog.pg_indexes", "c.is_identity"},
	} {
		t.Run(string(tt.mode), func(t *testing.T) {
			testQueries.Lock()
			testQueries.items = nil
			testQueries.Unlock()

			sqlDB, err := sql.Open(testDriverName, string(tt.mode))
			if err != nil {
				t.Fatal(err)
			}
			defer sqlDB.Close()
			db, err := gorm.Open(New(Config{Conn: sqlDB, Mode: tt.mode}), &gorm.Config{DisableAutomaticPing: true})
			if err != nil {
				t.Fatal(err)
			}
			if !db.Migrator().HasIndex(&sqlModel{}, "idx_sql_models_name_active") {
				t.Fatal("recording metadata query should report the fixture index")
			}
			if db.Migrator().HasIndex(&sqlModel{}, "idx_sql_models_name") {
				t.Fatal("recording metadata query reported a nonexistent index")
			}
			if _, err := db.Migrator().ColumnTypes(&sqlModel{}); err != nil {
				t.Fatalf("query column metadata: %v", err)
			}

			testQueries.Lock()
			queries := strings.Join(testQueries.items, "\n")
			testQueries.Unlock()
			assertContainsAll(t, queries, tt.wantIndexView, tt.wantIdentityCol)
		})
	}
}

// TestColumnTypeMetadataNeverFallsThroughToNilSQLColumnType 检查缺省列元信息不会触发空指针。
func TestColumnTypeMetadataNeverFallsThroughToNilSQLColumnType(t *testing.T) {
	// Synthetic unknown length/precision reproduces the metadata shape that
	// previously panicked. Actual bigint precision need not be unknown.
	column := &migrator.ColumnType{
		NameValue:     sql.NullString{String: "big", Valid: true},
		DataTypeValue: sql.NullString{String: "bigint", Valid: true},
	}
	completeColumnTypeMetadata(column, "bigint")

	if length, ok := column.Length(); ok || length != 0 {
		t.Errorf("inapplicable Length() = (%d, %t), want (0, false)", length, ok)
	}
	if precision, scale, ok := column.DecimalSize(); ok || precision != 0 || scale != 0 {
		t.Errorf("unknown DecimalSize() = (%d, %d, %t), want (0, 0, false)", precision, scale, ok)
	}
	if got := column.ScanType(); got != reflect.TypeOf(int64(0)) {
		t.Fatalf("ScanType() = %v, want int64", got)
	}
}

// TestDSNRejectsLegacyLastInsertIDOption 拒绝与 RETURNING 回填冲突的 DSN 配置。
func TestDSNRejectsLegacyLastInsertIDOption(t *testing.T) {
	_, err := gorm.Open(New(Config{
		Conn: nopPool{}, Mode: ModeMySQL,
		DSN: "host=localhost get_last_insert_id=yes",
	}), &gorm.Config{DisableAutomaticPing: true})
	if err == nil || !strings.Contains(err.Error(), "remove get_last_insert_id=yes") {
		t.Fatalf("expected legacy LastInsertId option error, got %v", err)
	}
}

// TestErrorTranslation 检查数据库错误到 GORM 错误的转换。
func TestErrorTranslation(t *testing.T) {
	dialector := &Dialector{}
	translated := dialector.Translate(&gokb.Error{Code: gokb.ErrorCode("23505")})
	if !errors.Is(translated, gorm.ErrDuplicatedKey) {
		t.Fatalf("translated error = %v, want ErrDuplicatedKey", translated)
	}
	original := errors.New("plain error")
	if got := dialector.Translate(original); got != original {
		t.Fatalf("unknown error should be returned unchanged, got %v", got)
	}
}

// TestQuoteAndExplain 检查标识符引用和日志 SQL 参数展示。
func TestQuoteAndExplain(t *testing.T) {
	for _, tt := range []struct {
		mode   Mode
		quoted string
		sql    string
	}{
		{ModeMySQL, "`public`.`user``events`", "SELECT 'alice'"},
		{ModeOracle, `"public"."user""events"`, "SELECT 'alice'"},
	} {
		_, dialector := openDryRun(t, tt.mode)
		var writer strings.Builder
		dialector.QuoteTo(&writer, "public.user"+map[Mode]string{ModeMySQL: "`", ModeOracle: `"`}[tt.mode]+"events")
		if got := writer.String(); got != tt.quoted {
			t.Errorf("%s quote = %q, want %q", tt.mode, got, tt.quoted)
		}
		placeholder := "?"
		if tt.mode == ModeOracle {
			placeholder = ":p1"
		}
		if got := dialector.Explain("SELECT "+placeholder, "alice"); got != tt.sql {
			t.Errorf("%s explain = %q, want %q", tt.mode, got, tt.sql)
		}
	}
}

// TestMySQLOnConflict 检查 MySQL 冲突更新语句。
func TestMySQLOnConflict(t *testing.T) {
	db, _ := openDryRun(t, ModeMySQL)
	result := db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&sqlModel{ID: 1, Name: "alice"})
	if result.Error != nil {
		t.Fatal(result.Error)
	}
	assertContainsAll(t, result.Statement.SQL.String(), "ON CONFLICT (`id`) DO UPDATE SET", "`name`=`excluded`.`name`")
}

// assertContainsAll 检查目标字符串包含所有预期片段。
func assertContainsAll(t *testing.T, value string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(value, part) {
			t.Errorf("%q does not contain %q", value, part)
		}
	}
}
