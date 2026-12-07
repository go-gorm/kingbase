// 本文件包含数值越界、字符串长度、空值和未知类型的模式语义测试。
package integration_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kingbase.com/gokb"
)

// TestUint64StorageOverflow 检查超出有符号物理范围的 uint64 写入失败。
func TestUint64StorageOverflow(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			if e := tx.Exec("CREATE TABLE bounds (v bigint)").Error; e != nil {
				t.Fatal(e)
			}
			err := tx.Exec("INSERT INTO bounds(v) VALUES (?)", uint64(math.MaxUint64)).Error
			if err == nil {
				t.Fatal("uint64 overflow accepted")
			}
		})
	})
}

// TestStringLengthModeSemantics 检查字符串长度及两种模式的超长输入行为。
func TestStringLengthModeSemantics(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			if e := tx.Exec("CREATE TABLE texts (v varchar(3))").Error; e != nil {
				t.Fatal(e)
			}
			if e := tx.Exec("INSERT INTO texts VALUES (?)", "金仓库").Error; e != nil {
				t.Fatal(e)
			}
			var v string
			if e := tx.Raw("SELECT v FROM texts").Row().Scan(&v); e != nil || v != "金仓库" {
				t.Fatalf("v=%s e=%v", v, e)
			}
			e := tx.Exec("INSERT INTO texts VALUES (?)", "金仓数据库").Error
			if mode.mode == kingbase.ModeOracle {
				var server *gokb.Error
				if !errors.As(e, &server) || string(server.Code) != "22001" {
					t.Fatalf("Oracle length error=%v", e)
				}
			} else {
				if e != nil {
					t.Fatal(e)
				}
				var got string
				if e := tx.Raw("SELECT v FROM texts WHERE v=?", "金仓数").Row().Scan(&got); e != nil || got != "金仓数" {
					t.Fatalf("MySQL nonstrict truncate=%q err=%v", got, e)
				}
				var setting string
				if e := tx.Raw("SHOW sql_mode").Row().Scan(&setting); e != nil || strings.Contains(setting, "STRICT") {
					t.Fatalf("unexpected sql_mode=%s err=%v", setting, e)
				}
				t.Logf("MySQL sql_mode=%s overlength stored=%s", setting, got)
			}
		})
	})
}

// TestEmptyStringAndNULLModeSemantics 检查空字符串与 NULL 的模式差异。
func TestEmptyStringAndNULLModeSemantics(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			if e := tx.AutoMigrate(&mappingRecord{}); e != nil {
				t.Fatal(e)
			}
			empty := ""
			input := []mappingRecord{{Name: "", Optional: &empty}, {Name: "nonempty", Optional: nil}}
			if e := tx.Create(&input).Error; e != nil {
				t.Fatal(e)
			}
			var got []mappingRecord
			if e := tx.Order("id").Find(&got).Error; e != nil {
				t.Fatal(e)
			}
			if len(got) != 2 || got[1].Optional != nil {
				t.Fatal(got)
			}
			if mode.mode == kingbase.ModeOracle {
				if got[0].Optional != nil {
					t.Fatal("Oracle empty string should be NULL")
				}
			} else if got[0].Optional == nil || *got[0].Optional != "" {
				t.Fatal("MySQL empty string lost")
			}
		})
	})
}

// TestUnknownExplicitTypeMigrationError 检查显式指定不存在类型时返回数据库错误。
func TestUnknownExplicitTypeMigrationError(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		withModelSchema(t, db, func(tx *gorm.DB) {
			type Invalid struct {
				ID   int
				Name string `gorm:"type:kb_plan_missing_type"`
			}
			e := tx.Table("invalid_type").AutoMigrate(&Invalid{})
			var server *gokb.Error
			if !errors.As(e, &server) || string(server.Code) != "42704" {
				t.Fatalf("error=%v", e)
			}
		})
	})
}
