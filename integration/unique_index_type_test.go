package integration_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"kingbase.com/gokb"
)

// Query the stored type independently of the dialect's type and alias rules.
func checkIndexedString(t *testing.T, db *gorm.DB, ns, table, column, want string) {
	t.Helper()
	var got string
	err := db.Raw(`SELECT pg_catalog.format_type(a.atttypid,a.atttypmod)
FROM pg_catalog.pg_attribute a
JOIN pg_catalog.pg_class c ON c.oid=a.attrelid
JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
WHERE n.nspname=? AND c.relname=? AND a.attname=? AND a.attnum>0 AND NOT a.attisdropped`,
		ns, table, column).Row().Scan(&got)
	t.Logf("%s.%s=%s", table, column, got)
	if err != nil || got != want {
		t.Errorf("want %s, got %s, err=%v", want, got, err)
	}
}

func TestUniqueIndexStringType(t *testing.T) {
	type account struct {
		Email  string `gorm:"uniqueIndex"`
		Phone  string `gorm:"index:,unique"`
		Alias  string `gorm:"uniqueIndex:ux_alias"`
		Code   string `gorm:"uniqueIndex:ux_pair,priority:2"`
		Tenant string `gorm:"uniqueIndex:ux_pair,priority:1"`
		Sized  string `gorm:"size:256;uniqueIndex:ux_sized"`
		Typed  string `gorm:"type:varchar(320);uniqueIndex:ux_typed"`
		Plain  string
	}
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		ns := supplementalCommittedSchema(t, db)
		table := ns + ".accounts"
		varchar := func(size int) string {
			if mode.mode == kingbase.ModeOracle {
				return fmt.Sprintf("character varying(%d char)", size)
			}
			return fmt.Sprintf("character varying(%d)", size)
		}
		indexed, plain := varchar(191), "longtext"
		if mode.mode == kingbase.ModeOracle {
			indexed, plain = varchar(4000), varchar(4000)
		}
		migrate := func(t *testing.T, table string, model any, dry bool) []string {
			t.Helper()
			return commentDDL(t, db, dry, func(tx *gorm.DB) error {
				return tx.Table(table).AutoMigrate(model)
			})
		}
		migrate(t, table, &account{}, false)
		for _, tc := range []struct{ name, want string }{
			{"email", indexed}, {"phone", indexed}, {"alias", indexed}, {"code", indexed},
			{"tenant", indexed}, {"sized", varchar(256)}, {"typed", varchar(320)}, {"plain", plain},
		} {
			t.Run("column/"+tc.name, func(t *testing.T) {
				checkIndexedString(t, db, ns, "accounts", tc.name, tc.want)
			})
		}
		t.Run("indexes", func(t *testing.T) {
			indexes, err := db.Table(table).Migrator().GetIndexes(&account{})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string][]string{
				"idx_accounts_email": {"email"}, "idx_accounts_phone": {"phone"}, "ux_alias": {"alias"},
				"ux_pair": {"tenant", "code"}, "ux_sized": {"sized"}, "ux_typed": {"typed"},
			}
			for _, idx := range indexes {
				unique, known := idx.Unique()
				t.Logf("%s unique=%t columns=%v", idx.Name(), unique, idx.Columns())
				if !known || !unique || !slices.Equal(idx.Columns(), want[idx.Name()]) {
					t.Errorf("unexpected index %s", idx.Name())
				}
				delete(want, idx.Name())
			}
			if len(want) != 0 {
				t.Fatalf("missing indexes: %v", want)
			}
		})
		t.Run("unique-writes", func(t *testing.T) {
			first := account{Email: strings.Repeat("金", 191), Phone: "p", Alias: "a", Tenant: "T", Code: "C",
				Sized: strings.Repeat("s", 256), Typed: strings.Repeat("t", 320)}
			if err := db.Table(table).Create(&first).Error; err != nil {
				t.Fatal(err)
			}
			var stored account
			if err := db.Table(table).Take(&stored).Error; err != nil || stored != first {
				t.Fatalf("indexed values did not round-trip: %v", err)
			}
			t.Logf("stored lengths: email=%d sized=%d typed=%d", len([]rune(stored.Email)), len(stored.Sized), len(stored.Typed))
			// Either part of the composite key can repeat independently.
			for _, row := range []map[string]any{{"tenant": "T", "code": "D"}, {"tenant": "U", "code": "C"}} {
				if err := db.Table(table).Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			for _, row := range []map[string]any{
				{"email": first.Email}, {"phone": first.Phone}, {"alias": first.Alias},
				{"tenant": first.Tenant, "code": first.Code}, {"sized": first.Sized}, {"typed": first.Typed},
			} {
				var server *gokb.Error
				err := db.Table(table).Create(row).Error
				if !errors.As(err, &server) || string(server.Code) != "23505" {
					t.Fatalf("expected unique violation, got %v", err)
				}
				t.Logf("duplicate SQLSTATE=%s", server.Code)
			}
			var count int64
			if err := db.Table(table).Count(&count).Error; err != nil || count != 3 {
				t.Fatalf("stored=%d err=%v", count, err)
			}
			t.Logf("committed rows=%d", count)
		})
		t.Run("repeat", func(t *testing.T) {
			if ddl := migrate(t, table, &account{}, false); len(ddl) != 0 {
				t.Fatal("unexpected DDL on repeat migration")
			}
		})
		t.Run("add-column", func(t *testing.T) {
			type addition struct {
				Email string `gorm:"uniqueIndex:ux_add_email"`
			}
			name := ns + ".addition"
			if err := db.Exec("CREATE TABLE ? (id integer)", clause.Table{Name: name}).Error; err != nil {
				t.Fatal(err)
			}
			migrate(t, name, &addition{}, false)
			checkIndexedString(t, db, ns, "addition", "email", indexed)
			if !db.Table(name).Migrator().HasIndex(&addition{}, "ux_add_email") {
				t.Fatal("missing index on new column")
			}
		})
		if mode.mode != kingbase.ModeMySQL {
			return
		}
		// Simulate an older release with a longtext column and data longer
		// than the new default. Only an explicit size should narrow it.
		t.Run("legacy", func(t *testing.T) {
			type oldAccount struct {
				Email string `gorm:"uniqueIndex:ux_old_email;not null"`
			}
			type updated struct {
				Email string `gorm:"uniqueIndex:ux_old_email;comment:邮箱"`
			}
			type sized struct {
				Email string `gorm:"uniqueIndex:ux_old_email;size:256;comment:邮箱"`
			}
			name := ns + ".old_accounts"
			if err := db.Exec("CREATE TABLE ? (email longtext NOT NULL)", clause.Table{Name: name}).Error; err != nil {
				t.Fatal(err)
			}
			value := strings.Repeat("金", 192)
			if err := db.Table(name).Create(&oldAccount{Email: value}).Error; err != nil {
				t.Fatal(err)
			}
			stmt := &gorm.Statement{DB: db}
			if err := stmt.ParseWithSpecialTableName(&oldAccount{}, "old_accounts"); err != nil {
				t.Fatal(err)
			}
			field := stmt.Schema.LookUpField("Email")
			original := db.Dialector.DataTypeOf(field)
			for _, dry := range []bool{true, false} {
				ddl := migrate(t, name, &oldAccount{}, dry)
				if len(ddl) != 1 || !strings.HasPrefix(ddl[0], "CREATE UNIQUE INDEX") {
					t.Errorf("expected only the missing index, got %v", ddl)
				}
			}
			if ddl := migrate(t, name, &oldAccount{}, false); len(ddl) != 0 {
				t.Fatal("existing longtext and unique index should be unchanged")
			}
			checkIndexedString(t, db, ns, "old_accounts", "email", "longtext")
			if got := db.Dialector.DataTypeOf(field); got != original {
				t.Errorf("legacy migration changed model mapping from %q to %q", original, got)
			}
			migrate(t, name, &updated{}, false)
			checkIndexedString(t, db, ns, "old_accounts", "email", "longtext")
			cols, err := db.Table(name).Migrator().ColumnTypes(&updated{})
			if err != nil || len(cols) != 1 {
				t.Fatalf("column metadata: %v %v", cols, err)
			}
			nullable, known := cols[0].Nullable()
			comment, _ := cols[0].Comment()
			if !known || !nullable || comment != "邮箱" {
				t.Fatalf("nullable=%v comment=%q", nullable, comment)
			}
			var stored string
			if err := db.Table(name).Select("email").Row().Scan(&stored); err != nil || stored != value {
				t.Fatalf("stored email changed: characters=%d, want 192, err=%v", len([]rune(stored)), err)
			}
			t.Logf("legacy characters=%d nullable=%v comment=%q", len([]rune(stored)), nullable, comment)
			migrate(t, name, &sized{}, false)
			checkIndexedString(t, db, ns, "old_accounts", "email", varchar(256))
			if err := db.Table(name).Select("email").Row().Scan(&stored); err != nil || stored != value {
				t.Fatalf("explicit size changed data: %v", err)
			}
		})
	})
}
