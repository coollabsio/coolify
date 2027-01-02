package resources

import (
	"testing"

	"app/internal/inertia"
	"app/internal/webauth"
	"app/models"
)

func TestConfigLinkHidesRepositoryWithoutEnvironmentAccess(t *testing.T) {
	repo, branch := "private/repo", "release"
	p := &Page{Access: &webauth.Access{}, linkLoaded: true, link: &models.EnvironmentConfigLink{Mode: "git", Repository: &repo, Branch: &branch, FilePath: "private/file.json"}}
	link, err := p.ConfigLink()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"branch", "filePath", "repository", "commit", "url"} {
		if link.(inertia.Props).Get(key) != nil {
			t.Errorf("exposed %s", key)
		}
	}
	file, err := p.configFile(nil)
	if err != nil {
		t.Fatal(err)
	}
	if file.Get("readonly") != true || file.Get("readonlyBranch") != nil {
		t.Error("expected read-only settings without the branch")
	}
}
