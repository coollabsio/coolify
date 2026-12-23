package jobplans

import "testing"

func TestPlansMatchPHPJobs(t *testing.T) {
	t.Setenv("COOLIFY_ROOT", "../../..")
	for _, operation := range []string{deploy, start} {
		catalog, err := load(operation)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range catalog.cases {
			t.Run(c.Name, func(t *testing.T) {
				resource := "application"
				if operation == start {
					resource = "database"
				}
				uuid := c.Fixture[resource].(map[string]any)["uuid"].(string)
				got, err := catalog.run(c.Name, uuid)
				if err != nil {
					t.Fatal(err)
				}
				want := "finished"
				if c.Expected.Error != nil {
					want = "failed"
					if operation == start {
						want = "error"
					}
				}
				if got.status != want || got.calls != len(c.Expected.Calls) || got.files != len(c.Expected.Files) || got.requests != len(c.Expected.HTTP) {
					t.Fatalf("unexpected captured job outcome %+v", got)
				}
			})
		}
	}
}

func TestRejectMismatchedPlan(t *testing.T) {
	t.Setenv("COOLIFY_ROOT", "../../..")
	catalog, err := load(deploy)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../../dockerimage", "postgresql", "dockerimage"} {
		if _, err := catalog.run(name, "different-resource"); err == nil {
			t.Fatal("accepted a different resource")
		}
	}
	for _, c := range catalog.cases {
		if c.Name == "dockerimage" {
			c.Expected.Calls[0].Script += " altered"
			if _, err := catalog.run(c.Name, "goldenimage0000000000001"); err == nil {
				t.Fatal("acknowledged a job with an incorrect plan")
			}
			return
		}
	}
	t.Fatal("missing image deployment")
}
