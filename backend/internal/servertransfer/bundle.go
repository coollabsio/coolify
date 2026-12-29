package servertransfer

import (
	"app/internal/apiwrite"
	"app/internal/phpvalue"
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

// objects are the items of a decoded list that are objects themselves.
func objects(value any) []*apiwrite.Map {
	list := []*apiwrite.Map{}
	for _, item := range phpvalue.ArrayItems(value) {
		if m, ok := item.(*apiwrite.Map); ok && m != nil {
			list = append(list, m)
		}
	}
	return list
}

// unique keeps the first row of each id. All rows are of one kind.
func unique[T any](rows []*T, id func(*T) int64) []*T {
	list, seen := []*T{}, map[int64]bool{}
	for _, row := range rows {
		if !seen[id(row)] {
			seen[id(row)] = true
			list = append(list, row)
		}
	}
	return list
}
