package models

import (
	"context"
	"fmt"
	"reflect"

	"app/internal/sqltext"
)

// The functions below read the related rows of many records with one query, in place of one query for each record in a loop. They do
// not check a team: take the IDs from records that the caller may see. Without IDs they send no query.

// Related reads the models with the IDs, by ID: the services of a list of parts. An ID without a row is not in the map.
func Related[T Model](ctx context.Context, ids []int64) (map[int64]*T, error) {
	out := make(map[int64]*T, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	list, err := List[T](ctx, "", "id=ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		id, err := keyOf(m, "id")
		if err != nil {
			return nil, err
		}
		out[id] = m
	}
	return out, nil
}

// RelatedMany reads the models whose column has one of the IDs, by that ID: the environments of a list of projects by "project_id".
// Each list has the order of the query.
func RelatedMany[T Model](ctx context.Context, order, column sqltext.SQL, ids []int64) (map[int64][]*T, error) {
	out := make(map[int64][]*T, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	list, err := List[T](ctx, order, column+"=ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		id, err := keyOf(m, string(column))
		if err != nil {
			return nil, err
		}
		out[id] = append(out[id], m)
	}
	return out, nil
}

// keyOf is the value of an ID column. The query matched it, so it is not NULL.
func keyOf(m any, column string) (int64, error) {
	v := reflect.ValueOf(m).Elem()
	if index, known := fieldsOf(v.Type()).index[column]; known {
		if field := reflect.Indirect(v.FieldByIndex(index)); field.Kind() == reflect.Int64 {
			return field.Int(), nil
		}
	}
	return 0, fmt.Errorf("%s has no ID column %q", v.Type(), column)
}
