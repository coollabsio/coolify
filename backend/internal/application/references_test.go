package application

import "testing"

func TestExposedPort(t *testing.T) {
	for dockerfile, want := range map[string]string{
		"FROM scratch\nEXPOSE 8723\n":                          "8723",
		"FROM scratch\nexpose 8723\n":                          "8723",
		"FROM scratch\n  ExPoSe\t8723/tcp 9000\nEXPOSE 8080\n": "8723",
		"FROM scratch\n":                                       "80",
	} {
		if got := ExposedPort(dockerfile); got != want {
			t.Errorf("ExposedPort(%q) = %q, want %q", dockerfile, got, want)
		}
	}
}
