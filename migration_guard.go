package kingbase

import (
	"context"
	"fmt"
	"sync"

	"gorm.io/gorm"
)

type migrationErrorKey struct{}
type migrationErrorState struct {
	mu    sync.Mutex
	first error
}

func (s *migrationErrorState) get() error { s.mu.Lock(); defer s.mu.Unlock(); return s.first }
func (s *migrationErrorState) record(err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.first == nil {
		s.first = err
	}
	return s.first
}
func migrationState(db *gorm.DB) *migrationErrorState {
	state, _ := db.Statement.Context.Value(migrationErrorKey{}).(*migrationErrorState)
	return state
}

// Scope failure state to this operation, never to the shared DB or Dialector.
// The core orchestration can only consume bool-valued Has* methods; retain
// their errors and prevent subsequent SQL from reaching the connection.
func (m Migrator) AutoMigrate(values ...interface{}) error {
	state := migrationState(m.DB)
	if state == nil {
		state = &migrationErrorState{}
		m.Migrator.Config.DB = m.DB.WithContext(context.WithValue(m.DB.Statement.Context, migrationErrorKey{}, state))
	}
	err := m.Migrator.AutoMigrate(values...)
	if metadataErr := state.get(); metadataErr != nil {
		return metadataErr
	}
	return err
}

func stopFailedMigration(db *gorm.DB) {
	if state := migrationState(db); state != nil {
		if err := state.get(); err != nil {
			db.AddError(err)
		}
	}
}

func (m Migrator) metadataError(operation string, err error) error {
	if err == nil {
		return nil
	}
	err = fmt.Errorf("kingbase: %s metadata query failed: %w", operation, err)
	if state := migrationState(m.DB); state != nil {
		return state.record(err)
	}
	return err
}

// GORM's bool interface cannot distinguish absence from query failure. Keep
// that interface, and also expose explicit error-returning discovery methods.
func (m Migrator) HasTable(value interface{}) bool {
	found, err := m.HasTableWithError(value)
	if err != nil {
		m.DB.AddError(err)
	}
	return found
}
func (m Migrator) HasColumn(value interface{}, field string) bool {
	found, err := m.HasColumnWithError(value, field)
	if err != nil {
		m.DB.AddError(err)
	}
	return found
}
func (m Migrator) HasConstraint(value interface{}, name string) bool {
	found, err := m.HasConstraintWithError(value, name)
	if err != nil {
		m.DB.AddError(err)
	}
	return found
}
func (m Migrator) HasIndex(value interface{}, name string) bool {
	found, err := m.HasIndexWithError(value, name)
	if err != nil {
		m.DB.AddError(err)
	}
	return found
}

func (m Migrator) CurrentDatabase() string {
	name, err := m.CurrentDatabaseWithError()
	if err != nil {
		m.DB.AddError(err)
	}
	return name
}
func (m Migrator) CurrentDatabaseWithError() (string, error) {
	var name string
	err := m.queryRaw("SELECT CURRENT_DATABASE()").Scan(&name).Error
	return name, m.metadataError("CurrentDatabase", err)
}
