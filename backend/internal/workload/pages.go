package workload

import (
	"context"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/registrylogins"
	"app/models"
)

// Configuration is what the General page of an application from a Docker image shows and saves.
type Configuration struct {
	ImageName              string
	ImageTag               string // Without "sha256:" for a digest.
	Command                []string
	RegistryCredentialUUID string // Empty removes the credential of the application.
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

// RegistryCredentialUUID is the UUID of the registry credential that the workload uses now, or empty for none.
func RegistryCredentialUUID(u *apiwrite.Unit, workload *models.NodeWorkload) (string, error) {
	if workload.RegistryCredentialID == nil {
		return "", nil
	}
	found, err := models.FirstOwned[models.RegistryCredential](u.Ctx, workload.TeamID, "", "id=$2", *workload.RegistryCredentialID)
	if err != nil || found == nil {
		return "", err
	}
	return found.UUID, nil
}

// RegistryCredentialForImage finds a credential of the team by UUID and checks that it is for the registry of the image.
// An empty UUID is no credential. An error is an *Invalid with the field registry_credential_uuid.
func RegistryCredentialForImage(u *apiwrite.Unit, team int64, uuid, image string) (*models.RegistryCredential, error) {
	if uuid == "" {
		return nil, nil
	}
	credential, err := models.FirstOwned[models.RegistryCredential](u.Ctx, team, "", "uuid=$2", uuid)
	if err != nil {
		return nil, err
	}
	if credential == nil {
		return nil, invalid("registry_credential_uuid", "Select a registry credential of this team.")
	}
	registry := registrylogins.FromImage(image)
	if credential.Registry != registry {
		return nil, invalid("registry_credential_uuid", "This credential is for "+credential.Registry+", but the image is in "+registry+".")
	}
	return credential, nil
}

// SaveConfiguration makes a new revision when the image or the command changes, and saves the registry credential.
// allowTeamCredentials is the team-wide Write level of the user, which a new credential needs.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Write. Errors for the
// user are a *Refusal or an *Invalid.
func SaveConfiguration(u *apiwrite.Unit, id int64, wanted Configuration, allowTeamCredentials bool) error {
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
	credential, err := RegistryCredentialForImage(u, workload.TeamID, wanted.RegistryCredentialUUID, image)
	if err != nil {
		return err
	}
	credentialChanged := (workload.RegistryCredentialID == nil) != (credential == nil)
	if credential != nil && workload.RegistryCredentialID != nil && *workload.RegistryCredentialID == credential.ID {
		credentialChanged = false
	}
	if credentialChanged && credential != nil && !allowTeamCredentials {
		return &Refusal{Message: "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.", Denied: true}
	}
	if credentialChanged {
		var credentialID any
		if credential != nil {
			credentialID = credential.ID
		}
		if err := models.Update(u.Ctx, workload, apiwrite.M("registry_credential_id", credentialID)); err != nil {
			return err
		}
	}
	latest, err := latestRevision(u.Ctx, id)
	if err != nil {
		return err
	}
	if latest == nil {
		return refuse("The application has no image to deploy.")
	}
	return revise(u, latest, image, wanted.Command)
}

// SaveCommand makes a new revision when the start command of an application changes. The caller holds the lock of the workload.
func SaveCommand(u *apiwrite.Unit, workload *models.NodeWorkload, command []string) error {
	latest, err := latestRevision(u.Ctx, workload.ID)
	if err != nil {
		return err
	}
	if latest == nil {
		if len(command) > 0 {
			return invalid("start_command", "Deploy the application once before you set a start command.")
		}
		return nil
	}
	if err := unsupported(u.Ctx, u.Crypt, workload); err != nil {
		return err
	}
	return revise(u, latest, text(latest.Image), command)
}

// revise makes a revision with another image or command, unless both stay the same.
func revise(u *apiwrite.Unit, latest *models.NodeWorkloadRevision, image string, command []string) error {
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
	if image == text(latest.Image) && slices.Equal(arguments(configuration), command) {
		return nil
	}
	if len(command) == 0 {
		configuration.Delete("command")
	} else {
		list := make([]any, len(command))
		for i, argument := range command {
			list[i] = argument
		}
		configuration.Set("command", list)
	}
	_, err = createRevision(u, latest.NodeWorkloadID, image, configuration, environment, secrets)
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
