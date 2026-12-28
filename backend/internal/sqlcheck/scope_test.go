package sqlcheck

import (
	"go/ast"
	"go/constant"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// requestPackages answer requests with a UUID that the caller chose.
var requestPackages = []string{"handlers/", "internal/mcp/", "internal/webaction/"}

// acrossTeams are the reads by UUID without a team, by file and table, each with the reason. Prefer models.LoadOwned.
var acrossTeams = map[string]string{
	"handlers/api/databases/backups.go s3_storages":                   "the 422 answer of PHP. backupschedules.Requested then reads the storage in the team",
	"handlers/api/servers/sentinel.go servers":                        "the UUID comes from the encrypted token of the server",
	"handlers/web/backups/import.go service_databases":                "only selects the kind of page. openImport then checks the team",
	"handlers/web/dashboard/vulnerabilities.go servers":               "a resource of the team can be on a server of another team",
	"handlers/web/realtime/realtime.go application_deployment_queues": "a user listens in each of their teams. opensTeam checks the membership",
	"handlers/web/servers/transfer_finish.go github_apps":             "the UUID comes from the saved checklist of the opened server. The app can be system-wide",
	"handlers/web/auth/invitations.go team_invitations":               "an invitation is for a user outside the team. ownInvitation checks the user",
	"internal/mcp/deployments.go application_deployment_queues":       "reads the team, and then compares it with the team of the token",
	"internal/webaction/activity.go services":                         "reads the team, and then compares it with the team of the activity",
	"internal/webaction/activity.go servers":                          "reads the team, and then compares it with the team of the activity",
}

var (
	byUUID    = regexp.MustCompile(`uuid\s*(=|IN)\s*(ANY\s*)?\(?\s*\$\d`)
	inScope   = regexp.MustCompile(`\bteam_id\s*(=|IN\b)|\bid\s*=\s*\$\d|_id\s*=\s*\$\d`)
	fromTable = regexp.MustCompile(`(?:FROM|UPDATE)\s+"?(\w+)`)
)

// A read by the UUID of a request must name the team, or a parent record that the caller already checked. The check sees only fixed
// SQL, as TestFixedSQLMatchesTheSchema.
func TestReadsByUUIDHaveATeam(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	c, err := collect(root)
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, s := range c.found {
		file, _ := filepath.Rel(root, s.at.Filename)
		if !byUUID.MatchString(s.text) || inScope.MatchString(s.text) || !inRequestPackage(file) {
			continue
		}
		table := fromTable.FindStringSubmatch(s.text)
		if table == nil {
			t.Errorf("%s:%d: no table found in %s", file, s.at.Line, s.text)
			continue
		}
		key := file + " " + table[1]
		used[key] = true
		if acrossTeams[key] == "" {
			t.Errorf("%s:%d reads %s by UUID without a team. Use models.LoadOwned, or add %q to acrossTeams with the reason.\n%s",
				file, s.at.Line, table[1], key, s.text)
		}
	}
	for key := range acrossTeams {
		if !used[key] {
			t.Errorf("remove %q from acrossTeams: no such read", key)
		}
	}
}

var byHand = regexp.MustCompile(`\bteam_id\s*=\s*\$\d`)

// A model with a TeamCondition is the only place with the SQL path to its team. A read in one team uses models.LoadOwned and the
// functions next to it.
func TestTeamConditionsAreNotWrittenByHand(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	c, err := collect(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range c.packages {
		p.calls(func(call *ast.CallExpr) {
			key, name := p.callee(call)
			function, _ := key.(string)
			instance, generic := p.Instances[name]
			if modelSinks[function] == "" || strings.HasSuffix(function, "Owned") || !generic || c.teamCondition(instance.TypeArgs.At(0)) == "" {
				return
			}
			for _, argument := range call.Args {
				ast.Inspect(argument, func(n ast.Node) bool {
					e, ok := n.(ast.Expr)
					if !ok {
						return true
					}
					value := p.Types[e].Value
					if value == nil || value.Kind() != constant.String {
						return true
					}
					if text := constant.StringVal(value); byHand.MatchString(text) {
						at := c.files.Position(call.Pos())
						file, _ := filepath.Rel(root, at.Filename)
						t.Errorf("%s:%d: use %sOwned, and not a team in the condition %q", file, at.Line, name.Name, text)
					}
					return false
				})
			}
		})
	}
}

func inRequestPackage(file string) bool {
	for _, prefix := range requestPackages {
		if strings.HasPrefix(file, prefix) {
			return true
		}
	}
	return false
}
