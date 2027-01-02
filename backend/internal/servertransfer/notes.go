package servertransfer

import (
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/servers"
	"app/internal/sqltext"
	"app/models"
)

// source is a system-wide Git source with the applications that use it.
type source struct {
	kind, uuid, name string
	applications     []string
}

// systemSources are the system-wide Git sources of the applications of the
// server, the GitHub Apps first.
func systemSources(u *apiwrite.Unit, resources []servers.Resource) ([]*source, error) {
	list, seen := map[string][]*source{}, map[int64]bool{}
	for _, resource := range resources {
		if resource.Kind != "application" || seen[resource.ID] {
			continue
		}
		seen[resource.ID] = true
		application, err := models.Load[models.Application](u.Ctx, "id=$1", resource.ID)
		if err != nil {
			return nil, err
		}
		kind := map[string]string{`App\Models\GithubApp`: "github", `App\Models\GitlabApp`: "gitlab"}[phpvalue.OrEmpty(application.SourceType)]
		if kind == "" || application.SourceID == nil {
			continue
		}
		origin, err := u.Load(kind+"_app", "id=$1", *application.SourceID)
		if err != nil {
			return nil, err
		}
		if origin == nil || !apiwrite.Bool(origin.Get("is_system_wide")) {
			continue
		}
		i := slices.IndexFunc(list[kind], func(s *source) bool { return s.uuid == origin.UUID() })
		if i < 0 {
			i = len(list[kind])
			list[kind] = append(list[kind], &source{kind: kind, uuid: origin.UUID(), name: origin.Text("name")})
		}
		list[kind][i].applications = append(list[kind][i].applications, application.Name)
	}
	return append(list["github"], list["gitlab"]...), nil
}

func (s *source) note() string {
	label := map[string]string{"github": "GitHub App", "gitlab": "GitLab App"}[s.kind]
	return fmt.Sprintf("NOTE: the system-wide %s '%s' of this instance is not transferred, and the target has no matching one. "+
		"These applications need a new git source on the target: %s. The finish list on the target shows them.", label, s.name, strings.Join(s.applications, ", "))
}

// sharedProjectNotes has one note for every project that also has resources on
// other servers, because the transfer splits it.
func sharedProjectNotes(u *apiwrite.Unit, resources []servers.Resource) ([]string, error) {
	kinds := slices.Concat([]string{"application", "service"}, apiwrite.Databases)
	parts, keys := []sqltext.SQL{}, []string{}
	for _, kind := range kinds {
		parts = append(parts, "SELECT '"+sqltext.Name(kind)+"|'||id AS key,environment_id FROM "+sqltext.Name(apiwrite.ModelOf(kind).Table)+" WHERE deleted_at IS NULL")
	}
	for _, resource := range resources {
		keys = append(keys, fmt.Sprintf("%s|%d", resource.Kind, resource.ID))
	}
	rows, err := u.Tx.QueryContext(u.Ctx, `WITH resources AS (`+sqltext.Join(parts, " UNION ALL ")+`)
 SELECT p.name,COUNT(*) FROM resources r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE NOT r.key=ANY($1) AND p.id IN (SELECT e.project_id FROM resources r JOIN environments e ON e.id=r.environment_id WHERE r.key=ANY($1))
 GROUP BY p.id,p.name ORDER BY p.name`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notes := []string{}
	for rows.Next() {
		var name string
		var count int
		if err := rows.Scan(&name, &count); err != nil {
			return nil, err
		}
		word := "resources"
		if count == 1 {
			word = "resource"
		}
		notes = append(notes, fmt.Sprintf("NOTE: project '%s' also has %d %s on other servers. They stay on this instance; only the resources of this server are transferred.", name, count, word))
	}
	return notes, rows.Err()
}
