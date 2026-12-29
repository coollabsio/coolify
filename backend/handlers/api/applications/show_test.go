package applications

import (
	"net/url"
	"strings"
	"testing"
)

func TestApplicationFilterValidation(t *testing.T) {
	fields := url.Values{"name": {strings.Repeat("界", 255)}, "status": {"  running  "}, "tag[]": {"app"}}
	errs := validate(fields)
	if len(errs) != 1 || len(errs["tag"]) != 1 || fields.Get("status") != "running" {
		t.Fatal("invalid tag or query normalization")
	}
	fields.Set("name", strings.Repeat("界", 256))
	if len(validate(fields)["name"]) != 1 {
		t.Fatal("oversized Unicode name accepted")
	}
}
