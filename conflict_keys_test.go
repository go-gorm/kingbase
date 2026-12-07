// 本文件包含冲突键规范化与自定义键回填边界测试。
package kingbase

import (
	"errors"
	"testing"

	"gorm.io/gorm/schema"
)

// TestConflictTupleCanonicalization 检查冲突键元组的规范化比较。
func TestConflictTupleCanonicalization(t *testing.T) {
	number := &schema.Field{DBName: "id", DataType: schema.Int}
	text := &schema.Field{DBName: "locale", DataType: schema.String}
	left, err := conflictTuple([]*schema.Field{number, text}, []interface{}{int64(12), "en"})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []interface{}{uint32(12), []byte("00012"), "12", "+12"} {
		right, err := conflictTuple([]*schema.Field{number, text}, []interface{}{value, "en"})
		if err != nil || right != left {
			t.Fatalf("same SQL key encoded differently: %v key=%q err=%v", value, right, err)
		}
	}
	fields := []*schema.Field{text, text}
	a, err := conflictTuple(fields, []interface{}{"a|b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := conflictTuple(fields, []interface{}{"a", "b|c"})
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("different composite primary keys collided")
	}
	if _, err := conflictTuple([]*schema.Field{number}, []interface{}{nil}); !errors.Is(err, ErrReturningMapping) {
		t.Fatalf("NULL key must not map to another input: %v", err)
	}
}
