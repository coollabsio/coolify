package application

import "testing"

func TestASecretSettingHasNoValueInTheSnapshot(t *testing.T) {
	for value, want := range map[any]string{"Sup3rSecret": "Hidden", "": "-", nil: "-"} {
		i, err := newItem("http_basic_auth_password", "Password", value, forRedeploy)
		if err != nil {
			t.Fatal(err)
		}
		if i, err = i.secret(); err != nil || i.display != want || i.full != nil {
			t.Errorf("%v: %q %v %v", value, i.display, i.full, err)
		}
	}
}
