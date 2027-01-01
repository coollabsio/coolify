package tags

import (
	"database/sql"
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/logos"
	"app/internal/nodebuild"
	"app/internal/nodestack"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/internal/workload"
	"app/models"
)

// clusterRows are the cluster applications, databases and stacks of the tag page.
func clusterRows(c *webauth.Context, t *tag) (rows []inertia.Props, applications int, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		workloads, stacks, err := nodestack.Tagged(u.Ctx, c.Team.ID, t.id)
		if err != nil {
			return err
		}
		applications = len(workloads)
		add := func(environment *int64, uuid, name, description, icon, route, parameter string, logo any) error {
			href, context := "#", "/"
			if environment != nil {
				place, err := models.First[models.Environment](u.Ctx, "", "id=$1", *environment)
				if err != nil {
					return err
				}
				if place != nil {
					project, err := models.FirstOwned[models.Project](u.Ctx, c.Team.ID, "", "id=$2", place.ProjectID)
					if err != nil {
						return err
					}
					if project != nil {
						href = c.RouteURL(route, "project_uuid", project.UUID, "environment_uuid", place.UUID, parameter, uuid)
						context = project.Name + "/" + place.Name
					}
				}
			}
			rows = append(rows, inertia.P("uuid", uuid, "name", name, "href", href, "context", context, "description", description, "logo", logo, "icon", icon))
			return nil
		}
		for _, w := range workloads {
			description, logo := "Cluster application", any(nil)
			if workload.IsDatabase(w) {
				description, logo = "Cluster database", logos.ClusterDatabase(c, *w.DatabaseType)
			}
			if err := add(w.EnvironmentID, w.UUID, w.Name, description, "cluster", "project.cluster-application.show", "workload_uuid", logo); err != nil {
				return err
			}
		}
		for _, stack := range stacks {
			if err := add(stack.EnvironmentID, stack.UUID, stack.Name, "Cluster stack", "layers", "project.cluster-stack.show", "stack_uuid", nil); err != nil {
				return err
			}
		}
		return nil
	})
	return rows, applications, err
}

// clusterDeployments adds the queued and running deployments of the cluster resources with the tag.
func clusterDeployments(c *webauth.Context, t *tag, add func(id int64, name, server *string, status string, url *string)) error {
	enabled, err := clusternode.Enabled(c.Acting().Context(c))
	if err != nil || !enabled {
		return err
	}
	return webshell.Rows(c, `SELECT o.id,o.uuid,o.status,n.name,w.uuid,w.name,COALESCE(s.uuid,''),COALESCE(s.name,''),e.uuid,p.uuid
 FROM node_operations o JOIN node_workloads w ON w.id=o.node_workload_id LEFT JOIN node_stacks s ON s.id=w.node_stack_id LEFT JOIN nodes n ON n.id=o.node_id
 JOIN environments e ON e.id=COALESCE(s.environment_id,w.environment_id) JOIN projects p ON p.id=e.project_id
 WHERE w.team_id=$1 AND w.preview_of_id IS NULL AND o.command_type='workload.deploy.v1' AND o.status IN ('queued','dispatched','running','verifying')
 AND (w.id IN (SELECT taggable_id FROM taggables WHERE tag_id=$2 AND taggable_type='App\Models\NodeWorkload')
 OR s.id IN (SELECT taggable_id FROM taggables WHERE tag_id=$2 AND taggable_type='App\Models\NodeStack')) ORDER BY o.id`, func(rows *sql.Rows) error {
		var id int64
		var uuid, status, workloadUUID, name, stackUUID, stackName, environment, project string
		var server *string
		if err := rows.Scan(&id, &uuid, &status, &server, &workloadUUID, &name, &stackUUID, &stackName, &environment, &project); err != nil {
			return err
		}
		url := c.RouteURL("project.cluster-application.deployment.show", "project_uuid", project, "environment_uuid", environment, "workload_uuid", workloadUUID, "deployment_uuid", uuid)
		if stackUUID != "" {
			name = stackName + " / " + name
			url = c.RouteURL("project.cluster-stack.deployments", "project_uuid", project, "environment_uuid", environment, "stack_uuid", stackUUID)
		}
		if status == "running" || status == "verifying" {
			status = "in_progress"
		} else {
			status = "queued"
		}
		if server == nil {
			server = new("-")
		}
		add(id, &name, server, status, &url)
		return nil
	}, c.Team.ID, t.id)
}

// clusterDeploy is the cluster part of "Redeploy all".
type clusterDeploy struct {
	access    *webauth.Access
	workloads []*models.NodeWorkload
	stacks    []*models.NodeStack
}

// clusterTargets checks the level "deploy" on each resource, before the first one deploys.
func clusterTargets(c *webauth.Context, t *tag) (*clusterDeploy, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	d := &clusterDeploy{access: access}
	return d, c.Write(func(u *apiwrite.Unit) error {
		var err error
		if d.workloads, d.stacks, err = nodestack.TaggedTargets(u.Ctx, c.Team.ID, t.id); err != nil {
			return err
		}
		for _, w := range d.workloads {
			if allowed, err := clusternode.AllowsWorkload(u.Ctx, access, clusternode.Deploy, w.ID); err != nil {
				return err
			} else if !allowed {
				return webauth.Forbidden
			}
		}
		for _, stack := range d.stacks {
			if allowed, err := clusternode.AllowsStack(u.Ctx, access, clusternode.Deploy, stack.ID); err != nil {
				return err
			} else if !allowed {
				return webauth.Forbidden
			}
		}
		return nil
	})
}

// deploy runs without a transaction, because a deployment asks the registry.
func (d *clusterDeploy) deploy(c *webauth.Context) (started bool, refused []string, err error) {
	done := func(name string, err error) error {
		refusal, ok := errors.AsType[*workload.Refusal](err)
		if ok {
			refused = append(refused, phpvalue.EscapeHTML(name+": "+refusal.Message))
			return nil
		}
		started = started || err == nil
		return err
	}
	for _, w := range d.workloads {
		_, err := nodebuild.Deploy(c, c.Acting(), clusternode.Link(), w, &c.User.ID)
		if err := done(w.Name, err); err != nil {
			return started, refused, err
		}
	}
	for _, stack := range d.stacks {
		err := c.Write(func(u *apiwrite.Unit) error {
			_, err := nodestack.Deploy(u, stack.ID, &c.User.ID)
			return err
		})
		if err := done(stack.Name, err); err != nil {
			return started, refused, err
		}
	}
	return started, refused, nil
}
