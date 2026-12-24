package servertransfer

import (
	"slices"

	"app/internal/apiwrite"
)

// stop carries an error through the export and the import, which read and write
// hundreds of records.
type stop struct{ error }

func must[T any](value T, err error) T {
	if err != nil {
		panic(stop{err})
	}
	return value
}

func check1(err error) {
	if err != nil {
		panic(stop{err})
	}
}

// caught turns the panic of must into the error of the function.
func caught(err *error) {
	switch failure := recover().(type) {
	case nil:
	case stop:
		*err = failure.error
	default:
		panic(failure)
	}
}

// atomic is DB::transaction() for code that uses must.
func atomic(u *apiwrite.Unit, fn func()) {
	check1(u.InTransaction(func() (err error) {
		defer caught(&err)
		fn()
		return nil
	}))
}

// wrap is ServerTransferBundle::wrap().
func wrap(u *apiwrite.Unit, version string, payload *apiwrite.Map) *apiwrite.Map {
	bundle := apiwrite.M("schema_version", int64(SchemaVersion), "coolify_version", version, "exported_at", u.Now().Format(isoTime), "export_id", must(apiwrite.NewPublicID()))
	for _, key := range payload.Keys() {
		bundle.Set(key, payload.Get(key))
	}
	return bundle
}

// at is data_get() for a path of object keys and list indexes.
func at(value any, path ...string) any {
	for _, key := range path {
		m, _ := value.(*apiwrite.Map)
		if m == nil {
			return nil
		}
		value = m.Get(key)
	}
	return value
}

// objects are the items of a decoded list that are objects themselves.
func objects(value any) []*apiwrite.Map {
	list := []*apiwrite.Map{}
	for _, item := range Values(value) {
		if m, ok := item.(*apiwrite.Map); ok && m != nil {
			list = append(list, m)
		}
	}
	return list
}

func text1(value any) string { return apiwrite.String(value) }

func filled(value any) bool { return !apiwrite.Blank(value) }

// unique keeps the first record of each id.
func unique(records []*apiwrite.Record) []*apiwrite.Record {
	list := []*apiwrite.Record{}
	for _, record := range records {
		if !slices.ContainsFunc(list, func(r *apiwrite.Record) bool { return r.Model.Type == record.Model.Type && r.ID() == record.ID() }) {
			list = append(list, record)
		}
	}
	return list
}
