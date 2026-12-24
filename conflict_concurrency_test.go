// Oracle 冲突目标推断的离线竞态及索引解析回归。
package kingbase

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

type countingIndexNamer struct {
	schema.NamingStrategy
	calls atomic.Int32
}

func (n *countingIndexNamer) IndexName(table, column string) string {
	n.calls.Add(1)
	return n.NamingStrategy.IndexName(table, column)
}

func TestOracleConflictSnapshot(t *testing.T) {
	type item struct {
		Code    string `gorm:"column:item_code;uniqueIndex;unique"`
		Payload string
	}
	namer := &countingIndexNamer{}
	db, err := gorm.Open(New(Config{Conn: nopPool{}, Mode: ModeOracle}), &gorm.Config{
		DryRun: true, SkipDefaultTransaction: true, DisableAutomaticPing: true, NamingStrategy: namer,
	})
	if err != nil {
		t.Fatal(err)
	}
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(&item{}); err != nil {
		t.Fatal(err)
	}
	// None of these paths needs to initialize inference.
	for _, c := range []clause.OnConflict{
		{DoNothing: true},
		{Columns: []clause.Column{{Name: "item_code"}}, DoUpdates: clause.AssignmentColumns([]string{"payload"})},
		{OnConstraint: "uq_item", DoUpdates: clause.AssignmentColumns([]string{"payload"})},
	} {
		if err := db.Clauses(c).Create(&item{}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if n := namer.calls.Load(); n != 0 {
		t.Fatalf("explicit targets or DoNothing parsed indexes %d times", n)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r := db.Session(&gorm.Session{}).Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"payload"})}).Create(&item{Code: "a"})
			if r.Error != nil || !strings.Contains(r.Statement.SQL.String(), `ON CONFLICT ("item_code") DO UPDATE SET`) {
				t.Errorf("SQL=%q error=%v", r.Statement.SQL.String(), r.Error)
			}
		}()
	}
	close(start)
	wg.Wait()
	if n := namer.calls.Load(); n != 1 {
		t.Fatalf("unnamed index resolved %d times, want once", n)
	}
	if name := stmt.Schema.FieldsByDBName["item_code"].UniqueIndex; name != "" {
		t.Fatalf("cached field modified: %q", name)
	}
}

func TestOracleConflictTargetIsolation(t *testing.T) {
	db, _ := openDryRun(t, ModeOracle)
	// Different model types can describe the same physical table. Neither
	// its name nor the index name is a safe key for a shared inference result.
	type first struct {
		Code    string `gorm:"index:idx_same,unique"`
		Payload string
	}
	type second struct {
		Code    string `gorm:"uniqueIndex:idx_same,priority:2"`
		Region  string `gorm:"uniqueIndex:idx_same,priority:1"`
		Payload string
	}
	for _, tc := range []struct {
		model any
		want  string
	}{
		{&first{}, `ON CONFLICT ("code") DO UPDATE`},
		{&second{}, `ON CONFLICT ("region","code") DO UPDATE`},
		{&first{}, `ON CONFLICT ("code") DO UPDATE`},
	} {
		r := db.Table("items").Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"payload"})}).Create(tc.model)
		if r.Error != nil || !strings.Contains(r.Statement.SQL.String(), tc.want) {
			t.Fatalf("%T SQL=%q error=%v", tc.model, r.Statement.SQL.String(), r.Error)
		}
	}
}
