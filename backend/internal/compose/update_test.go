package compose

import "testing"

func TestUpdateComposeAddsAPartThatIsNotInTheDocument(t *testing.T) {
	for name, c := range map[string]struct{ raw, want string }{
		"no services":        {"version: '3'\n", "version: '3'\nservices:\n  data:\n    image: 'mysql:8'\n"},
		"services is a text": {"services: none\n", "services:\n  data:\n    image: 'mysql:8'\n"},
		"another service":    {"services:\n  web:\n    image: nginx\n", "services:\n  web:\n    image: nginx\n  data:\n    image: 'mysql:8'\n"},
		"no options":         {"services:\n  data: null\n", "services:\n  data:\n    image: 'mysql:8'\n"},
	} {
		t.Run(name, func(t *testing.T) {
			image := "mysql:8"
			service := &Service{Resource: Resource{ComposeRaw: c.raw}}
			if err := UpdateCompose(service, &Part{Name: "data", Image: &image, IsDatabase: true}); err != nil {
				t.Fatal(err)
			}
			if service.ComposeRaw != c.want {
				t.Errorf("got\n%swant\n%s", service.ComposeRaw, c.want)
			}
		})
	}
}
