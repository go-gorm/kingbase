// 本文件包含枚举定义解析、成员转义及错误诊断测试。
package kingbase

import (
	"errors"
	"reflect"
	"testing"

	"gorm.io/gorm"
	"kingbase.com/gokb"
)

// TestEnumMemberDefinitionParsing 检查枚举成员定义及转义解析。
func TestEnumMemberDefinitionParsing(t *testing.T) {
	cases := []struct {
		definition string
		members    []string
	}{
		{"enum('Alpha','beta','READY')", []string{"Alpha", "beta", "READY"}},
		{" ENUM ( 'Alpha' , ' beta ' , 'READY' ) ", []string{"Alpha", " beta ", "READY"}},
		{"enum('can''t','a,b','中文','')", []string{"can't", "a,b", "中文", ""}},
		{`enum('path\value',E'line\nnext',E'quote\'value')`, []string{`path\value`, "line\nnext", "quote'value"}},
		{`enum(E'\a',E'\v',E'\q',E'\1',E'\x41',E'\u4E2D',E'\uD83D\uDE42',E'\xe4\xb8\xad')`, []string{"a", "v", "q", "\x01", "A", "中", "🙂", "中"}},
		{"enum('Alpha','alpha')", []string{"Alpha", "alpha"}},
	}
	for _, item := range cases {
		members, recognized, err := parseEnumMembers(item.definition)
		if err != nil || !recognized || !reflect.DeepEqual(members, item.members) {
			t.Fatalf("parse %q: members=%q enum=%t err=%v want=%q", item.definition, members, recognized, err, item.members)
		}
		copy, recognized, err := parseEnumMembers(enumTypeDeclaration(item.members))
		if err != nil || !recognized || !reflect.DeepEqual(copy, item.members) {
			t.Fatalf("catalog labels changed: %q => %q err=%v", item.members, copy, err)
		}
	}
}

// TestEnumInvalidDefinitionsDoNotMatch 拒绝不合法的枚举定义。
func TestEnumInvalidDefinitionsDoNotMatch(t *testing.T) {
	for _, value := range []string{"enum()", "enum('a',)", "enum('unterminated)", "enum('a' 'b')", "enum('a') trailing", `enum(E'\u12')`, `enum(E'\uD800')`} {
		if _, recognized, err := parseEnumMembers(value); !recognized || err == nil {
			t.Errorf("invalid ENUM accepted: %q recognized=%t err=%v", value, recognized, err)
		}
	}
	for _, value := range []string{"varchar(32)", "enumeration", "enum_type", "enum"} {
		if _, recognized, err := parseEnumMembers(value); recognized || err != nil {
			t.Errorf("non-ENUM changed: %q recognized=%t err=%v", value, recognized, err)
		}
	}
}

// TestEnumConflictDiagnosticPreservesServerError 检查枚举冲突诊断保留原始数据库错误。
func TestEnumConflictDiagnosticPreservesServerError(t *testing.T) {
	server := &gokb.Error{Code: "23505", Constraint: "_enum_typid_label_index", Message: "duplicate enum label"}
	for _, result := range []error{explainEnumDefinitionError(server), (&Dialector{}).Translate(server)} {
		var underlying *gokb.Error
		if !errors.Is(result, ErrEnumLabelConflict) || !errors.As(result, &underlying) || underlying != server || errors.Is(result, gorm.ErrDuplicatedKey) {
			t.Fatalf("ENUM error lost context or became a business duplicate: %v", result)
		}
	}
	ordinary := &gokb.Error{Code: "23505", Constraint: "items_code_key"}
	if explainEnumDefinitionError(ordinary) != ordinary || !errors.Is((&Dialector{}).Translate(ordinary), gorm.ErrDuplicatedKey) {
		t.Fatal("ordinary unique-key translation changed")
	}
}
