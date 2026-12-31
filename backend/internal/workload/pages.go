package workload

import (
	"context"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/models"
)

// Configuration is what the General page of an application from a Docker image shows and saves.
type Configuration struct {
	ImageName string
	ImageTag  string // Without "sha256:" for a digest.
	Command   []string
}

// Placed is one replica of an application.
type Placed struct {
	Node     *models.Node
	Instance int64
	// Container is the name of its first container. A rolling deployment changes between two names.
	Container string
}

// Placements are the replicas of a workload. The caller loads the workload with the team of the user.
func Placements(ctx context.Context, workload *models.NodeWorkload) ([]Placed, error) {
	rows, err := placements(ctx, "node_workload_id=$1", workload.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.Node
	}
	nodes, err := models.Related[models.Node](ctx, ids)
	if err != nil {
		return nil, err
	}
	out := []Placed{}
	for _, row := range rows {
		if node := nodes[row.Node]; node != nil && node.TeamID == workload.TeamID {
			out = append(out, Placed{node, row.Instance, containerName(setID(workload.UUID, row.Instance), mainSlot)})
		}
	}
	return out, nil
}

// CurrentContainer is the running container of a replica, or else its newest one. It is nil when the replica has none.
func CurrentContainer(ctx context.Context, workload *models.NodeWorkload, node, instance int64) (*models.NodeContainer, error) {
	id := setID(workload.UUID, instance)
	return models.First[models.NodeContainer](ctx, "CASE WHEN state='running' THEN 0 ELSE 1 END, id DESC",
		"node_id=$1 AND node_workload_id=$2 AND is_managed AND name IN ($3, $4)", node, workload.ID, containerName(id, mainSlot), containerName(id, nextSlot))
}

// Pending tells whether a deployment now would change something since the last successful one. hash names the change.
func Pending(u *apiwrite.Unit, workload *models.NodeWorkload) (pending bool, hash string, err error) {
	deployed, err := models.First[models.NodeWorkloadRevision](u.Ctx, "", `id=(SELECT node_workload_revision_id FROM node_operations
 WHERE node_workload_id=$1 AND command_type='workload.deploy.v1' AND status='succeeded' ORDER BY id DESC LIMIT 1)`, workload.ID)
	if err != nil || deployed == nil {
		return false, "", err
	}
	latest, err := latestRevision(u.Ctx, workload.ID)
	if err != nil || latest == nil {
		return false, "", err
	}
	// The variables of a revision from PHP can have more than those of Coolify. Go cannot deploy such an application.
	hash = latest.ConfigurationHash
	err = unsupported(u.Ctx, u.Crypt, workload)
	if _, refused := refused(err); err != nil && !refused {
		return false, "", err
	}
	if err == nil {
		wanted, _, err := compareRevision(u, u.Crypt, workload, nil)
		if _, refused := refused(err); refused {
			return true, hash, nil // The deployment tells the reason.
		} else if err != nil {
			return false, "", err
		}
		if wanted != nil {
			if hash, err = configurationHash(wanted.image, wanted.configuration, wanted.environment, wanted.secrets); err != nil {
				return false, "", err
			}
		}
	}
	return hash != deployed.ConfigurationHash, hash, nil
}

// ReadConfiguration reads the latest revision. The command can have secrets: show it only with the level ReadSensitive.
func ReadConfiguration(u *apiwrite.Unit, workload int64) (Configuration, error) {
	latest, err := latestRevision(u.Ctx, workload)
	if err != nil || latest == nil {
		return Configuration{}, err
	}
	configuration, err := openMap(u.Crypt, &latest.Configuration)
	if err != nil {
		return Configuration{}, err
	}
	out := Configuration{Command: arguments(configuration)}
	out.ImageName, out.ImageTag = splitImage(text(latest.Image))
	return out, nil
}

// SaveConfiguration makes a new revision when the image or the command changes. The next deployment uses it.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Write. Errors for the
// user are a *Refusal.
func SaveConfiguration(u *apiwrite.Unit, id int64, wanted Configuration) error {
	image, err := qualifiedImage(joinImage(wanted.ImageName, wanted.ImageTag))
	if err != nil {
		return err
	}
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, id)
	if err != nil {
		return err
	}
	if workload == nil || workload.DesiredState == removed {
		return refuse("The application no longer exists.")
	}
	// A new revision has only the settings that this version knows, so the others would be lost.
	if err := unsupported(u.Ctx, u.Crypt, workload); err != nil {
		return err
	}
	latest, err := latestRevision(u.Ctx, id)
	if err != nil {
		return err
	}
	if latest == nil {
		return refuse("The application has no image to deploy.")
	}
	configuration, err := openMap(u.Crypt, &latest.Configuration)
	if err != nil {
		return err
	}
	environment, err := openMap(u.Crypt, latest.Environment)
	if err != nil {
		return err
	}
	secrets, err := openMap(u.Crypt, latest.Secrets)
	if err != nil {
		return err
	}
	// An image with a tag and a digest shows only the digest. An unchanged form keeps both.
	name, tag := splitImage(text(latest.Image))
	if newName, newTag := splitImage(image); name == newName && tag == newTag {
		image = text(latest.Image)
	}
	if image == text(latest.Image) && slices.Equal(arguments(configuration), wanted.Command) {
		return nil
	}
	if len(wanted.Command) == 0 {
		configuration.Delete("command")
	} else {
		command := make([]any, len(wanted.Command))
		for i, argument := range wanted.Command {
			command[i] = argument
		}
		configuration.Set("command", command)
	}
	_, err = createRevision(u, id, image, configuration, environment, secrets)
	return err
}

func arguments(configuration *apiwrite.Map) []string {
	list, _ := configuration.Get("command").([]any)
	var out []string
	for _, argument := range list {
		out = append(out, apiwrite.String(argument))
	}
	return out
}

func splitImage(image string) (name, tag string) {
	if repository, digest, found := strings.Cut(image, "@"); found {
		return withoutTag(repository), strings.TrimPrefix(digest, "sha256:")
	}
	name = withoutTag(image)
	return name, strings.TrimPrefix(strings.TrimPrefix(image, name), ":")
}

func joinImage(name, tag string) string {
	name = strings.TrimSuffix(name, "@sha256")
	switch {
	case tag == "":
		return name
	case len(tag) == 64 && strings.Trim(strings.ToLower(tag), "0123456789abcdef") == "":
		return name + "@sha256:" + strings.ToLower(tag)
	}
	return name + ":" + tag
}

// ReadRevisionConfiguration opens the configuration map of a revision.
func ReadRevisionConfiguration(u *apiwrite.Unit, revision *models.NodeWorkloadRevision) (*apiwrite.Map, error) {
	return openMap(u.Crypt, &revision.Configuration)
}
