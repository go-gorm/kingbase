// 本文件包含组合模型的默认字段类型兼容性和读写测试。
package integration_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"
)

type compatibilityModel struct {
	ID        uint `gorm:"primaryKey"`
	Tiny      int8
	Small     int16
	Regular   int32
	Big       int64
	Unsigned  uint
	Enabled   bool    `gorm:"not null;default:false"`
	Amount    float64 `gorm:"precision:12;scale:4"`
	Code      string  `gorm:"size:64;uniqueIndex"`
	Name      string  `gorm:"size:255;not null"`
	Notes     string
	Payload   []byte
	SeenAt    time.Time `gorm:"precision:3"`
	Optional  *string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName 返回该测试模型使用的固定表名。
func (compatibilityModel) TableName() string { return "gorm_kingbase_type_matrix" }

// TestDefaultModelTypeCompatibility 检查包含多种默认字段的模型迁移及读写。
func TestDefaultModelTypeCompatibility(t *testing.T) {
	runAcceptanceModes(t, nil, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		t.Logf("Dialector auto-detected database_mode=%s", mode.mode)

		// 测试只能连接专用数据库：这里会删除并重建固定的测试表。
		if err := db.Migrator().DropTable(&compatibilityModel{}); err != nil {
			t.Fatalf("drop old test table: %v", err)
		}
		t.Cleanup(func() { _ = db.Migrator().DropTable(&compatibilityModel{}) })
		if err := db.AutoMigrate(&compatibilityModel{}); err != nil {
			t.Fatalf("initial AutoMigrate: %v", err)
		}
		if err := db.AutoMigrate(&compatibilityModel{}); err != nil {
			t.Fatalf("repeated AutoMigrate: %v", err)
		}

		optional := "optional"
		want := compatibilityModel{
			Tiny: -8, Small: -1600, Regular: -320000, Big: -640000,
			Unsigned: 42, Enabled: true, Amount: 12345.625,
			Code: fmt.Sprintf("code-%d", time.Now().UnixNano()), Name: "Kingbase",
			Notes: "双模式字符串读写", Payload: []byte{0, 1, 2, 0xff},
			SeenAt: time.Now().UTC().Truncate(time.Millisecond), Optional: &optional,
		}
		// Create may fill generated fields, but must not redefine the expected
		// business values. Copy referenced data as well as the struct itself.
		expected := want
		expected.Payload = append([]byte(nil), want.Payload...)
		expectedOptional := optional
		expected.Optional = &expectedOptional
		if err := db.Create(&want).Error; err != nil {
			t.Fatalf("create type matrix: %v", err)
		}
		if want.ID == 0 {
			t.Fatal("identity was not returned to GORM")
		}
		t.Logf("Create returned identity id=%d", want.ID)

		var got compatibilityModel
		if err := db.First(&got, want.ID).Error; err != nil {
			t.Fatalf("read type matrix: %v", err)
		}
		matchTime := mode.timeCRUDMatch("default")
		if got.ID != want.ID || got.Tiny != expected.Tiny || got.Small != expected.Small ||
			got.Regular != expected.Regular || got.Big != expected.Big || got.Unsigned != expected.Unsigned ||
			got.Enabled != expected.Enabled || got.Amount != expected.Amount || got.Code != expected.Code ||
			got.Name != expected.Name || got.Notes != expected.Notes ||
			!bytes.Equal(got.Payload, expected.Payload) || !matchTime(got.SeenAt, expected.SeenAt) ||
			got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
			t.Fatalf("round trip mismatch: got %#v, want %#v", got, expected)
		}
		if got.Optional == nil || *got.Optional != expectedOptional {
			t.Fatalf("nullable string mismatch: got %#v, want %q", got.Optional, expectedOptional)
		}

		if err := db.Model(&got).Updates(map[string]interface{}{"name": "updated", "enabled": false}).Error; err != nil {
			t.Fatalf("update type matrix: %v", err)
		}
		var updated compatibilityModel
		if err := db.First(&updated, want.ID).Error; err != nil || updated.Name != "updated" || updated.Enabled {
			t.Fatalf("updated row = %#v, err: %v", updated, err)
		}
		if err := db.Delete(&got).Error; err != nil {
			t.Fatalf("delete type matrix: %v", err)
		}
		if err := db.First(&compatibilityModel{}, want.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("deleted row query error = %v", err)
		}
	})
}
