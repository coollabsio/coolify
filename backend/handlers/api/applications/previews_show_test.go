package applications

import (
	"encoding/json"
	"testing"
)

func TestComposeDomainNamesAndOrder(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{`{"web":{"domain":"https://example.test","redirect":"www","internal":"private"},"api":{"domain":""}}`, `[{"name":"web","domain":"https://example.test","redirect":"www"},{"name":"api","domain":null,"redirect":null}]`},
		{`[{"domain":"example.test"}]`, `[{"name":"0","domain":"example.test","redirect":null}]`},
		{`{}`, `[]`},
		{`{bad`, `null`},
		{`"unused"`, `null`},
	} {
		got, err := json.Marshal(previewComposeDomains(c.raw))
		if err != nil || string(got) != c.want {
			t.Errorf("want %s, got %s (%v)", c.want, got, err)
		}
	}
}
