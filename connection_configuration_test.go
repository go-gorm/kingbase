// 本文件包含显式模式配置、无效配置及外部连接优先级测试。
package kingbase

import (
	"testing"

	"gorm.io/gorm"
)

// TestConfiguredModeValidation 检查配置模式规范化和执行前校验。
func TestConfiguredModeValidation(t *testing.T) {
	for _, tc := range []struct {
		id, raw string
		want    Mode
		bad     bool
	}{
		{"MySQLWhitespace", " MYSQL ", ModeMySQL, false}, {"OracleWhitespace", "\nOrAcLe\t", ModeOracle, false},
		{"RejectPG", "pg", "", true}, {"RejectSQLServer", "sqlserver", "", true}, {"RejectPartialModeName", "notmysql", "", true}, {"RejectEmptyMode", "", "", true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			got, err := parseDatabaseMode(tc.raw)
			if tc.bad {
				if err == nil {
					t.Fatal("unsupported mode accepted")
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("mode=%s err=%v", got, err)
			}
		})
	}
	t.Run("InvalidModeBeforeExecution", func(t *testing.T) {
		pool := &capturePool{}
		_, err := gorm.Open(New(Config{Conn: pool, Mode: "invalid"}), &gorm.Config{DisableAutomaticPing: true})
		if err == nil || len(pool.calls) != 0 {
			t.Fatalf("err=%v calls=%v", err, pool.calls)
		}
	})
}

// TestExternalConnectionConfigurationPrecedence 检查外部连接优先于驱动名及 DSN。
func TestExternalConnectionConfigurationPrecedence(t *testing.T) {
	t.Run("ExternalConnectionBeforeDSN", func(t *testing.T) {
		pool := &capturePool{}
		db, e := gorm.Open(New(Config{Conn: pool, DriverName: "plan_missing_driver", DSN: "port=invalid", Mode: ModeMySQL}), &gorm.Config{DisableAutomaticPing: true})
		if e != nil {
			t.Fatal(e)
		}
		if db.ConnPool != pool {
			t.Fatal("external Conn precedence lost")
		}
	})
}
