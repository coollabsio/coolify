package deployment

import (
	"strings"
	"testing"
)

func TestDockerfileStages(t *testing.T) {
	input := "FROM base AS build\nRUN <<EOF\nfrom app import x\nEOF\nFROM \\\n  base AS final\nCOPY --from=build /app /app"
	expected := "FROM base AS build\nARG BUILD_ID\nRUN <<EOF\nfrom app import x\nEOF\nFROM \\\n  base AS final\nARG BUILD_ID\nCOPY --from=build /app /app"
	if got := injectDockerfileArgs(input, []string{"ARG BUILD_ID"}); got != expected {
		t.Errorf("unexpected ARG placement: %q", got)
	}
}

func TestDockerfileBuildOptions(t *testing.T) {
	for _, options := range []string{"--network host", "--pull=1", "--cache-from --pull", "--build-arg=", "--label 'bad", "--label {{UNKNOWN}}", "--label test\x01", strings.Repeat("x", 2001)} {
		if _, err := dockerBuildOptions(options, "main", "app", "commit"); err == nil {
			t.Errorf("accepted invalid option %q", options[:min(24, len(options))])
		}
	}
	got, err := dockerBuildOptions("--pull=false --label \"branch={{COOLIFY_BRANCH}}\" --cache-to 'type=inline'", "user's-branch", "app", "commit")
	if err != nil || got != " '--pull=false' '--label=branch=user'\\''s-branch' '--cache-to=type=inline'" {
		t.Errorf("incorrect shell quoting: %q, %v", got, err)
	}
}
