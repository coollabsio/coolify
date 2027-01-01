package deployments

import (
	"testing"

	"app/internal/apipage"
)

func TestDeploymentPagination(t *testing.T) {
	for _, c := range []struct {
		query         string
		history       bool
		limit, offset int64
		failure       string
	}{
		{"", true, 10, 0, ""},
		{"skip=2&take=3", true, 3, 2, ""},
		{"page=2&skip=-1&take=0", true, 10, 10, ""},
		{"page=&per_page=&take=0", true, 0, 0, "The take field must be at least 1."},
		{"page=01", true, 0, 0, "The page field must be an integer."},
		{"page=92233720368547760", true, 0, 0, "The page field must not be greater than 92233720368547759."},
		{"page=0&per_page=101", false, 0, 0, "The page field must be at least 1. (and 1 more error)"},
		{"skip=1", false, 0, 0, ""},
		{"page=3", false, 50, 100, ""},
		{"per_page[]=1", false, 0, 0, "The per page field must be an integer."},
	} {
		parser := apipage.Pagination
		if c.history {
			parser = apipage.DeploymentHistory
		}
		limit, offset, failure := parser(c.query)
		msg := ""
		if failure != nil {
			msg = failure.Message
		}
		if limit != c.limit || offset != c.offset || msg != c.failure {
			t.Errorf("%s: got limit=%d offset=%d %q", c.query, limit, offset, msg)
		}
	}
}
