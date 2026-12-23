package apiwrite

func init() {
	// Tag::customizeName()
	RegisterMutator("tag", "name", func(_ *Unit, _ *Record, value any) (any, error) { return Lower(String(value)), nil })
}
