package nodes

import (
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodesetup"
	"app/internal/registrylogins"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

var installationSteps = []struct{ key, title, description string }{
	{"preparing", "Preparing server", "Checking the host and packages"},
	{"installing", "Installing server components", "Installing Podman and Sentinel"},
	{"connecting", "Connecting to Coolify", "Starting the secure control channel"},
	{"networking", "Configuring network", "Joining the private cluster mesh"},
	{"verifying", "Running final checks", "Checking the server connection"},
}

// installationProps is step 3: the state of the installation.
func installationProps(c *webauth.Context, node *models.Node) (any, error) {
	var cluster *models.NodeCluster
	if node.NodeClusterID != nil {
		var err error
		if cluster, err = models.Find[models.NodeCluster](c, *node.NodeClusterID); err != nil {
			return nil, err
		}
	}
	storage, err := imageStorageProps(c, node, cluster)
	if err != nil {
		return nil, err
	}
	return progressProps(node, cluster, c.App.Now()).With("imageStorage", storage), nil
}

func progressProps(node *models.Node, cluster *models.NodeCluster, now time.Time) inertia.Props {
	state := nodesetup.Onboarding(node)
	status := nodesetup.Status(node, now)
	current := max(0, slices.IndexFunc(installationSteps, func(step struct{ key, title, description string }) bool { return step.key == state.Get("step") }))
	steps := []inertia.Props{}
	for i, step := range installationSteps {
		shown := "running"
		switch {
		case status == nodesetup.StatusReady, i < current:
			shown = "success"
		case i > current:
			shown = "pending"
		case status == nodesetup.StatusFailed:
			shown = "error"
		}
		steps = append(steps, inertia.P("title", step.title, "description", step.description, "status", shown))
	}
	title, message, failure := "Installing your server", "You can leave this page. Installation continues in the background.", any(nil)
	switch status {
	case nodesetup.StatusReady:
		title, message = "Your server is ready", node.Name+" is connected to Coolify."
		if cluster != nil {
			message = node.Name + " is connected to " + cluster.Name + "."
		}
	case nodesetup.StatusFailed:
		title, message = "Installation needs attention", "Installation stopped at the highlighted step. Review the details and retry."
		output := apiwrite.String(state.Get("technical_error"))
		if output == "" {
			output = "No technical error output was recorded."
		}
		reason := apiwrite.String(state.Get("error"))
		if reason == "" {
			reason = "The installation stopped without a result. Retry it."
		}
		failure = inertia.P("error", reason, "details", inertia.P("Failed step", installationSteps[current].title, "Server", node.Name+" ("+node.IP+")",
			"Operating system", known(clusternode.Metadata(node), "os"), "Last update", known(state, "updated_at")), "output", output)
	}
	return inertia.P("status", status, "title", title, "message", message, "steps", steps, "failure", failure)
}

// imageStorageProps is the question where the cluster stores its images. The page asks it one time, when the cluster gets its second
// server. Builds do not wait for the answer.
func imageStorageProps(c *webauth.Context, node *models.Node, cluster *models.NodeCluster) (any, error) {
	if cluster == nil || cluster.ImageStorage != nil || nodesetup.Onboarding(node).Get("status") != nodesetup.StatusReady || !admin(c, cluster.TeamID) {
		return nil, nil
	}
	if members, err := models.Count[models.Node](c, "node_cluster_id=$1", cluster.ID); err != nil || members < 2 {
		return nil, err
	}
	credentials, err := models.ListOwned[models.RegistryCredential](c, cluster.TeamID, "name", "true")
	if err != nil {
		return nil, err
	}
	options := []inertia.Props{inertia.P("value", "", "label", "None", "description", "A registry without a login")}
	for _, credential := range credentials {
		options = append(options, inertia.P("value", credential.UUID, "label", credential.Name, "description", credential.Registry+" · "+credential.Username))
	}
	later := c.Path("server.index")
	if c.App.Serves("node-cluster.advanced") {
		later = c.Path("node-cluster.advanced", "cluster_uuid", cluster.UUID) + "#node-cluster-image-storage-section"
	}
	return inertia.P("clusterName", cluster.Name, "credentials", options, "laterUrl", later), nil
}

// OnboardingImageStorage saves where the cluster stores its images.
func OnboardingImageStorage(c *webauth.Context) (*webauth.Response, error) {
	node, err := changing(c)
	if err != nil {
		return nil, err
	}
	if node.NodeClusterID == nil {
		return failed(c, &nodesetup.Problem{Message: "This server has no cluster."})
	}
	in := c.Form()
	external := in.Get("imageStorage") == "external"
	repositoryRules := []any{"nullable"}
	if external {
		repositoryRules = append([]any{"required"}, apiwrite.RulesOf("dockerImageNameRules()")[1:]...)
		repositoryRules = append(repositoryRules, "not_regex:/@/", `not_regex:/:[^\/]*$/`, `not_regex:/^localhost\//`)
	}
	errs := in.Validate(apiwrite.Messages{
		"imageRepository.not_regex":  "Enter a repository without a tag or digest, outside the cluster, for example ghcr.io/acme/coolify-builds.",
		"attributes.imageRepository": "repository", "attributes.imageRegistryCredentialUuid": "registry credential",
	}, apiwrite.F("imageStorage", "required", "in:external,local"), apiwrite.F("imageRepository", repositoryRules...),
		apiwrite.F("imageRegistryCredentialUuid", "nullable", "string"))
	if errs.Any() {
		return refused(c, errs)
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		cluster, err := models.LoadOwned[models.NodeCluster](u.Ctx, node.TeamID, "id=$2", *node.NodeClusterID)
		if err != nil {
			return err
		}
		if cluster == nil {
			return webauth.Missing("NodeCluster")
		}
		changes := apiwrite.M("image_storage", in.Text("imageStorage"), "image_repository", nil, "image_registry_credential_id", nil)
		if external {
			repository := in.Text("imageRepository")
			changes.Set("image_repository", repository)
			if uuid := in.Text("imageRegistryCredentialUuid"); uuid != "" {
				credential, err := models.FirstOwned[models.RegistryCredential](u.Ctx, node.TeamID, "", "uuid=$2", uuid)
				if err != nil {
					return err
				}
				if credential == nil {
					return &nodesetup.Problem{Field: "imageRegistryCredentialUuid", Message: "Select a registry credential of this team."}
				}
				if registry := registryOf(repository); credential.Registry != registry {
					return &nodesetup.Problem{Field: "imageRegistryCredentialUuid", Message: "This credential is for " + credential.Registry + ", but the repository is in " + registry + "."}
				}
				changes.Set("image_registry_credential_id", credential.ID)
			}
		}
		return models.Update(u.Ctx, cluster, changes)
	})
	if err != nil {
		return failed(c, err)
	}
	return answer(c, webshell.TitledToast("success", "Success", "Image storage saved."))
}

// registryOf follows the rule of Docker: the first path part is a registry only when it has a dot or a port.
func registryOf(image string) string {
	first, _, found := strings.Cut(image, "/")
	if found && strings.ContainsAny(first, ".:") {
		return registrylogins.Normalize(first)
	}
	return registrylogins.DockerHub
}
