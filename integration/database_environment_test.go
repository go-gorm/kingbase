// 本文件包含数据库编码、版本标识和兼容模式会话参数检查。
package integration_test

import (
	"strings"
	"testing"

	kingbase "gorm.io/driver/kingbase"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestDatabaseEnvironment 检查数据库版本标识、编码及模式相关会话参数。
func TestDatabaseEnvironment(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		var version, database, schemaName, encoding, style string
		var port int
		if e := db.Raw("SELECT version(),CURRENT_DATABASE(),CURRENT_SCHEMA(),inet_server_port()").Row().Scan(&version, &database, &schemaName, &port); e != nil {
			t.Fatal(e)
		}
		if e := db.Raw("SHOW client_encoding").Row().Scan(&encoding); e != nil {
			t.Fatal(e)
		}
		if e := db.Raw("SHOW datestyle").Row().Scan(&style); e != nil {
			t.Fatal(e)
		}

		if !strings.Contains(version, "Kingbase") || encoding != "UTF8" {
			t.Fatalf("version=%s encoding=%s", version, encoding)
		}
		t.Logf("version=%s database=%s current_schema=%s port=%d encoding=%s datestyle=%s", version, database, schemaName, port, encoding, style)
		if mode.mode == kingbase.ModeOracle {
			var setting string
			if e := db.Raw("SHOW ora_input_emptystr_isnull").Row().Scan(&setting); e != nil || setting != "on" {
				t.Fatalf("Oracle baseline=%s err=%v", setting, e)
			}
			t.Logf("ora_input_emptystr_isnull=%s", setting)
		}
	})
}
