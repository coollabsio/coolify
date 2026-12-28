package sqlcheck

import (
	"go/ast"
	"go/constant"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"app/internal/apiwrite"
)

// requestPackages answer requests with a UUID that the caller chose.
var requestPackages = []string{"handlers/", "internal/mcp/", "internal/webaction/"}

// acrossTeams are the reads by UUID without a team, by file and table, each with the reason. Prefer models.LoadOwned.
var acrossTeams = map[string]string{
	"handlers/api/credentials/oidc.go trusted_publishers":             "the caller has no team yet. The signed ID token must match the issuer, audience and claims of the publisher",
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

// recordsByHand are the reads of records with a team condition, by file and kind, each with the reason. Prefer models.LoadOwnedRecord.
var recordsByHand = map[string]string{
	"internal/accounts/purge.go server":                 "also reads the deleted servers",
	"internal/apiwrite/hooks_github_app.go private_key": "apiwrite cannot import the models",
}

// A model with a TeamCondition is the only place with the SQL path to its team. A read in one team uses models.LoadOwned and the
// functions next to it, or models.LoadOwnedRecord for a record.
func TestTeamConditionsAreNotWrittenByHand(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	c, err := collect(root)
	if err != nil {
		t.Fatal(err)
	}
	owned := map[string]bool{} // The kinds of records that belong to a team.
	for model, table := range c.tables {
		for _, kind := range apiwrite.Models() {
			if kind.Table == table && c.teamConditions[model] != "" {
				owned[kind.Type] = true
			}
		}
	}
	used := map[string]bool{}
	for _, p := range c.packages {
		p.calls(func(call *ast.CallExpr) {
			key, name := p.callee(call)
			if name == nil {
				return
			}
			texts := p.texts(call.Args)
			i := slices.IndexFunc(texts, byHand.MatchString)
			if i < 0 {
				return
			}
			at := c.files.Position(call.Pos())
			file, _ := filepath.Rel(root, at.Filename)
			if instance, generic := p.Instances[name]; generic {
				if function, _ := key.(string); modelSinks[function] != "" && c.teamCondition(instance.TypeArgs.At(0)) != "" {
					t.Errorf("%s:%d: use %sOwned, and not a team in the condition %q", file, at.Line, name.Name, texts[i])
				}
				return
			}
			// Any function with a kind and a condition: Unit.Load, Unit.List, and the functions that pass both on.
			for _, text := range texts {
				if !owned[text] {
					continue
				}
				entry := file + " " + text
				used[entry] = true
				if recordsByHand[entry] == "" {
					t.Errorf("%s:%d: use models.LoadOwnedRecord or models.ListOwnedRecords for the %s, and not a team in the condition %q", file, at.Line, text, texts[i])
				}
			}
		})
	}
	for entry := range recordsByHand {
		if !used[entry] {
			t.Errorf("remove %q from recordsByHand: no such read", entry)
		}
	}
}

// texts are the constant strings in the arguments of a call, without those of a call in an argument.
func (p *source) texts(arguments []ast.Expr) (out []string) {
	for _, argument := range arguments {
		ast.Inspect(argument, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr, *ast.FuncLit:
				return false
			case ast.Expr:
				if value := p.Types[n].Value; value != nil && value.Kind() == constant.String {
					out = append(out, constant.StringVal(value))
					return false
				}
			}
			return true
		})
	}
	return out
}

func inRequestPackage(file string) bool {
	for _, prefix := range requestPackages {
		if strings.HasPrefix(file, prefix) {
			return true
		}
	}
	return false
}
