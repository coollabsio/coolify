package serverops

import (
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// DockerImagesPage is ServerDockerImagesController::show().
func DockerImagesPage(c *webauth.Context) (*webauth.Response, error) {
	s, missing, err := pageServer(c)
	if s == nil {
		return missing, err
	}
	return servers.Render(c, s, "server.docker-images", "Server/DockerImages", inertia.P("title", titled(s, "Images"), "canUpdate", s.Admin(c),
		"urls", inertia.P("list", serverPath(c, s, "server.docker-images.list"), "delete", serverPath(c, s, "server.docker-images.delete"))))
}

type dockerImage struct {
	reference  string
	containers []string
	created    int64
	props      inertia.Props
}

type dockerImages struct {
	images []dockerImage
	usage  any
}

func (d *dockerImages) props() (images, usage any) {
	if d == nil {
		return nil, nil
	}
	rows := []inertia.Props{}
	for _, image := range d.images {
		rows = append(rows, image.props)
	}
	return rows, d.usage
}

// dockerRows reads the output of a Docker command that prints one JSON object per line. One wrong line gives no rows.
func dockerRows(c *webauth.Context, s *servers.Server, command string) ([]*apiwrite.Map, error) {
	output, err := run(c, s, remote.Opts{IgnoreErrors: true, Timeout: 45 * time.Second}, "timeout -k 5s 30s "+command)
	if err != nil {
		return nil, err
	}
	rows := []*apiwrite.Map{}
	for line := range strings.SplitSeq(output, "\n") {
		if !apiwrite.Bool(line) {
			continue
		}
		value, err := apiwrite.Decode([]byte(line))
		if err != nil {
			return []*apiwrite.Map{}, nil
		}
		if row, ok := value.(*apiwrite.Map); ok {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

var zoneName = regexp.MustCompile(` [A-Z]+$`)

// listImages is ListDockerImages.
func listImages(c *webauth.Context, s *servers.Server) (*dockerImages, error) {
	// The containers are inspected, because the image column of docker ps can show a tag that has moved since.
	used, err := run(c, s, remote.Opts{IgnoreErrors: true, Timeout: 45 * time.Second}, "timeout -k 5s 30s docker ps -a --no-trunc --format '{{.ID}}' | xargs -r "+
		"timeout -k 5s 30s docker container inspect --format '{{.Image}}#{{.Name}}' 2>/dev/null || true")
	if err != nil {
		return nil, err
	}
	containers := map[string][]string{}
	for line := range strings.SplitSeq(used, "\n") {
		if image, name, found := strings.Cut(phpvalue.Trim(line), "#"); found && image != "" {
			containers[image] = append(containers[image], strings.TrimLeft(name, "/"))
		}
	}
	rows, err := dockerRows(c, s, "docker image ls --no-trunc --format '{{json .}}'")
	if err != nil {
		return nil, err
	}
	out := &dockerImages{}
	for _, row := range rows {
		repository, tag, id := row.Get("Repository"), apiwrite.String(row.Get("Tag")), apiwrite.String(row.Get("ID"))
		name := apiwrite.String(repository)
		dangling := name == "<none>" || tag == "<none>"
		// An image with several tags cannot be removed by its ID.
		reference := name + ":" + tag
		if dangling {
			reference = id
		}
		short := id
		if _, after, found := strings.Cut(id, "sha256:"); found {
			short = after
		}
		names := containers[id]
		if names == nil {
			names = []string{}
		}
		slices.SortStableFunc(names, phpvalue.Compare)
		var created int64
		if at, err := time.Parse("2006-01-02 15:04:05 -0700", zoneName.ReplaceAllString(apiwrite.String(row.Get("CreatedAt")), "")); err == nil {
			created = at.Unix()
		}
		out.images = append(out.images, dockerImage{reference, names, created, inertia.P("id", id, "short_id", short[:min(12, len(short))], "repository", name, "tag", tag,
			"dangling", dangling, "reference", reference, "size", row.Get("Size"), "size_bytes", sizeBytes(apiwrite.String(row.Get("Size"))),
			"created", row.Get("CreatedSince"), "created_at", created, "containers", names)})
	}
	// Newest first, like Docker, which returns images of the same second in a random order.
	slices.SortStableFunc(out.images, func(a, b dockerImage) int {
		if a.created != b.created {
			if a.created > b.created {
				return -1
			}
			return 1
		}
		return phpvalue.Compare(a.reference, b.reference)
	})
	usage, err := dockerRows(c, s, "docker system df --format '{{json .}}'")
	if err != nil {
		return nil, err
	}
	for _, row := range usage {
		if row.Get("Type") == "Images" {
			out.usage = inertia.P("size", row.Get("Size"), "reclaimable", row.Get("Reclaimable"))
			break
		}
	}
	return out, nil
}

var dockerSize = regexp.MustCompile(`^([\d.]+)\s*([kKMGTP]?)B$`)

// sizeBytes reads a size of Docker, which has decimal units, for example "52.5MB".
func sizeBytes(size string) int64 {
	match := dockerSize.FindStringSubmatch(phpvalue.Trim(size))
	if match == nil {
		return 0
	}
	number, _ := strconv.ParseFloat(match[1], 64)
	exponent := 0
	if match[2] != "" {
		exponent = strings.Index("KMGTP", strings.ToUpper(match[2])) + 1
	}
	return int64(math.Round(number * math.Pow(1000, float64(exponent))))
}

// DockerImagesList is ServerDockerImagesController::list().
func DockerImagesList(c *webauth.Context) (*webauth.Response, error) {
	s, err := servers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if !s.Functional() {
		return c.JSON(http.StatusOK, inertia.P("images", []string{}, "usage", nil))
	}
	list, err := listImages(c, s)
	if err != nil {
		return imageFailure(c, err)
	}
	images, usage := list.props()
	return c.JSON(http.StatusOK, inertia.P("images", images, "usage", usage))
}

func imageFailure(c *webauth.Context, err error) (*webauth.Response, error) {
	text, ok := messageOf(err)
	if !ok {
		return nil, err
	}
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", text))
}

// DockerImagesDelete is ServerDockerImagesController::delete(). It reads the images again, so only a listed image that no
// container uses can be deleted.
func DockerImagesDelete(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("reference", "required", "string", "max:1000")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	reference := in.Text("reference")
	list, err := listImages(c, s)
	if err != nil {
		return imageFailure(c, err)
	}
	i := slices.IndexFunc(list.images, func(image dockerImage) bool { return image.reference == reference })
	if i < 0 {
		return imageFailure(c, webauth.Refusal("Unknown image, refresh the page and try again."))
	}
	if names := list.images[i].containers; len(names) > 0 {
		return imageFailure(c, webauth.Refusal("This image is used by "+strings.Join(names, ", ")+". Remove those containers first."))
	}
	if _, err := run(c, s, remote.Opts{}, "docker image rm "+remote.Quote(reference)); err != nil {
		return imageFailure(c, err)
	}
	if err := s.Change(c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		return u.Audit("ui.server.docker_image_deleted", servers.AuditContext(server, "image", reference))
	}); err != nil {
		return nil, err
	}
	if list, err = listImages(c, s); err != nil {
		if _, ok := messageOf(err); !ok {
			return nil, err
		}
		list = nil
	}
	images, usage := list.props()
	return c.JSON(http.StatusOK, inertia.P("toast", webshell.Toast("success", "Deleted "+reference+"."), "images", images, "usage", usage))
}
