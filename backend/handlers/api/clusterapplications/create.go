package clusterapplications

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebuild"
	"app/internal/workload"
	"app/models"
)

// slowTime covers the questions to the registry and to the servers before an answer.
const slowTime = 2 * time.Minute

var digest = regexp.MustCompile(`(?i)^[a-f0-9]{64}$`)

// CreateDockerImage creates an application from a Docker image, and deploys it with instant_deploy.
func CreateDockerImage(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	fields := []apiwrite.FieldRules{
		apiwrite.F("docker_registry_image_name", "required", apiwrite.RulesOf("dockerImageNameRules()")),
		apiwrite.F("docker_registry_image_tag", apiwrite.RulesOf("dockerImageTagRules()")),
	}
	return create(c, in, fields, func(input workload.Input) (*models.NodeWorkload, error) {
		input.Image = image(in)
		return workload.Create(c.Ctx, c.Acting(), clusternode.Link(), input)
	})
}

// create checks the fields that each new application has and the ones of its source, stores it, and deploys it with instant_deploy.
func create(c *apiwrite.Call, in apiwrite.Input, source []apiwrite.FieldRules, store func(workload.Input) (*models.NodeWorkload, error)) (*apiwrite.Response, error) {
	fields := append([]apiwrite.FieldRules{
		apiwrite.F("project_uuid", "required|string"),
		apiwrite.F("environment_uuid", "required_without:environment_name|string|nullable"),
		apiwrite.F("environment_name", "required_without:environment_uuid|string|nullable"),
		apiwrite.F("cluster_uuid", "required_without:server_uuid|string|nullable"),
		apiwrite.F("server_uuid", "required_without:cluster_uuid|string|nullable"),
		apiwrite.F("name", "string|nullable|max:255"),
		apiwrite.F("description", "string|nullable|max:255"),
		apiwrite.F("instant_deploy", "boolean"),
	}, source...)
	names := make([]string, len(fields))
	for i, field := range fields {
		names[i] = field.Name
	}
	// A setting that this route does not know is an error with its name, so no setting gets lost.
	if errs := in.Validate(apiwrite.APIMessages(nil), fields...).Extra(in, names...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	input, deploy, err := newPlace(c, in)
	if err != nil {
		return nil, err
	}
	input.Name = in.Text("name")
	input.MayPlace = workload.MayPlace(c.P)

	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	created, err := store(input)
	if err != nil {
		return nil, answer(err)
	}
	if description := strings.TrimSpace(in.Text("description")); description != "" {
		stored, err := models.Lock[models.NodeWorkload](c.Ctx, created.ID)
		if err != nil {
			return nil, err
		}
		if stored != nil {
			if err := models.Update(c.Ctx, stored, apiwrite.M("description", description)); err != nil {
				return nil, err
			}
		}
	}
	if err := c.Audit("api.cluster.workload_created", apiwrite.M("team_id", created.TeamID, "workload_uuid", created.UUID, "workload_name", created.Name)); err != nil {
		return nil, err
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	var deployment, build any
	if deploy {
		started, err := nodebuild.Deploy(c.Ctx, c.Acting(), clusternode.Link(), created, c.P, &c.P.UserID)
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			// The application exists already, so the client must not create it again.
			return nil, apiwrite.Fail(status(refusal), apiwrite.M("message", "The resource is created, but it cannot be deployed: "+refusal.Message, "uuid", created.UUID))
		}
		if err != nil {
			return nil, err
		}
		if started.Build != nil {
			build = started.Build.UUID
		} else {
			deployment = started.Operation.UUID
		}
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", created.UUID, "deployment_uuid", deployment, "build_uuid", build))
}

// newPlace finds where a new resource goes and tells whether to deploy it. It checks that the token may create, and deploy, resources there.
func newPlace(c *apiwrite.Call, in apiwrite.Input) (input workload.Input, deploy bool, err error) {
	deploy = in.Boolean("instant_deploy", false)
	if deploy && !c.P.HasAbility("deploy") {
		return input, false, apiwrite.FailMessage(403, "Missing required permissions: deploy. `instant_deploy` deploys the new resource.")
	}
	input, environment, err := target(c, in)
	if err != nil {
		return input, false, err
	}
	if err := c.Authorize("update", environment); err != nil {
		return input, false, err
	}
	if deploy && !c.P.Allows(clusternode.Deploy, environment.Project, environment.UUID(), "") {
		return input, false, apiwrite.Denied("")
	}
	return input, deploy, nil
}

// target finds the environment, the cluster and the server of the request in the team of the token.
func target(c *apiwrite.Call, in apiwrite.Input) (workload.Input, *apiwrite.Resource, error) {
	var input workload.Input
	project, err := c.Find("project", in.Text("project_uuid"))
	if err != nil {
		return input, nil, err
	}
	condition, value := "project_id=$1 AND name=$2", in.Text("environment_name")
	if in.Filled("environment_uuid") {
		condition, value = "project_id=$1 AND uuid=$2", in.Text("environment_uuid")
	}
	found, err := models.First[models.Environment](c.Ctx, "id", condition, project.ID(), value)
	if err != nil {
		return input, nil, err
	}
	if found == nil {
		return input, nil, apiwrite.NotFound("Environment")
	}
	environment, err := c.Find("environment", found.UUID)
	if err != nil {
		return input, nil, err
	}
	input.EnvironmentID = found.ID

	if in.Filled("server_uuid") {
		node, err := models.FirstOwned[models.Node](c.Ctx, c.P.TeamID, "", "uuid=$2 AND node_cluster_id IS NOT NULL", in.Text("server_uuid"))
		if err != nil {
			return input, nil, err
		}
		if node == nil {
			return input, nil, apiwrite.NotFound("Server")
		}
		input.NodeID, input.ClusterID = &node.ID, *node.NodeClusterID
		if !in.Filled("cluster_uuid") {
			return input, environment, nil
		}
	}
	cluster, err := models.FirstOwned[models.NodeCluster](c.Ctx, c.P.TeamID, "", "uuid=$2", in.Text("cluster_uuid"))
	switch {
	case err != nil:
		return input, nil, err
	case input.NodeID != nil && (cluster == nil || cluster.ID != input.ClusterID):
		return input, nil, apiwrite.FailMessage(422, "The server is not in this cluster.")
	case cluster == nil:
		return input, nil, apiwrite.NotFound("Cluster")
	}
	input.ClusterID = cluster.ID
	return input, environment, nil
}

func image(in apiwrite.Input) string {
	name, tag := in.Text("docker_registry_image_name"), in.Text("docker_registry_image_tag")
	switch {
	case tag == "":
		return name
	case digest.MatchString(tag):
		return strings.TrimSuffix(name, "@sha256") + "@sha256:" + tag
	}
	return name + ":" + tag
}

func refusalOf(err error) *workload.Refusal {
	refusal, _ := errors.AsType[*workload.Refusal](err)
	return refusal
}

func status(refusal *workload.Refusal) int {
	if refusal.Denied {
		return 403
	}
	return 400
}

// answer gives the text of a refusal to the client. Another error stays a failure of Coolify.
func answer(err error) error {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return apiwrite.FailMessage(status(refusal), refusal.Message)
	}
	return err
}
