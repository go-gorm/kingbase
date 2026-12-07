// 本文件包含会话连接复用、上下文取消、预处理缓存和并发查询测试。
package integration_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestConnectionCallbackKeepsBackend 检查 Connection 回调复用同一后端并返回业务错误。
func TestConnectionCallbackKeepsBackend(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		sentinel := errors.New("connection callback sentinel")
		e := db.Connection(func(c *gorm.DB) error {
			var a, b int
			if e := c.Raw("SELECT pg_backend_pid()").Row().Scan(&a); e != nil {
				return e
			}
			if e := c.Raw("SELECT pg_backend_pid()").Row().Scan(&b); e != nil {
				return e
			}
			if a != b {
				return fmt.Errorf("backend changed %d/%d", a, b)
			}
			return sentinel
		})
		if !errors.Is(e, sentinel) {
			t.Fatal(e)
		}
	})
}

// TestCanceledContextAndConnectionRecovery 检查上下文取消后连接仍能执行后续查询。
func TestCanceledContextAndConnectionRecovery(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var n int
		e := db.WithContext(ctx).Raw("SELECT 7").Row().Scan(&n)
		if !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
		if e := db.Raw("SELECT 9").Row().Scan(&n); e != nil || n != 9 {
			t.Fatalf("recovery=%d e=%v", n, e)
		}
	})
}

// TestExpiredContextDeadline 检查过期上下文返回超时错误。
func TestExpiredContextDeadline(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		var n int
		e := db.WithContext(ctx).Raw("SELECT 7").Row().Scan(&n)
		if !errors.Is(e, context.DeadlineExceeded) {
			t.Fatal(e)
		}
	})
}

// TestPreparedStatementCacheReuse 检查不同参数复用同一预处理语句。
func TestPreparedStatementCacheReuse(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		p := db.Session(&gorm.Session{PrepareStmt: true})
		m, ok := p.ConnPool.(*gorm.PreparedStmtDB)
		if !ok {
			t.Fatal("prepared wrapper missing")
		}
		defer m.Close()
		for _, v := range []int{7, 9, 42} {
			var n int
			if e := p.Raw("SELECT ?", v).Row().Scan(&n); e != nil || n != v {
				t.Fatalf("prepared=%d want=%d e=%v", n, v, e)
			}
		}
		if len(m.Stmts.Keys()) != 1 {
			t.Fatalf("cache count=%d", len(m.Stmts.Keys()))
		}
	})
}

// TestConcurrentSessionQueries 检查并发查询中的参数及结果隔离。
func TestConcurrentSessionQueries(t *testing.T) {
	runAcceptanceModes(t, &gorm.Config{Logger: logger.Discard}, func(t *testing.T, db *gorm.DB, mode acceptanceMode) {
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(n int) {
				defer wg.Done()
				var got int
				e := db.Raw("SELECT ?", n).Row().Scan(&got)
				if e != nil {
					errs <- e
				} else if got != n {
					errs <- fmt.Errorf("got=%d want=%d", got, n)
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Error(e)
		}
	})
}
