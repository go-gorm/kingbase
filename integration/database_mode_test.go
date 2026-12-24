package integration_test

import (
	"os"
	"testing"

	"gorm.io/gorm"
)

// TestDatabaseMode is safe to run before any fixture DDL. An expected mode
// checks the selected server without overriding automatic mode detection.
func TestDatabaseMode(t *testing.T) {
	expected := os.Getenv("KINGBASE_TEST_EXPECT_MODE")
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		if expected != "" && expected != mode.name {
			t.Fatalf("database mode mismatch: requested %s, connected to %s", expected, mode.name)
		}

		var database, schema, user string
		err := db.Raw("SELECT CURRENT_DATABASE(), CURRENT_SCHEMA(), CURRENT_USER").
			Row().Scan(&database, &schema, &user)
		if err != nil {
			t.Fatalf("read database context: %v", err)
		}
		if database == "" || schema == "" || user == "" {
			t.Fatal("incomplete database context")
		}
		t.Logf("connected mode=%s database=%s schema=%s user=%s", mode.name, database, schema, user)
	})
}
