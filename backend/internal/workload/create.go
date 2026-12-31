package workload

import (
	"context"
	"errors"
	"log"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodeengine"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/models"
)

// Input is a new application or database. The IDs come from rows that the caller loaded with the team of the user.
type Input struct {
	EnvironmentID int64
	ClusterID     int64
	NodeID        *int64 // Nil selects a server.
	Image         string
	Name          string // Empty takes it from the image or from Build.
	// Engine makes a database. Image is optional then.
	Engine *nodeengine.Engine
	// Build is the source of an application that Coolify builds, instead of Image. The caller checked it.
	Build *Build
	// MayPlace tells whether the user may place resources on a Node, see clusternode.PlaceResource. Nil allows every Node, for a user
	// with write access to the whole team.
	MayPlace func(ctx context.Context, node int64) (bool, error)
}

// Build is a new application from source. It has no revision until its first build ends.
type Build struct {
	Columns       *apiwrite.Map // The source columns of node_workloads.
	DefaultName   string
	Architectures []string // Of the builders. Nil means that every server fits.
}

func (i Input) mayPlace(ctx context.Context, node int64) (bool, error) {
	if i.MayPlace == nil {
		return true, nil
	}
	return i.MayPlace(ctx, node)
}

// Create stores an application from a Docker image, or a database, and places it on a server. It stays stopped until Deploy.
//
// The caller checks that the user may create resources in the environment. Errors for the user are a *Refusal.
func Create(ctx context.Context, s *apiwrite.Service, link nodelink.Link, input Input) (*models.NodeWorkload, error) {
	var image string
	if input.Engine != nil && strings.TrimSpace(input.Image) == "" {
		input.Image = input.Engine.Image
	}
	if input.Build == nil {
		var err error
		if image, err = qualifiedImage(input.Image); err != nil {
			return nil, err
		}
	}
	name := strings.TrimSpace(input.Name)
	if name != "" {
		if err := checkName(name); err != nil {
			return nil, err
		}
	}
	var nodes []*models.Node
	var cluster *models.NodeCluster
	err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if cluster, _, err = target(u.Ctx, input); err != nil {
			return err
		}
		condition, args := "node_cluster_id=$1 AND is_usable AND is_reachable", []any{cluster.ID}
		if input.NodeID != nil {
			condition, args = condition+" AND id=$2", append(args, *input.NodeID)
		}
		nodes, err = models.List[models.Node](u.Ctx, "id", condition, args...)
		return err
	})
	if err != nil {
		return nil, err
	}

	var info imageInfo
	if input.Build != nil {
		info.architectures = input.Build.Architectures
	} else {
		info, err = inspectImage(ctx, s, image, nil)
	}
	switch {
	case errors.Is(err, errImageMissing):
		return nil, refuse("The image %s does not exist. Check its name and tag.", image)
	case errors.Is(err, errImagePrivate):
		// The user selects a registry credential in the settings of the application, before the first deployment.
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		// The server can reach a registry that Coolify cannot. The deployment tells when the image does not fit.
		log.Printf("workload: cannot read the architectures of an image: %v", err)
	}
	for _, node := range nodes {
		refreshStale(ctx, s, link, cluster, node)
	}

	var workload *models.NodeWorkload
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		cluster, environment, err := target(u.Ctx, input)
		if err != nil {
			return err
		}
		if cluster, err = models.Lock[models.NodeCluster](u.Ctx, cluster.ID); err != nil {
			return err
		}
		node, err := selectNode(u.Ctx, s.Crypt, cluster, input, info, u.Now())
		if err != nil {
			return err
		}
		if node, err = models.Lock[models.Node](u.Ctx, node.ID); err != nil {
			return err
		}
		if name == "" {
			base := ""
			switch {
			case input.Engine != nil:
				base = input.Engine.Type + "-database"
			case input.Build != nil:
				base = input.Build.DefaultName
			default:
				base = defaultName(image)
			}
			if name, err = uniqueName(u.Ctx, environment.ID, base); err != nil {
				return err
			}
		}
		values := apiwrite.M("team_id", cluster.TeamID, "project_id", environment.ProjectID, "environment_id", environment.ID, "name", name, "desired_state", stopped)
		columns, configuration := apiwrite.M(), apiwrite.M()
		if input.Build != nil {
			columns = input.Build.Columns
		} else if input.Engine != nil {
			columns = input.Engine.HealthCheck()
			columns.Set("database_type", input.Engine.Type)
			if len(input.Engine.Command) > 0 {
				configuration.Set("command", input.Engine.Command)
			}
		}
		for _, column := range columns.Keys() {
			values.Set(column, columns.Get(column))
		}
		if workload, err = models.Create[models.NodeWorkload](u.Ctx, values); err != nil {
			return err
		}
		if input.Build == nil {
			configuration.Set("restart_policy", "unless-stopped")
			if _, err := createRevision(u, workload.ID, image, configuration, apiwrite.M(), nil); err != nil {
				return err
			}
		}
		if input.Engine != nil {
			if err := prepareDatabase(u, workload, input.Engine, image); err != nil {
				return err
			}
		}
		now := u.Now()
		if _, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO node_workload_nodes (node_workload_id, node_id, instance, created_at, updated_at) VALUES ($1, $2, 1, $3, $3)",
			workload.ID, node.ID, now); err != nil {
			return err
		}
		if _, err := ensureAddress(u, node, &placement{Workload: workload.ID, Node: node.ID, Instance: 1}, mainSlot); err != nil {
			return err
		}
		if _, err := ensureDNSName(u.Ctx, cluster.ID, workload); err != nil {
			return err
		}
		_, err = nodenetwork.Queue(u, cluster.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return workload, nil
}

func target(ctx context.Context, input Input) (*models.NodeCluster, *models.Environment, error) {
	environment, err := models.First[models.Environment](ctx, "", "id=$1", input.EnvironmentID)
	if err != nil {
		return nil, nil, err
	}
	cluster, err := models.First[models.NodeCluster](ctx, "", "id=$1", input.ClusterID)
	if err != nil {
		return nil, nil, err
	}
	if environment == nil || cluster == nil {
		return nil, nil, refuse("The environment or the cluster no longer exists.")
	}
	same, err := models.ExistsOwned[models.Project](ctx, cluster.TeamID, "id=$2", environment.ProjectID)
	switch {
	case err != nil:
		return nil, nil, err
	case !same:
		return nil, nil, refuse("The cluster does not belong to this project team.")
	case !nodenetwork.AcceptsNewResources(cluster):
		return nil, nil, refuse("The cluster network is not ready.")
	}
	return cluster, environment, nil
}

// MayPlace is Input.MayPlace for a user.
func MayPlace(actor clusternode.Actor) func(ctx context.Context, node int64) (bool, error) {
	return func(ctx context.Context, node int64) (bool, error) {
		return clusternode.PlaceResource(ctx, actor, node)
	}
}
