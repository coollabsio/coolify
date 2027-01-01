package clusterapps

import (
	"regexp"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

var sharedReference = regexp.MustCompile(`\{\{\s*(project|environment)\.`)

// moveProps gives the `operations` prop of the Resource Operations page of a cluster
// application, database, or stack: the projects and environments of its team, the shared
// variables its variables reference, and the URLs of clone and move. workload is nil for a stack.
// It returns nil when the user may not update the resource.
//
// This is the function that part M8 calls as moveProps(p.frame, p.workload, nil) or
// moveProps(p.frame, nil, p.stack); the page returns it as sectionProps.operations.
func moveProps(f *frame, workloadRow *models.NodeWorkload, stack *models.NodeStack) (any, error) {
	var allowed bool
	var err error
	if stack != nil {
		allowed, err = clusternode.AllowsStack(f.unit.Ctx, f.access, clusternode.Write, stack.ID)
	} else if workloadRow != nil {
		allowed, err = clusternode.AllowsWorkload(f.unit.Ctx, f.access, clusternode.Write, workloadRow.ID)
	}
	if err != nil || !allowed {
		return nil, err
	}
	kind := "application"
	var team int64
	var projectID, environmentID int64
	var uuid, key, routeType string
	hasGit := false
	if stack != nil {
		kind, team, projectID, environmentID = "stack", stack.TeamID, valueOrZero(stack.ProjectID), valueOrZero(stack.EnvironmentID)
		uuid, key, routeType, hasGit = stack.UUID, "stack_uuid", "cluster-stack", phpvalue.OrEmpty(stack.GitRepository) != ""
	} else {
		if workload.IsDatabase(workloadRow) {
			kind = "database"
		}
		team, projectID, environmentID = workloadRow.TeamID, valueOrZero(workloadRow.ProjectID), valueOrZero(workloadRow.EnvironmentID)
		uuid, key, routeType = workloadRow.UUID, "workload_uuid", "cluster-application"
	}
	references, err := moveEnvironmentReferences(f.unit, workloadRow, stack)
	if err != nil {
		return nil, err
	}
	projects, err := moveProjects(f, team)
	if err != nil {
		return nil, err
	}
	params := []string{"project_uuid", f.project.UUID, "environment_uuid", f.environment.UUID, key, uuid}
	urls := inertia.P(
		"clone", f.Path("project."+routeType+".resource-operations.clone", params...),
		"move", f.Path("project."+routeType+".resource-operations.move", params...),
	)
	return inertia.P(
		"kind", kind,
		"hasGitSource", hasGit,
		"projectId", projectID,
		"environmentId", environmentID,
		"environmentReferences", references,
		"projects", projects,
		"urls", urls,
	), nil
}

// pageMoveProps is moveProps for the page of an application or database (part M8).
func (p *page) moveProps() (any, error) { return moveProps(&p.frame, p.workload, nil) }

// stackMoveProps is moveProps for the page of a stack (part M8).
func (p *stackPage) moveProps() (any, error) { return moveProps(&p.frame, nil, p.stack) }

func valueOrZero(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func moveEnvironmentReferences(u *apiwrite.Unit, workloadRow *models.NodeWorkload, stack *models.NodeStack) ([]string, error) {
	workloads := []*models.NodeWorkload{}
	if stack != nil {
		list, err := models.List[models.NodeWorkload](u.Ctx, "id", "node_stack_id=$1", stack.ID)
		if err != nil {
			return nil, err
		}
		workloads = list
	} else if workloadRow != nil {
		workloads = []*models.NodeWorkload{workloadRow}
	}
	keys := []string{}
	add := func(variable *models.EnvironmentVariable) error {
		if variable == nil {
			return nil
		}
		value, err := envvars.Value(u, variable)
		if err != nil {
			return err
		}
		if sharedReference.MatchString(phpvalue.OrEmpty(value)) && !containsString(keys, variable.Key) {
			keys = append(keys, variable.Key)
		}
		return nil
	}
	for _, item := range workloads {
		for _, preview := range []bool{false, true} {
			rows, err := models.List[models.EnvironmentVariable](u.Ctx, "id",
				"resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3", `App\Models\NodeWorkload`, item.ID, preview)
			if err != nil {
				return nil, err
			}
			for _, variable := range rows {
				if err := add(variable); err != nil {
					return nil, err
				}
			}
		}
	}
	return keys, nil
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func moveProjects(f *frame, team int64) ([]inertia.Props, error) {
	projects, err := models.List[models.Project](f.unit.Ctx, "LOWER(name)", "team_id=$1", team)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, project := range projects {
		if !f.access.OpensProject(project.UUID) {
			continue
		}
		environments, err := models.List[models.Environment](f.unit.Ctx, "id", "project_id=$1", project.ID)
		if err != nil {
			return nil, err
		}
		rows := []inertia.Props{}
		for _, environment := range environments {
			if !f.access.OpensEnvironment(project.UUID, environment.UUID) {
				continue
			}
			rows = append(rows, inertia.P("id", environment.ID, "name", environment.Name))
		}
		out = append(out, inertia.P("id", project.ID, "name", project.Name, "environments", rows))
	}
	return out, nil
}

func moveError(c *webauth.Context, message string) (*webauth.Response, error) {
	return resources.Toasts(c, inertia.P(), resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(message)})
}

// MoveResource is POST project.cluster-application.resource-operations.move: it moves a cluster
// application or database to another environment of its team.
func MoveResource(c *webauth.Context) (*webauth.Response, error) {
	return within(c, c.Params["workload_uuid"], func(p *page) (*webauth.Response, error) {
		if !p.owns(c.Params) {
			return nil, webauth.Missing("NodeWorkload")
		}
		if p.workload.PreviewOfID != nil || p.workload.NodeStackID != nil {
			return nil, webauth.Missing("NodeWorkload")
		}
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("environmentId", "required|integer")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		environment, err := moveTargetEnvironment(p.unit, p.workload.TeamID, apiwrite.Int(in.Get("environmentId")))
		if err != nil {
			return nil, err
		}
		if environment == nil {
			return moveError(p.Context, "Environment not found.")
		}
		project, err := models.First[models.Project](p.unit.Ctx, "", "id=$1", environment.ProjectID)
		if err != nil {
			return nil, err
		}
		if project == nil || !p.access.Allows("write", project.UUID, environment.UUID, "") {
			return moveError(p.Context, "This action is unauthorized.")
		}
		if err := moveResourceToEnvironment(p.unit, p.workload, nil, project, environment); err != nil {
			return nil, err
		}
		if err := p.unit.Audit("ui.resource.moved", apiwrite.M(
			"team_id", p.workload.TeamID, "resource_uuid", p.workload.UUID, "resource_name", p.workload.Name,
			"resource_type", "NodeWorkload", "environment_id", environment.ID)); err != nil {
			return nil, err
		}
		url := p.Path("project.cluster-application.show",
			"project_uuid", project.UUID, "environment_uuid", environment.UUID, "workload_uuid", p.workload.UUID)
		return resources.Toasts(p.Context, inertia.P("redirect", url))
	})
}

// MoveStack is POST project.cluster-stack.resource-operations.move: it moves a stack with its
// services to another environment of its team.
func MoveStack(c *webauth.Context) (*webauth.Response, error) {
	return withinStack(c, c.Params["stack_uuid"], func(p *stackPage) (*webauth.Response, error) {
		if !p.owns(c.Params) {
			return nil, webauth.Missing("NodeStack")
		}
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("environmentId", "required|integer")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		environment, err := moveTargetEnvironment(p.unit, p.stack.TeamID, apiwrite.Int(in.Get("environmentId")))
		if err != nil {
			return nil, err
		}
		if environment == nil {
			return moveError(p.Context, "Environment not found.")
		}
		project, err := models.First[models.Project](p.unit.Ctx, "", "id=$1", environment.ProjectID)
		if err != nil {
			return nil, err
		}
		if project == nil || !p.access.Allows("write", project.UUID, environment.UUID, "") {
			return moveError(p.Context, "This action is unauthorized.")
		}
		if err := moveResourceToEnvironment(p.unit, nil, p.stack, project, environment); err != nil {
			return nil, err
		}
		if err := p.unit.Audit("ui.resource.moved", apiwrite.M(
			"team_id", p.stack.TeamID, "resource_uuid", p.stack.UUID, "resource_name", p.stack.Name,
			"resource_type", "NodeStack", "environment_id", environment.ID)); err != nil {
			return nil, err
		}
		url := p.Path("project.cluster-stack.show",
			"project_uuid", project.UUID, "environment_uuid", environment.UUID, "stack_uuid", p.stack.UUID)
		return resources.Toasts(p.Context, inertia.P("redirect", url))
	})
}

func moveTargetEnvironment(u *apiwrite.Unit, team, id int64) (*models.Environment, error) {
	if id == 0 {
		return nil, nil
	}
	return models.First[models.Environment](u.Ctx, "",
		"id=$1 AND project_id IN (SELECT id FROM projects WHERE team_id=$2)", id, team)
}

func moveResourceToEnvironment(u *apiwrite.Unit, workloadRow *models.NodeWorkload, stack *models.NodeStack, project *models.Project, environment *models.Environment) error {
	values := apiwrite.M("project_id", project.ID, "environment_id", environment.ID)
	if workloadRow != nil {
		locked, err := models.Lock[models.NodeWorkload](u.Ctx, workloadRow.ID)
		if err != nil || locked == nil {
			return err
		}
		if err := models.Update(u.Ctx, locked, values); err != nil {
			return err
		}
		previews, err := models.List[models.NodeWorkload](u.Ctx, "id", "preview_of_id=$1", locked.ID)
		if err != nil {
			return err
		}
		for _, preview := range previews {
			if err := models.Update(u.Ctx, preview, values); err != nil {
				return err
			}
		}
		return nil
	}
	locked, err := models.Lock[models.NodeStack](u.Ctx, stack.ID)
	if err != nil || locked == nil {
		return err
	}
	if err := models.Update(u.Ctx, locked, values); err != nil {
		return err
	}
	services, err := models.List[models.NodeWorkload](u.Ctx, "id", "node_stack_id=$1", locked.ID)
	if err != nil {
		return err
	}
	for _, service := range services {
		if err := models.Update(u.Ctx, service, values); err != nil {
			return err
		}
	}
	return nil
}
