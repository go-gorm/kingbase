// 本文件包含模型嵌入、字段标签、无效模型及命名策略测试。
package kingbase

import (
	"reflect"
	"sync"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// TestModelSchemaParsingAndNaming 检查嵌入模型、字段标签、无效模型及标识符长度。
func TestModelSchemaParsingAndNaming(t *testing.T) {
	t.Run("EmbeddedFieldsAndTags", func(t *testing.T) {
		type Base struct {
			ID uint `gorm:"primaryKey"`
		}
		type Product struct {
			Base
			Name    string  `gorm:"column:product_name;size:64;not null"`
			Price   float64 `gorm:"precision:12;scale:4"`
			Ignored string  `gorm:"-"`
		}
		s, err := schema.Parse(&Product{}, &sync.Map{}, schema.NamingStrategy{})
		if err != nil {
			t.Fatal(err)
		}
		f := s.FieldsByDBName["product_name"]
		if !reflect.DeepEqual(s.DBNames, []string{"id", "product_name", "price"}) || f.Size != 64 || !f.NotNull || !s.FieldsByDBName["id"].AutoIncrement || s.FieldsByDBName["price"].Precision != 12 || s.FieldsByDBName["price"].Scale != 4 {
			t.Fatalf("invalid schema=%+v", s)
		}
	})
	t.Run("RejectUnmappedMap", func(t *testing.T) {
		type Invalid struct{ Attributes map[string]string }
		if _, err := schema.Parse(&Invalid{}, &sync.Map{}, schema.NamingStrategy{}); err == nil {
			t.Fatal("invalid map accepted")
		}
	})
	t.Run("RejectNonModel", func(t *testing.T) {
		if _, err := schema.Parse(42, &sync.Map{}, schema.NamingStrategy{}); err == nil {
			t.Fatal("non-model accepted")
		}
	})
	t.Run("IdentifierLengthDefaults", func(t *testing.T) {
		d := New(Config{}).(*Dialector)
		c := &gorm.Config{}
		if err := d.Apply(c); err != nil {
			t.Fatal(err)
		}
		if c.NamingStrategy.(schema.NamingStrategy).IdentifierMaxLength != 63 {
			t.Fatal("default length")
		}
		c.NamingStrategy = schema.NamingStrategy{IdentifierMaxLength: 42}
		_ = d.Apply(c)
		if c.NamingStrategy.(schema.NamingStrategy).IdentifierMaxLength != 42 {
			t.Fatal("custom length overwritten")
		}
	})
}
