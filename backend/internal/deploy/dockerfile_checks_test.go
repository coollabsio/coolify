package deploy

import "testing"

func TestStrictBuildWithInjectedArguments(t *testing.T) {
	for input, want := range map[string]string{
		"# check=error=true":                   "# check=skip=SecretsUsedInArgOrEnv;error=true",
		"# check=skip=StageNameCasing;error=1": "# check=skip=SecretsUsedInArgOrEnv,StageNameCasing;error=1",
		"# check=skip=all;error=true":          "# check=skip=all;error=true",
		"# check=error=false":                  "# check=error=false",
	} {
		got := afterStages([]string{input, "FROM alpine"}, []int{1}, []string{"ARG COOLIFY_BUILD_SECRETS_HASH"})
		if got[0] != want {
			t.Errorf("got %q, want %q", got[0], want)
		}
	}
}
