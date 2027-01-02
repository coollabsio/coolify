package apiwrite

import "app/internal/sqltext"

// ListTrashed is List without the scope of soft deletes, like withTrashed().
func (u *Unit) ListTrashed(kind string, order, where sqltext.SQL, args ...any) ([]*Record, error) {
	all := *ModelOf(kind)
	all.SoftDeletes = false
	list, err := u.query(&all, where, " ORDER BY "+order, args)
	for _, rec := range list {
		rec.Model = ModelOf(kind)
	}
	return list, err
}
