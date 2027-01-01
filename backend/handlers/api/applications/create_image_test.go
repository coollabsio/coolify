package applications

import (
	"strings"
	"testing"

	"app/internal/apiwrite"
)

func TestNormalizeImage(t *testing.T) {
	const image = "localhost:5000/testbench"
	hash := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, tag, wantName, wantTag string
	}{
		{image + ":1.27", "1.28", "", ""},
		{image + "@sha256:" + hash, "1.28", "", ""},
		{"nginx:latest", "0", "", ""},
		{image, "0", image, "0"},
		{image, "1.28", image, "1.28"},
		{image + "@sha256:" + hash, "", image + "@sha256", hash},
	} {
		in := apiwrite.Input{Map: apiwrite.M("docker_registry_image_name", tc.name, "docker_registry_image_tag", tc.tag)}
		err := normalizeImage(in)
		if tc.wantName == "" {
			if err == nil {
				t.Errorf("accepted %s with separate tag %s", tc.name, tc.tag)
			}
			continue
		}
		if err != nil || in.Text("docker_registry_image_name") != tc.wantName || in.Text("docker_registry_image_tag") != tc.wantTag {
			t.Errorf("unexpected result for %s with tag %s: %v, %v", tc.name, tc.tag, in.Map, err)
		}
	}
}
