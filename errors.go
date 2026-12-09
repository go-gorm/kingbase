package kingbase

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
	"kingbase.com/gokb"
)

// ErrEnumLabelConflict identifies a database ENUM definition conflict, rather
// than a duplicate business row. The original server error remains available.
var ErrEnumLabelConflict = errors.New("kingbase: conflicting ENUM members")

// ErrReturningMapping indicates that a partial conflict result cannot be
// assigned to an input safely. Never silently guess a destination position.
var ErrReturningMapping = errors.New("kingbase: cannot safely map conflict RETURNING")

func explainEnumDefinitionError(err error) error {
	if errors.Is(err, ErrEnumLabelConflict) {
		return err
	}
	var server *gokb.Error
	if errors.As(err, &server) && string(server.Code) == "23505" && server.Constraint == "_enum_typid_label_index" {
		return fmt.Errorf("%w: the database requires distinct labels under its case comparison; labels differing only by case may conflict: %w", ErrEnumLabelConflict, err)
	}
	return err
}

var translatedErrorCodes = map[string]error{
	"23505": gorm.ErrDuplicatedKey,
	"23503": gorm.ErrForeignKeyViolated,
	"23514": gorm.ErrCheckConstraintViolated,
	"42703": gorm.ErrInvalidField,
}

// Translate 将 gokb 暴露的稳定 SQLSTATE 转成 GORM 统一错误。
// 两种兼容模式共享 KingbaseES 服务端约束错误码，因此这里无需按模式解析错误文本。
func (d *Dialector) Translate(err error) error {
	if enumError := explainEnumDefinitionError(err); errors.Is(enumError, ErrEnumLabelConflict) {
		return enumError
	}
	var kbError *gokb.Error
	if errors.As(err, &kbError) {
		if translated, ok := translatedErrorCodes[string(kbError.Code)]; ok {
			// Mapping failures belong to the adapter even when their cause
			// has a translatable SQLSTATE. Preserve both identities and cause.
			if errors.Is(err, ErrReturningMapping) {
				if errors.Is(err, translated) {
					return err
				}
				return errors.Join(err, translated)
			}
			return translated
		}
	}
	return err
}
