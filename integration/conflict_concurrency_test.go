// 同一根 DB 上并发构建冲突 SQL、执行 upsert 和保存无主键关联。
package integration_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const conflictWorkers = 8

// Each worker owns its session, clauses and input. Only the root DB and its
// cached model metadata are shared. Wait for all workers before checking rows.
func runConflictWorkers(t *testing.T, work func(int) error) {
	t.Helper()
	start := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(conflictWorkers)
	results := make(chan error, conflictWorkers)
	for i := 0; i < conflictWorkers; i++ {
		go func(id int) {
			ready.Done()
			<-start
			results <- work(id)
		}(i)
	}
	ready.Wait()
	close(start)
	for i := 0; i < conflictWorkers; i++ {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func TestConcurrentConflictSQL(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		for _, tc := range []struct {
			name   string
			input  func(string) any
			target string
		}{
			{"explicit", func(k string) any { return &guardedInferredSingle{Code: k, Payload: k} }, `"code"`},
			{"inferred", func(k string) any { return &guardedInferredSingle{Code: k, Payload: k} }, `"code"`},
			{"composite", func(k string) any { return &guardedInferredComposite{Code: k, Region: "cn", Payload: k} }, `"code","region"`},
			{"ambiguous", func(k string) any { return &guardedInferredAmbiguous{Code: k, Alias: k, Payload: k} }, ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Warm GORM's schema cache without calling ParseIndexes.
				stmt := &gorm.Statement{DB: db}
				if err := stmt.Parse(tc.input("warm")); err != nil {
					t.Fatal(err)
				}
				field := stmt.Schema.FieldsByDBName["code"]
				before := field.UniqueIndex
				want := "ON CONFLICT (" + tc.target + ") DO UPDATE SET "
				if mode.name == "mysql" {
					want = "ON DUPLICATE KEY UPDATE "
					if tc.name == "explicit" {
						want = "ON CONFLICT (`code`) DO UPDATE SET "
					}
				}
				reject := mode.name == "oracle" && tc.name == "ambiguous"
				if reject {
					want = "found 2 eligible unique keys"
				}
				const rounds = 64
				runConflictWorkers(t, func(worker int) error {
					tx := db.Session(&gorm.Session{DryRun: true, SkipDefaultTransaction: true})
					for i := 0; i < rounds; i++ {
						key := fmt.Sprintf("item%d_%d", worker, i)
						conflict := clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"payload"})}
						if tc.name == "explicit" {
							conflict.Columns = []clause.Column{{Name: "code"}}
						}
						r := tx.Clauses(conflict).Create(tc.input(key))
						if r.Statement.Schema != stmt.Schema {
							return fmt.Errorf("did not reuse cached schema")
						}
						if reject {
							if r.Error == nil || !strings.Contains(r.Error.Error(), want) {
								return fmt.Errorf("ambiguous inference: %v", r.Error)
							}
						} else if r.Error != nil || !strings.Contains(r.Statement.SQL.String(), want) || len(r.Statement.Vars) == 0 || r.Statement.Vars[0] != key {
							return fmt.Errorf("worker %d: SQL=%q vars=%v error=%v", worker, r.Statement.SQL.String(), r.Statement.Vars, r.Error)
						}
					}
					return nil
				})
				t.Logf("workers=%d builds=%d expected=%q Code.UniqueIndex=%q -> %q", conflictWorkers, conflictWorkers*rounds, want, before, field.UniqueIndex)
				if field.UniqueIndex != before {
					t.Error("conflict inference modified the cached field")
				}
			})
		}
	})
}

type conflictCounter struct {
	Code string `gorm:"uniqueIndex"`
	Hits int
}

func TestConcurrentConflictWrites(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		ns := supplementalCommittedSchema(t, db)
		t.Run("independent-keys", func(t *testing.T) {
			table := ns + ".entries"
			if err := db.Exec("CREATE TABLE ? (code varchar(32) UNIQUE, payload varchar(32))", clause.Table{Name: table}).Error; err != nil {
				t.Fatal(err)
			}
			runConflictWorkers(t, func(worker int) error {
				tx := db.Session(&gorm.Session{})
				key := fmt.Sprintf("entry%d", worker)
				for _, payload := range []string{"insert", key} {
					row := guardedInferredSingle{Code: key, Payload: payload}
					if err := tx.Table(table).Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"payload"})}).Create(&row).Error; err != nil {
						return err
					}
				}
				return nil
			})
			var got []guardedInferredSingle
			if err := db.Table(table).Order("code").Find(&got).Error; err != nil {
				t.Fatal(err)
			}
			if len(got) != conflictWorkers {
				t.Fatalf("stored=%v", got)
			}
			for i, row := range got {
				if row.Code != fmt.Sprintf("entry%d", i) || row.Payload != row.Code {
					t.Fatalf("crossed inputs: %v", got)
				}
			}
			t.Logf("committed inserts and updates: %v", got)
		})
		t.Run("same-key", func(t *testing.T) {
			table := ns + ".counters"
			if err := db.Exec("CREATE TABLE ? (code varchar(32) UNIQUE, hits integer NOT NULL)", clause.Table{Name: table}).Error; err != nil {
				t.Fatal(err)
			}
			const rounds = 4
			runConflictWorkers(t, func(_ int) error {
				tx := db.Session(&gorm.Session{})
				for i := 0; i < rounds; i++ {
					updates := clause.Assignments(map[string]any{"hits": gorm.Expr("? + 1", clause.Column{Table: "counters", Name: "hits"})})
					if err := tx.Table(table).Clauses(clause.OnConflict{DoUpdates: updates}).Create(&conflictCounter{Code: "shared", Hits: 1}).Error; err != nil {
						return err
					}
				}
				return nil
			})
			var got []conflictCounter
			if err := db.Table(table).Find(&got).Error; err != nil {
				t.Fatal(err)
			}
			t.Logf("committed counters: %v", got)
			if len(got) != 1 || got[0] != (conflictCounter{Code: "shared", Hits: conflictWorkers * rounds}) {
				t.Fatal("lost same-key increments")
			}
		})
	})
}

type concurrentParent struct {
	ID       int64             `gorm:"primaryKey;autoIncrement:false"`
	Children []concurrentChild `gorm:"foreignKey:ParentID"`
}
type concurrentChild struct {
	Code     string `gorm:"uniqueIndex:idx_child_code"`
	ParentID int64
}

// GORM supplies the parent ID update but no conflict columns for a child
// without a primary key. Exercise that callback with real foreign keys.
func TestConcurrentConflictAssociations(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, _ acceptanceMode) {
		ns := supplementalCommittedSchema(t, db)
		parents := clause.Table{Name: ns + ".concurrent_parents"}
		children := clause.Table{Name: ns + ".concurrent_children"}
		if err := db.Exec("CREATE TABLE ? (id bigint PRIMARY KEY)", parents).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("CREATE TABLE ? (code varchar(32) UNIQUE, parent_id bigint NOT NULL REFERENCES ?(id))", children, parents).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO ? (id) VALUES (1000)", parents).Error; err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= conflictWorkers; i++ {
			if err := db.Exec("INSERT INTO ? (code,parent_id) VALUES (?,1000)", children, fmt.Sprintf("old%d", i)).Error; err != nil {
				t.Fatal(err)
			}
		}
		runConflictWorkers(t, func(worker int) error {
			id := int64(worker + 1)
			row := concurrentParent{ID: id, Children: []concurrentChild{{Code: fmt.Sprintf("old%d", id)}, {Code: fmt.Sprintf("new%d", id)}}}
			return db.Session(&gorm.Session{}).Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec("SELECT set_config('search_path', ?, true)", ns).Error; err != nil {
					return err
				}
				return tx.Create(&row).Error
			})
		})
		var got []concurrentChild
		if err := db.Table(children.Name).Order("code").Find(&got).Error; err != nil {
			t.Fatal(err)
		}
		t.Logf("committed child references: %v", got)
		if len(got) != 2*conflictWorkers {
			t.Fatalf("unexpected number of children: %d", len(got))
		}
		for i, row := range got {
			id := int64(i%conflictWorkers + 1)
			prefix := "new"
			if i >= conflictWorkers {
				prefix = "old"
			}
			if row.ParentID != id || row.Code != fmt.Sprintf("%s%d", prefix, id) {
				t.Fatalf("wrong child reference: %+v", row)
			}
		}
	})
}
