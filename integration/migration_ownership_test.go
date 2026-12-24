// 对照目录 OID 和实际 DDL，验证迁移操作只影响目标 schema、表和列。
package integration_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func ownershipExec(t *testing.T, tx *gorm.DB, query string, args ...any) {
	t.Helper()
	if err := tx.Exec(query, args...).Error; err != nil {
		t.Fatal(err)
	}
}

func ownershipTrace(t *testing.T, tx *gorm.DB, action func(*gorm.DB) error) (error, []string) {
	t.Helper()
	var statements, ddl []string
	err := action(tx.Session(&gorm.Session{Logger: migrationTraceLogger{Interface: tx.Logger, statements: &statements}}))
	for _, s := range statements {
		upper := strings.ToUpper(strings.TrimSpace(s))
		if strings.HasPrefix(upper, "ALTER ") || strings.HasPrefix(upper, "DROP ") || strings.HasPrefix(upper, "LOCK ") {
			ddl = append(ddl, s)
		}
		if strings.Contains(upper, "PG_CATALOG.PG_CONSTRAINT AS CON") || strings.Contains(upper, "PG_CATALOG.PG_INDEX AS IND") || strings.Contains(upper, "FROM INFORMATION_SCHEMA.TABLE_CONSTRAINTS WHERE") {
			t.Logf("catalog: %s", strings.Join(strings.Fields(s), " "))
		}
	}
	t.Logf("DDL=%v err=%v", ddl, err)
	return err, ddl
}

type ownedConstraint struct {
	OID        int64 `gorm:"column:oid"`
	Name       string
	Definition string
}

func probeConstraints(t *testing.T, tx *gorm.DB, ns string) []ownedConstraint {
	t.Helper()
	var rows []ownedConstraint
	err := tx.Raw(`SELECT con.oid::bigint AS oid, con.conname AS name,
pg_catalog.pg_get_constraintdef(con.oid) AS definition
FROM pg_catalog.pg_constraint con
JOIN pg_catalog.pg_class tbl ON tbl.oid=con.conrelid
JOIN pg_catalog.pg_namespace ns ON ns.oid=tbl.relnamespace
WHERE ns.nspname=? AND tbl.relname='probe' AND con.contype <> 'p' ORDER BY con.conname`, ns).Scan(&rows).Error
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.OID <= 0 || row.Name == "" || row.Definition == "" {
			t.Fatalf("invalid constraint: %+v", row)
		}
	}
	return rows
}

func createOwnershipProbe(t *testing.T, tx *gorm.DB, ns, constraints string) {
	t.Helper()
	ownershipExec(t, tx, "CREATE TABLE ? (id bigint PRIMARY KEY, code varchar(64), region varchar(32), "+constraints+")", clause.Table{Name: ns + ".probe"})
}

func TestUniqueRemovalOwnership(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, tc := range []struct {
			name, definition string
			remote, remove   bool
		}{
			{"other-schema", "CONSTRAINT uni_probe_code UNIQUE(code)", true, true},
			{"correct-column", "CONSTRAINT uni_probe_code UNIQUE(code)", false, true},
			{"other-column", "CONSTRAINT uni_probe_code UNIQUE(region)", false, false},
			{"check", "CONSTRAINT uni_probe_code CHECK(code <> 'reserved')", false, false},
			{"composite", "CONSTRAINT uni_probe_code UNIQUE(code,region)", false, false},
			{"custom", "CONSTRAINT custom_code UNIQUE(code)", false, false},
			{"name-and-column-must-agree", "CONSTRAINT custom_code UNIQUE(code), CONSTRAINT uni_probe_code UNIQUE(region)", false, false},
			{"two-on-code", "CONSTRAINT aaa_code UNIQUE(code)", false, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				withIndexSchemas(t, db, func(tx *gorm.DB, a, b string) {
					target, neighbor := b, a
					if tc.remote {
						target, neighbor = a, b
					}
					createOwnershipProbe(t, tx, target, tc.definition)
					if tc.name == "two-on-code" {
						// One CREATE TABLE can coalesce identical UNIQUE definitions.
						ownershipExec(t, tx, "ALTER TABLE ? ADD CONSTRAINT uni_probe_code UNIQUE(code)", clause.Table{Name: target + ".probe"})
					}
					createOwnershipProbe(t, tx, neighbor, "CONSTRAINT uni_probe_code UNIQUE(code)")
					before, other := probeConstraints(t, tx, target), probeConstraints(t, tx, neighbor)
					if len(before) == 0 || len(other) != 1 || tc.name == "two-on-code" && len(before) != 2 {
						t.Fatalf("invalid fixtures: %v, %v", before, other)
					}
					want := make([]ownedConstraint, 0, len(before))
					for _, r := range before {
						if !tc.remove || r.Name != "uni_probe_code" {
							want = append(want, r)
						}
					}
					for attempt := 1; attempt <= 2; attempt++ {
						err, ddl := ownershipTrace(t, tx, func(q *gorm.DB) error {
							return q.Table(target + ".probe").AutoMigrate(&uniqueNamePlain{})
						})
						if err != nil {
							t.Fatal(err)
						}
						got, adjacent := probeConstraints(t, tx, target), probeConstraints(t, tx, neighbor)
						t.Logf("attempt=%d target=%s.probe before=%+v after=%+v neighbor=%s.probe before=%+v after=%+v", attempt, target, before, got, neighbor, other, adjacent)
						if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) || !reflect.DeepEqual(adjacent, other) {
							t.Fatalf("wrong constraint removed, want target=%+v neighbor=%+v", want, other)
						}
						drops := 0
						for _, s := range ddl {
							if strings.Contains(s, "DROP CONSTRAINT") {
								drops++
								if !strings.Contains(s, target) {
									t.Fatalf("unqualified deletion: %s", s)
								}
							}
						}
						if (tc.remove && attempt == 1 && drops != 1) || ((!tc.remove || attempt > 1) && drops != 0) {
							t.Fatalf("unexpected DROP count %d", drops)
						}
					}
				})
			})
		}
	})
}

type ownedIndex struct {
	OID        int64 `gorm:"column:oid"`
	OwnerTable string
	IndexName  string
}

func readOwnedIndexes(t *testing.T, tx *gorm.DB, ns string) []ownedIndex {
	t.Helper()
	var indexes []ownedIndex
	if err := tx.Raw(`SELECT idx.oid::bigint AS oid, tbl.relname AS owner_table, idx.relname AS index_name
FROM pg_catalog.pg_index ind
JOIN pg_catalog.pg_class tbl ON tbl.oid=ind.indrelid
JOIN pg_catalog.pg_namespace ns ON ns.oid=tbl.relnamespace
JOIN pg_catalog.pg_class idx ON idx.oid=ind.indexrelid
WHERE ns.nspname=? AND tbl.relname IN ('orders','customers') ORDER BY idx.oid`, ns).Scan(&indexes).Error; err != nil {
		t.Fatal(err)
	}
	return indexes
}

type ownershipOrder struct {
	Code string `gorm:"index:idx_code"`
}

func TestIndexOwnership(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, op := range []string{"drop", "rename"} {
			for _, tc := range []string{"wrong-table", "wrong-table-model", "other-schema-only", "valid-current", "valid-model-field", "valid-constraint", "constraint-on-other-table", "missing"} {
				t.Run(op+"/"+tc, func(t *testing.T) {
					withIndexSchemas(t, db, func(tx *gorm.DB, a, b string) {
						for _, ns := range []string{a, b} {
							ownershipExec(t, tx, "CREATE TABLE ? (code varchar(32))", clause.Table{Name: ns + ".orders"})
							ownershipExec(t, tx, "CREATE TABLE ? (code varchar(32))", clause.Table{Name: ns + ".customers"})
						}
						owner, table, name := a, a+".customers", "idx_code"
						var model any = table
						viaTable := false
						valid := false
						switch tc {
						case "wrong-table-model":
							viaTable = true
						case "other-schema-only":
							model = "orders"
							ownershipExec(t, tx, "SELECT set_config('search_path',?,true)", b+", "+a)
						case "valid-current", "valid-constraint":
							owner, model, valid = b, "orders", true
						case "valid-model-field":
							table, name, viaTable, valid = a+".orders", "Code", true, true
						case "missing":
							name = "missing_idx"
						}
						if tc == "constraint-on-other-table" || tc == "valid-constraint" {
							ownershipExec(t, tx, "ALTER TABLE ? ADD CONSTRAINT idx_code UNIQUE(code)", clause.Table{Name: owner + ".orders"})
						} else {
							ownershipExec(t, tx, "CREATE INDEX idx_code ON ? (code)", clause.Table{Name: owner + ".orders"})
						}
						before := readOwnedIndexes(t, tx, owner)
						if len(before) != 1 || before[0].OID <= 0 || before[0].OwnerTable != "orders" || before[0].IndexName != "idx_code" {
							t.Fatalf("invalid fixture: %v", before)
						}
						err, ddl := ownershipTrace(t, tx, func(q *gorm.DB) error {
							return q.Transaction(func(q *gorm.DB) error {
								if viaTable {
									q = q.Table(table)
									model = &ownershipOrder{}
								}
								if op == "drop" {
									return q.Migrator().DropIndex(model, name)
								}
								return q.Migrator().RenameIndex(model, name, "idx_new")
							})
						})
						if valid && err != nil {
							t.Fatal(err)
						}
						after := readOwnedIndexes(t, tx, owner)
						t.Logf("schema=%s before=%+v after=%+v", owner, before, after)
						if !valid {
							if err == nil || !reflect.DeepEqual(before, after) {
								t.Errorf("wrong owner or absent index was not safely rejected")
							}
							for _, s := range ddl {
								if !strings.HasPrefix(s, "LOCK ") {
									t.Errorf("unexpected DDL: %s", s)
								}
							}
						} else {
							if op == "drop" && len(after) != 0 || op == "rename" && (len(after) != 1 || after[0] != (ownedIndex{before[0].OID, "orders", "idx_new"})) {
								t.Fatalf("incorrect index change: %+v", after)
							}
							if len(ddl) == 0 || !strings.Contains(ddl[len(ddl)-1], owner) {
								t.Fatalf("unqualified index DDL: %v", ddl)
							}
						}
					})
				})
			}
		}
	})
}

func TestConstraintTableOwnership(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		t.Run("same-name", func(t *testing.T) {
			withIndexSchemas(t, db, func(tx *gorm.DB, a, b string) {
				for _, ns := range []string{a, b} {
					createOwnershipProbe(t, tx, ns, "CONSTRAINT keep_positive CHECK(id > 0)")
				}
				before := probeConstraints(t, tx, b)
				err, _ := ownershipTrace(t, tx, func(q *gorm.DB) error {
					return q.Table(a+".probe").Migrator().DropConstraint(&uniqueNamePlain{}, "keep_positive")
				})
				if err != nil {
					t.Fatal(err)
				}
				target, neighbor := probeConstraints(t, tx, a), probeConstraints(t, tx, b)
				t.Logf("target=%+v neighbor=%+v", target, neighbor)
				if len(target) != 0 || len(before) != 1 || !reflect.DeepEqual(neighbor, before) {
					t.Fatal("DropConstraint ignored explicit table schema")
				}
			})
		})
		t.Run("reference-unique", func(t *testing.T) {
			withIndexSchemas(t, db, func(tx *gorm.DB, a, b string) {
				for _, ns := range []string{a, b} {
					ownershipExec(t, tx, "CREATE TABLE ? (code varchar(32), parent_code varchar(32))", clause.Table{Name: ns + ".parents"})
					ownershipExec(t, tx, "CREATE UNIQUE INDEX uq_owned_code ON ? (code)", clause.Table{Name: ns + ".parents"})
					ownershipExec(t, tx, "CREATE TABLE ? (parent_code varchar(32))", clause.Table{Name: ns + ".ownership_dependents"})
				}
				err, _ := ownershipTrace(t, tx, func(q *gorm.DB) error {
					return q.Table(a+".parents").Migrator().CreateConstraint(&ownershipSource{}, "Children")
				})
				if err != nil {
					t.Fatal(err)
				}
				// Read both ends of the FK independently of GORM's table resolution.
				type link struct{ OwnerSchema, OwnerTable, RefSchema, RefTable string }
				var links []link
				if err := tx.Raw(`SELECT ns.nspname AS owner_schema, tbl.relname AS owner_table, refns.nspname AS ref_schema, ref.relname AS ref_table
FROM pg_catalog.pg_constraint con
JOIN pg_catalog.pg_class tbl ON tbl.oid=con.conrelid
JOIN pg_catalog.pg_namespace ns ON ns.oid=tbl.relnamespace
JOIN pg_catalog.pg_class ref ON ref.oid=con.confrelid
JOIN pg_catalog.pg_namespace refns ON refns.oid=ref.relnamespace
WHERE ns.nspname IN (?, ?) AND con.conname='fk_owned_source'`, a, b).Scan(&links).Error; err != nil {
					t.Fatal(err)
				}
				onA := tx.Migrator().HasConstraint(a+".parents", "uq_owned_code")
				onB := tx.Migrator().HasConstraint(b+".parents", "uq_owned_code")
				t.Logf("parent UNIQUE a=%t b=%t foreign keys=%v", onA, onB, links)
				if !onA || onB || len(links) != 1 || links[0] != (link{b, "ownership_dependents", a, "parents"}) {
					t.Fatal("incorrect FK or UNIQUE owner")
				}
			})
		})
		t.Run("has-many", func(t *testing.T) {
			withIndexSchemas(t, db, func(tx *gorm.DB, a, b string) {
				ownershipExec(t, tx, "CREATE TABLE ? (id bigint PRIMARY KEY)", clause.Table{Name: a + ".parents"})
				for _, ns := range []string{a, b} {
					ownershipExec(t, tx, "CREATE TABLE ? (parent_id bigint, CONSTRAINT fk_owned_parent FOREIGN KEY(parent_id) REFERENCES ?(id))", clause.Table{Name: ns + ".ownership_children"}, clause.Table{Name: a + ".parents"})
				}
				// GORM assigns Children to the unqualified child table. Its
				// current schema is b, even though the parent specifies a.
				m := tx.Table(a + ".parents").Migrator()
				if !m.HasConstraint(&ownershipParent{}, "Children") {
					t.Fatal("missing has-many constraint")
				}
				err, ddl := ownershipTrace(t, tx, func(q *gorm.DB) error {
					return q.Table(a+".parents").Migrator().DropConstraint(&ownershipParent{}, "Children")
				})
				if err != nil || len(ddl) != 1 || !strings.Contains(ddl[0], b) || m.HasConstraint(&ownershipParent{}, "Children") ||
					!tx.Migrator().HasConstraint(a+".ownership_children", "fk_owned_parent") || tx.Migrator().HasConstraint(b+".ownership_children", "fk_owned_parent") {
					t.Fatalf("wrong associated table: %v %v", ddl, err)
				}
			})
		})
	})
}

func TestOwnershipMetadataErrors(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		for _, op := range []string{"unique", "drop", "rename"} {
			t.Run(op, func(t *testing.T) {
				withIndexSchemas(t, db, func(tx *gorm.DB, a, _ string) {
					createOwnershipProbe(t, tx, a, "CONSTRAINT uni_probe_code UNIQUE(code)")
					table := a + ".probe"
					ownershipExec(t, tx, "CREATE INDEX idx_region ON ? (region)", clause.Table{Name: table})
					injected := errors.New("ownership lookup failed")
					pool := &metadataFaultPool{ConnPool: tx.Statement.ConnPool, match: "from pg_catalog.pg_index as ind", fault: injected}
					if op == "unique" {
						pool.match = "from pg_catalog.pg_constraint as con"
					}
					faulted := tx.Session(&gorm.Session{Context: context.Background()})
					faulted.Statement.ConnPool = struct {
						*metadataFaultPool
						gorm.TxCommitter
					}{pool, tx.Statement.ConnPool.(gorm.TxCommitter)}
					var err error
					switch op {
					case "unique":
						err = faulted.Table(table).AutoMigrate(&uniqueNamePlain{})
					case "drop":
						err = faulted.Migrator().DropIndex(table, "idx_region")
					case "rename":
						err = faulted.Migrator().RenameIndex(table, "idx_region", "idx_new")
					}
					t.Logf("error=%v triggered=%t DDL_after_error=%v", err, pool.triggered, pool.afterFailure)
					if !pool.triggered || !errors.Is(err, injected) || len(pool.afterFailure) != 0 {
						t.Fatal("catalog failure did not stop DDL")
					}
					if len(probeConstraints(t, tx, a)) != 1 || !tx.Migrator().HasIndex(table, "idx_region") {
						t.Fatal("objects changed after catalog error")
					}
				})
			})
		}
	})
}

type ownershipParent struct {
	ID       int64
	Children []ownershipChild `gorm:"foreignKey:ParentID;constraint:fk_owned_parent,OnDelete:CASCADE"`
}

type ownershipChild struct {
	ID       int64
	ParentID int64
}

func TestOwnershipDryRun(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		withIndexSchemas(t, db, func(tx *gorm.DB, a, _ string) {
			createOwnershipProbe(t, tx, a, "CONSTRAINT uni_probe_code UNIQUE(code)")
			table := a + ".probe"
			ownershipExec(t, tx, "CREATE INDEX idx_region ON ? (region)", clause.Table{Name: table})
			before := probeConstraints(t, tx, a)
			stmt := &gorm.Statement{DB: tx}
			if err := stmt.Parse(&uniqueNamePlain{}); err != nil {
				t.Fatal(err)
			}
			err, ddl := ownershipTrace(t, tx, func(q *gorm.DB) error {
				m := q.Session(&gorm.Session{DryRun: true}).Table(table).Migrator()
				if err := m.MigrateColumnUnique(&uniqueNamePlain{}, stmt.Schema.FieldsByDBName["code"], nil); err != nil {
					return err
				}
				if err := m.RenameIndex(&uniqueNamePlain{}, "idx_region", "idx_new"); err != nil {
					return err
				}
				return m.DropIndex(&uniqueNamePlain{}, "idx_region")
			})
			if err != nil || len(ddl) != 3 {
				t.Fatalf("dry run expected three DDL statements: %v %v", ddl, err)
			}
			for i, prefix := range []string{"ALTER TABLE ", "ALTER INDEX ", "DROP INDEX "} {
				if !strings.HasPrefix(ddl[i], prefix) || !strings.Contains(ddl[i], a) {
					t.Fatalf("unexpected dry run: %v", ddl)
				}
			}
			if !reflect.DeepEqual(probeConstraints(t, tx, a), before) {
				t.Fatal("DryRun changed constraints")
			}
			requireCatalogIndex(t, tx, a, "idx_region", true)
			requireCatalogIndex(t, tx, a, "idx_new", false)
		})
	})
}

type ownershipSource struct {
	Code     string               `gorm:"uniqueIndex:uq_owned_code"`
	Children []ownershipDependent `gorm:"foreignKey:ParentCode;references:Code;constraint:fk_owned_source,OnDelete:CASCADE"`
}

type ownershipDependent struct {
	ParentCode string
}
