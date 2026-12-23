package apipage

import (
	"reflect"
	"testing"
)

func TestPagination(t *testing.T) {
	for _, tc := range []struct {
		query         string
		limit, offset int64
	}{
		{"", 0, 0},
		{"page=&per_page=", 0, 0},
		{"page=3", 50, 100},
		{"per_page=10", 10, 0},
		{"page=0&page=3&per_page=2", 2, 4},
		{"page=92233720368547759&per_page=100", 100, 9223372036854775800},
	} {
		limit, offset, failure := Pagination(tc.query)
		if failure != nil || limit != tc.limit || offset != tc.offset {
			t.Errorf("query %q returned %d, %d, %v", tc.query, limit, offset, failure)
		}
	}
}

func TestValidation(t *testing.T) {
	for _, tc := range []struct {
		query  string
		errors map[string][]string
	}{
		{"page=0&per_page=101", map[string][]string{"page": {"The page field must be at least 1."}, "per_page": {"The per page field must not be greater than 100."}}},
		{"per_page=3.2", map[string][]string{"per_page": {"The per page field must be an integer."}}},
		{"page=01", map[string][]string{"page": {"The page field must be an integer."}}},
		{"page=92233720368547760", map[string][]string{"page": {"The page field must not be greater than 92233720368547759."}}},
		{"per_page[]=3", map[string][]string{"per_page": {"The per page field must be an integer."}}},
	} {
		_, _, failure := Pagination(tc.query)
		if failure == nil || !reflect.DeepEqual(failure.Errors, tc.errors) {
			t.Errorf("query %q returned %v", tc.query, failure)
		}
	}
}

func TestAlwaysPaginated(t *testing.T) {
	for _, tc := range []struct {
		query         string
		limit, offset int64
	}{
		{"", 20, 0},
		{"page=2", 20, 20},
		{"per_page=5&page=3", 5, 10},
	} {
		limit, offset, invalid := WithDefault(tc.query, 20)
		if invalid != nil || limit != tc.limit || offset != tc.offset {
			t.Errorf("%q returned %d %d %v", tc.query, limit, offset, invalid)
		}
	}
}
