// Command pl-calls demonstrates the two common PL calls in requirements 6.2.4.
// Each case creates a private schema in a transaction, then rolls it back.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"runtime/debug"
	"time"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type resultRow struct {
	Number int
	Text   string
}

type resultSet struct {
	Columns []string
	Rows    []resultRow
}

func outExample(tx *gorm.DB, mode, procedure string) error {
	ddl := "CREATE PROCEDURE " + procedure +
		"(p IN integer, n OUT integer, s OUT varchar) " +
		"AS BEGIN n := p + 7; s := '金仓OUT'; END;"
	if mode == "mysql" {
		ddl = "CREATE PROCEDURE " + procedure +
			"(IN p integer, OUT n integer, OUT s varchar(64)) " +
			"BEGIN SET n = p + 7; SET s = '金仓OUT'; END;"
	}
	if err := tx.Exec(ddl).Error; err != nil {
		return err
	}
	var number int32 = -1
	message := "unchanged"
	call := "CALL " + procedure + "(?, ?, ?)"
	args := []interface{}{35, sql.Out{Dest: &number}, sql.Out{Dest: &message}}
	if mode == "oracle" {
		call = "CALL " + procedure + "(:input, :out_number, :out_message)"
		// Names determine the binding; argument order can differ from SQL.
		args = []interface{}{
			sql.Named("out_message", sql.Out{Dest: &message}),
			sql.Named("input", 35),
			sql.Named("out_number", sql.Out{Dest: &number}),
		}
	}
	err := tx.Exec(call, args...).Error
	if err != nil {
		return err
	}
	if number != 42 || message != "金仓OUT" {
		return fmt.Errorf("OUT mismatch: number=%d text=%q", number, message)
	}
	fmt.Printf("input=35 out_number=%d out_text=%s\n", number, message)
	fmt.Println("out_value_check=PASS")
	return nil
}

func multipleExample(tx *gorm.DB, mode, procedure string) error {
	ddl := "CREATE PROCEDURE " + procedure + "() BEGIN " +
		"SELECT 11 AS id, 'first' AS label; " +
		"SELECT 21 AS code, 'second' AS info; END;"
	if mode == "oracle" {
		ddl = "CREATE PROCEDURE " + procedure + "() AS " +
			"c1 refcursor; c2 refcursor; BEGIN " +
			"OPEN c1 FOR SELECT 11 AS id, 'first' AS label; " +
			"DBMS_SQL.RETURN_RESULT(c1); " +
			"OPEN c2 FOR SELECT 21 AS code, 'second' AS info; " +
			"DBMS_SQL.RETURN_RESULT(c2); END;"
	}
	if err := tx.Exec(ddl).Error; err != nil {
		return err
	}
	return readResultSets(tx, procedure)
}

func readResultSets(tx *gorm.DB, procedure string) (err error) {
	rows, err := tx.Raw("CALL " + procedure + "()").Rows()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var got []resultSet
	for {
		columns, readErr := rows.Columns()
		if readErr != nil {
			return readErr
		}
		current := resultSet{Columns: columns}
		for rows.Next() {
			var value resultRow
			if err := rows.Scan(&value.Number, &value.Text); err != nil {
				return err
			}
			current.Rows = append(current.Rows, value)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		got = append(got, current)
		if !rows.NextResultSet() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	want := []resultSet{
		{Columns: []string{"id", "label"}, Rows: []resultRow{{11, "first"}}},
		{Columns: []string{"code", "info"}, Rows: []resultRow{{21, "second"}}},
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("result sets mismatch: got=%+v want=%+v", got, want)
	}
	for i, set := range got {
		fmt.Printf("result_set[%d]: columns=%v rows=%d\n", i+1, set.Columns, len(set.Rows))
		for _, row := range set.Rows {
			fmt.Printf("  row=(%d, %s)\n", row.Number, row.Text)
		}
	}
	fmt.Printf("result_set_count=%d result_check=PASS\n", len(got))
	return nil
}

func main() {
	name := flag.String("case", "", "out or multi")
	mode := flag.String("mode", "", "mysql or oracle")
	flag.Parse()
	if (*name != "out" && *name != "multi") || (*mode != "mysql" && *mode != "oracle") {
		fmt.Fprintln(os.Stderr, "ERROR: use -case out|multi -mode mysql|oracle")
		os.Exit(2)
	}
	if err := run(*name, *mode); err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(1)
	}
	fmt.Println("PASS")
}

func run(name, mode string) error {
	dsn := os.Getenv("KINGBASE_DSN")
	if dsn == "" {
		return errors.New("KINGBASE_DSN is required; configure the target test instance first")
	}
	db, err := gorm.Open(kingbase.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	pool.SetMaxOpenConns(3)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db = db.WithContext(ctx)
	if err := verifyEnvironment(db, name, mode); err != nil {
		return err
	}
	return withProcedure(db, func(tx *gorm.DB, procedure string) error {
		var err error
		if name == "out" {
			err = outExample(tx, mode, procedure)
		} else {
			err = multipleExample(tx, mode, procedure)
		}
		if err != nil {
			return err
		}
		var value int
		if err := tx.Raw("SELECT 99").Row().Scan(&value); err != nil {
			return err
		}
		if value != 99 {
			return fmt.Errorf("connection reuse query=%d, want 99", value)
		}
		fmt.Println("same_transaction_query=99 connection_reuse=PASS")
		return nil
	})
}

func verifyEnvironment(db *gorm.DB, name, mode string) error {
	actual := string(db.Dialector.(*kingbase.Dialector).DatabaseMode())
	var version, database string
	var port int
	if err := db.Raw("SELECT version(), CURRENT_DATABASE(), inet_server_port()").
		Row().Scan(&version, &database, &port); err != nil {
		return err
	}
	if actual != mode {
		return fmt.Errorf("unexpected environment: mode=%s version=%s port=%d database=%s", actual, version, port, database)
	}
	var gormVersion, sdkSource string
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dependency := range info.Deps {
			if dependency.Path == "gorm.io/gorm" {
				gormVersion = dependency.Version
			}
			if dependency.Path == "kingbase.com/gokb" {
				sdkSource = dependency.Version
				if dependency.Replace != nil {
					sdkSource = "local vendor SDK"
				}
			}
		}
	}
	if gormVersion != "v1.31.2" || sdkSource == "" {
		return errors.New("build does not use GORM v1.31.2 and a gokb SDK")
	}
	fmt.Printf("case=%s expected_mode=%s detected_mode=%s\n", name, mode, actual)
	fmt.Printf("server=%s port=%d database=%s\n", version, port, database)
	fmt.Printf("go=%s gorm=%s gokb_source=%s\n", runtime.Version(), gormVersion, sdkSource)
	return nil
}

func withProcedure(db *gorm.DB, body func(*gorm.DB, string) error) (err error) {
	tx := db.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	namespace := fmt.Sprintf("gorm_doc_pl_%d", time.Now().UnixNano())
	defer func() {
		rollbackErr := tx.Rollback().Error
		fresh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var remaining int
		cleanupErr := db.WithContext(fresh).Raw(
			"SELECT count(*) FROM pg_catalog.pg_namespace WHERE nspname=?", namespace,
		).Row().Scan(&remaining)
		if cleanupErr == nil && remaining != 0 {
			cleanupErr = fmt.Errorf("fixture schema remains: count=%d", remaining)
		}
		if rollbackErr == nil && cleanupErr == nil {
			fmt.Println("fixture_cleanup_count=0")
		}
		err = errors.Join(err, rollbackErr, cleanupErr)
	}()
	if err := tx.Exec("CREATE SCHEMA ?", clause.Column{Name: namespace}).Error; err != nil {
		return err
	}
	stmt := &gorm.Statement{DB: tx}
	stmt.WriteQuoted(clause.Table{Name: namespace + ".p"})
	return body(tx, stmt.SQL.String())
}
