// 本文件包含数据库错误和生成值回填错误的转换测试。
package kingbase

import (
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"
	"kingbase.com/gokb"
)

// TestReturningMappingErrorTranslation 检查生成值回填错误的转换。
func TestReturningMappingErrorTranslation(t *testing.T) {
	for code, translated := range map[string]error{
		"23505": gorm.ErrDuplicatedKey,
		"23503": gorm.ErrForeignKeyViolated,
		"23514": gorm.ErrCheckConstraintViolated,
		"42703": gorm.ErrInvalidField,
	} {
		t.Run(code, func(t *testing.T) {
			server := &gokb.Error{Code: gokb.ErrorCode(code)}
			original := fmt.Errorf("%w: primary key: %w", ErrReturningMapping, server)
			d := &Dialector{}
			got := d.Translate(original)
			var cause *gokb.Error
			if !errors.Is(got, ErrReturningMapping) || !errors.Is(got, translated) || !errors.As(got, &cause) || cause != server {
				t.Fatalf("translation lost mapping identity, GORM error or cause: %v", got)
			}
			if again := d.Translate(got); again != got {
				t.Fatalf("translation duplicated the error chain: %v", again)
			}
		})
	}
	original := fmt.Errorf("%w: business rejection", ErrReturningMapping)
	if got := (&Dialector{}).Translate(original); got != original {
		t.Fatalf("unmapped adapter error changed: %v", got)
	}
}
