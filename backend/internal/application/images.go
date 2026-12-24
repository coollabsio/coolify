package application

import (
	"slices"
	"strings"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/envvars"
)

// NameInUse is ApplicationSetting::isContainerNamePrefixInUse(). It also counts
// the applications that the caller cannot see. except is 0 for a new application.
func NameInUse(u *apiwrite.Unit, name string, server, except int64) (bool, error) {
	return u.Exists(`applications a LEFT JOIN application_settings s ON s.application_id=a.id
 WHERE a.deleted_at IS NULL AND a.id<>$3 AND $1 IN (a.uuid,s.custom_container_name_prefix,s.custom_internal_name) AND (
 a.destination_type='App\Models\StandaloneDocker' AND a.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$2)
 OR a.destination_type='App\Models\SwarmDocker' AND a.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$2)
 OR a.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$2))`, name, server, except)
}

const (
	inTeam        = "environment_id IN (SELECT e.id FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1)"
	serviceInTeam = "service_id IN (SELECT s.id FROM services s JOIN environments e ON e.id=s.environment_id JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 AND s.deleted_at IS NULL)"
)

func pushesImage(app *apiwrite.Record) bool {
	return !apiwrite.Blank(app.Get("docker_registry_image_name")) && app.Raw("build_pack") != "dockerimage" && app.Raw("build_pack") != "dockercompose"
}

// CheckImageName is sharedImageNameValidationResponse(): two builds must not
// push the same image, and a caller must not replace an image of a resource
// that the caller cannot change.
func CheckImageName(c *apiwrite.Call, app *apiwrite.Record) error {
	if !pushesImage(app) {
		return nil
	}
	image := app.Text("docker_registry_image_name")
	repository := registryRepository(image)
	applications, err := c.List("application", "id", inTeam+" AND id<>$2", c.P.TeamID, app.ID())
	if err != nil {
		return err
	}
	outside, err := usedOutsideAccess(c, applications, repository)
	if err != nil {
		return err
	}
	if outside {
		return apiwrite.FailMessage(403, "A resource that you cannot change uses the Docker image "+image+". Set a different Docker image name.")
	}
	for _, other := range applications {
		if !pushesImage(other) || registryRepository(other.Text("docker_registry_image_name")) != repository {
			continue
		}
		res, err := resource(c, other)
		if err != nil {
			return err
		}
		owner := "Another application of this team"
		if c.Authorize("view", res) == nil {
			owner = "The application " + other.Text("name")
		}
		return apiwrite.InvalidField("docker_registry_image_name", sharedImageMessage(owner, image))
	}
	return nil
}

// resource gives a record of the team its place, for a policy check.
func resource(c *apiwrite.Call, rec *apiwrite.Record) (*apiwrite.Resource, error) {
	res := &apiwrite.Resource{Record: rec}
	err := c.Tx.QueryRowContext(c.Ctx, "SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", rec.Raw("environment_id")).Scan(&res.Project, &res.Environment)
	return res, err
}

func canUpdate(c *apiwrite.Call, rec *apiwrite.Record) (bool, error) {
	res, err := resource(c, rec)
	return err == nil && c.Authorize("update", res) == nil, err
}

// usedOutsideAccess is resourceUsingSameImageOutsideAccess().
func usedOutsideAccess(c *apiwrite.Call, applications []*apiwrite.Record, repository string) (bool, error) {
	resources, err := usingImage(c.Unit, c.P.TeamID, applications, repository)
	if err != nil {
		return false, err
	}
	for _, res := range resources {
		if may, err := canUpdate(c, res); err != nil || !may {
			return true, err
		}
	}
	return false, nil
}

// usingImage is resourcesUsingSameImage(). A part of a service gives its service.
func usingImage(u *apiwrite.Unit, team int64, applications []*apiwrite.Record, repository string) (found []*apiwrite.Record, err error) {
	uses := func(image string) bool {
		return !apiwrite.Blank(image) && imageRepository(image) == repository
	}
	for _, other := range applications {
		used := uses(other.Text("docker_registry_image_name"))
		if other.Raw("build_pack") == "dockercompose" {
			images, err := composeImages(u, other)
			if err != nil {
				return nil, err
			}
			used = slices.ContainsFunc(images, uses)
		}
		if used {
			found = append(found, other)
		}
	}
	for _, kind := range apiwrite.Databases {
		databases, err := u.List(kind, "id", inTeam, team)
		if err != nil {
			return nil, err
		}
		for _, database := range databases {
			if uses(database.Text("image")) {
				found = append(found, database)
			}
		}
	}
	for _, kind := range []string{"service_application", "service_database"} {
		parts, err := u.List(kind, "id", serviceInTeam, team)
		if err != nil {
			return nil, err
		}
		for _, part := range parts {
			services, err := u.List("service", "id", "id=$1", part.Raw("service_id"))
			if err != nil {
				return nil, err
			}
			image, err := partImage(u, part, services[0])
			if err != nil {
				return nil, err
			}
			if uses(image) {
				found = append(found, services[0])
			}
		}
	}
	return found, nil
}

// partImage is ResourceScans::configuredImage() of a part of a service.
func partImage(u *apiwrite.Unit, part, service *apiwrite.Record) (string, error) {
	image := php.StrTrim(part.Text("image"))
	values, err := imageValues(u, service, false, image)
	if err != nil {
		return "", err
	}
	if resolved, ok := apivulnerabilities.InterpolateImage(image, values); ok {
		return resolved, nil
	}
	return image, nil
}

func imageValues(u *apiwrite.Unit, owner *apiwrite.Record, preview bool, images ...string) (map[string]string, error) {
	keys := apivulnerabilities.ImageVariableKeys(images...)
	if len(keys) == 0 {
		return nil, nil
	}
	resolved, err := envvars.OwnerOf(u, owner)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, scope := range []bool{false, true} {
		if scope && !preview {
			continue
		}
		variables, err := resolved.List(scope)
		if err != nil {
			return nil, err
		}
		for _, variable := range variables {
			if !slices.Contains(keys, variable.Text("key")) {
				continue
			}
			value, err := envvars.Value(u, variable)
			if err != nil {
				return nil, err
			}
			values[variable.Text("key")] = ""
			if value != nil {
				values[variable.Text("key")] = *value
			}
		}
	}
	return values, nil
}

// composeImages is Application::composeImages().
func composeImages(u *apiwrite.Unit, app *apiwrite.Record) ([]string, error) {
	var images []string
	for _, field := range []string{"docker_compose_raw", "docker_compose"} {
		document, err := compose.ParseDocument(app.Text(field))
		array, _ := document.(*php.Array)
		if err != nil || array == nil {
			continue
		}
		services, _ := array.Get("services").(*php.Array)
		if services == nil {
			continue
		}
		for _, value := range services.Values() {
			if service, ok := value.(*php.Array); ok {
				if image, ok := service.Get("image").(string); ok {
					images = append(images, image)
				}
			}
		}
	}
	images = unique(images)
	var out []string
	for _, preview := range []bool{false, true} {
		values, err := imageValues(u, app, preview, images...)
		if err != nil {
			return nil, err
		}
		for _, image := range images {
			ref, ok := apivulnerabilities.InterpolateImage(image, values)
			if ref = php.StrTrim(ref); ok && ref != "" && len(apivulnerabilities.ImageVariableKeys(ref)) == 0 {
				out = append(out, ref)
			}
		}
	}
	return out, nil
}

// registryRepository gives Docker Hub names the registry docker.io and the
// namespace library/.
func registryRepository(image string) string {
	name := strings.ToLower(php.StrTrim(image))
	registry, path := "docker.io", name
	if first, rest, found := strings.Cut(name, "/"); found && (strings.ContainsAny(first, ".:") || first == "localhost") {
		registry, path = first, rest
	}
	switch registry {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		registry = "docker.io"
	}
	if registry == "docker.io" && !strings.Contains(path, "/") {
		path = "library/" + path
	}
	return registry + "/" + path
}

func imageRepository(image string) string {
	name, _, _ := strings.Cut(php.StrTrim(image), "@")
	if colon := strings.LastIndexByte(name, ':'); colon > strings.LastIndexByte(name, '/') {
		name = name[:colon]
	}
	return registryRepository(name)
}

// ResolveComposeImages is ResourceScans::resolveComposeImages(). An image with a variable that has no value keeps its text.
func ResolveComposeImages(u *apiwrite.Unit, app *apiwrite.Record, preview bool, images ...string) ([]string, error) {
	values, err := imageValues(u, app, preview, images...)
	if err != nil {
		return nil, err
	}
	resolved := make([]string, len(images))
	for i, image := range images {
		resolved[i] = image
		ref, ok := apivulnerabilities.InterpolateImage(image, values)
		if ref = php.TrimSpace(ref); ok && ref != "" && !strings.Contains(ref, "$") {
			resolved[i] = ref
		}
	}
	return resolved, nil
}
