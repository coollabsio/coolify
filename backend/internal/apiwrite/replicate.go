package apiwrite

import "slices"

// Replicate is $model->replicate($except): an unsaved copy of the stored columns. The ID and the timestamps
// are always left out. A model with a public ID gets a new one on Save when except has "uuid".
func (u *Unit) Replicate(rec *Record, except ...string) *Record {
	except = append(except, "id", "created_at", "updated_at")
	raw := M()
	for _, field := range rec.raw.Keys() {
		if !slices.Contains(except, field) {
			raw.Set(field, rec.raw.Get(field))
		}
	}
	return &Record{Model: rec.Model, unit: u, raw: raw, original: M()}
}
