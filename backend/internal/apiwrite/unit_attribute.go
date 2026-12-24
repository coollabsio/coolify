package apiwrite

// Attribute is $model->field with its accessor and cast. Unlike Get, it returns
// the error of a value that cannot be decrypted.
func (u *Unit) Attribute(rec *Record, field string) (any, error) {
	raw := rec.Raw(field)
	if fn := accessors[rec.Model.Type+"."+field]; fn != nil {
		return fn(u, rec, raw)
	}
	return rec.Model.read(u.Crypt, field, raw)
}
