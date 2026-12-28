package apiwrite

import "app/internal/phpvalue"

func init() {
	// Tag::customizeName()
	RegisterMutator("tag", "name", func(_ *Unit, _ *Record, value any) (any, error) { return phpvalue.ASCIILower(String(value)), nil })
}
