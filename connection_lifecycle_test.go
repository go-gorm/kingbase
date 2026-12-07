// 本文件包含连接失败时的连接池所有权和资源释放测试。
package kingbase

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type lifecycleState struct {
	down   atomic.Bool
	pings  atomic.Int64
	closes atomic.Int64
}
type lifecycleDriver struct{ state *lifecycleState }
type lifecycleConn struct{ state *lifecycleState }

var lifecycleDrivers atomic.Int64
var errLifecyclePing = errors.New("lifecycle: unavailable")

// Open 创建该测试驱动使用的模拟连接。
func (d lifecycleDriver) Open(string) (driver.Conn, error) { return &lifecycleConn{d.state}, nil }

// Prepare 提供模拟连接的预处理接口，验证预处理或拒绝路径。
func (c *lifecycleConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected Prepare")
}

// Begin 提供模拟连接的事务入口。
func (c *lifecycleConn) Begin() (driver.Tx, error) { return nil, errors.New("unexpected Begin") }

// Close 实现模拟资源关闭及生命周期检查。
func (c *lifecycleConn) Close() error { c.state.closes.Add(1); return nil }

// Ping 提供模拟连接的存活检查结果。
func (c *lifecycleConn) Ping(context.Context) error {
	c.state.pings.Add(1)
	if c.state.down.Load() {
		return errLifecyclePing
	}
	return nil
}

// TestConnectionPoolOwnershipOnPingFailure 检查 Ping 失败后连接池的所有权及关闭行为。
func TestConnectionPoolOwnershipOnPingFailure(t *testing.T) {
	for _, mode := range []Mode{ModeMySQL, ModeOracle} {
		for _, prepared := range []bool{false, true} {
			for _, borrowed := range []bool{false, true} {
				for _, scenario := range []string{"healthy", "failure", "disabled"} {
					name := fmt.Sprintf("%s/prepare=%t/borrowed=%t/%s", mode, prepared, borrowed, scenario)
					t.Run(name, func(t *testing.T) {
						state := &lifecycleState{}
						state.down.Store(scenario != "healthy")
						driverName := fmt.Sprintf("kingbase_lifecycle_%d", lifecycleDrivers.Add(1))
						sql.Register(driverName, lifecycleDriver{state})
						config := Config{Mode: mode, DriverName: driverName}
						var external *sql.DB
						if borrowed {
							var err error
							external, err = sql.Open(driverName, "")
							if err != nil {
								t.Fatal(err)
							}
							defer external.Close()
							config.Conn = external
						}
						db, err := gorm.Open(New(config), &gorm.Config{PrepareStmt: prepared, DisableAutomaticPing: scenario == "disabled", Logger: logger.Discard})
						wantPings := int64(1)
						if scenario == "disabled" {
							wantPings = 0
						}
						if state.pings.Load() != wantPings {
							t.Fatalf("ping calls=%d want=%d", state.pings.Load(), wantPings)
						}
						if scenario == "failure" {
							if !errors.Is(err, errLifecyclePing) {
								t.Fatalf("ping error lost: %v", err)
							}
							if borrowed {
								if state.closes.Load() != 0 {
									t.Fatalf("borrowed connection was closed: %d", state.closes.Load())
								}
								state.down.Store(false)
								if err := external.Ping(); err != nil {
									t.Fatalf("borrowed pool cannot recover: %v", err)
								}
							} else if state.closes.Load() != 1 {
								t.Fatalf("owned connection not closed: %d", state.closes.Load())
							}
							return
						}
						if err != nil {
							t.Fatal(err)
						}
						pool, err := db.DB()
						if err != nil {
							t.Fatal(err)
						}
						if borrowed && pool != external {
							t.Fatal("original pool identity changed")
						}
						if prepared {
							if _, ok := db.ConnPool.(*gorm.PreparedStmtDB); !ok {
								t.Fatalf("prepared pool lost: %T", db.ConnPool)
							}
						} else if db.ConnPool != pool {
							t.Fatal("unexpected connection wrapper after Open")
						}
						state.down.Store(false)
						if err := pool.Ping(); err != nil {
							t.Fatal(err)
						}
						if !borrowed {
							if err := pool.Close(); err != nil {
								t.Fatal(err)
							}
						}
					})
				}
			}
		}
	}
}
