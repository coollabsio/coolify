package team

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

func init() {
	live.Register("VolumeCloneJob", cloneVolume, live.Options{Timeout: time.Hour})
}

// portableMounts are the mount types of a local volume that do not mount storage of the host.
var portableMounts = []string{"nfs", "nfs4", "cifs", "smb3", "tmpfs"}

type option struct{ name, value string }

type volumeConfiguration struct {
	driver  string
	options []option
}

func (c volumeConfiguration) plain() bool { return c.driver == "local" && len(c.options) == 0 }

func (c volumeConfiguration) option(name string) string {
	for _, o := range c.options {
		if o.name == name {
			return o.value
		}
	}
	return ""
}

// onHost reports a local volume that mounts a folder or device of the host. Copying its data would write
// into that storage. The kernel ignores the type of a bind mount, and the options come from the source
// server, so every mount that is not a network share or tmpfs counts.
func (c volumeConfiguration) onHost() bool {
	if c.driver != "local" {
		return false
	}
	kind := c.option("type")
	if kind == "" && c.option("device") == "" {
		return false
	}
	for mount := range strings.SplitSeq(c.option("o"), ",") {
		if mount = strings.Trim(mount, " \n\r\t\v\x00"); mount == "bind" || mount == "rbind" {
			return true
		}
	}
	return !slices.Contains(portableMounts, kind)
}

func cloneVolume(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		SourceVolume     string            `json:"sourceVolume"`
		TargetVolume     string            `json:"targetVolume"`
		SourceServer     handoff.ModelRef  `json:"sourceServer"`
		TargetServer     *handoff.ModelRef `json:"targetServer"`
		PersistentVolume handoff.ModelRef  `json:"persistentVolume"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	from, err := server(ctx, d, args.SourceServer.ID)
	if err != nil {
		return err
	}
	to := from
	if args.TargetServer != nil {
		if to, err = server(ctx, d, args.TargetServer.ID); err != nil {
			return err
		}
	}
	var project string
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		row, err := models.Load[models.LocalPersistentVolume](u.Ctx, "id=$1", args.PersistentVolume.ID)
		if err == nil && row == nil {
			err = live.ErrMissingModel
		}
		if err == nil {
			project, err = composeProject(u, row)
		}
		return err
	})
	if err != nil {
		return err
	}
	// The same name on the same server is used when only the network destination changes.
	if from.ID == to.ID && args.SourceVolume == args.TargetVolume {
		return nil
	}
	source, target := remote.Quote(args.SourceVolume), remote.Quote(args.TargetVolume)
	configuration, err := inspectVolume(ctx, d, from, args.SourceVolume)
	if err != nil {
		return err
	}
	if configuration == nil {
		// A copy would make Docker create an empty source volume. The deployment creates the target.
		log.Print("live: the source volume does not exist, so nothing was copied")
		return nil
	}
	create := createVolume(*configuration, project, args.TargetVolume)
	switch {
	case configuration.onHost():
		configuration = &volumeConfiguration{driver: "local"}
		_, err = run(ctx, d, to, createVolume(*configuration, project, args.TargetVolume))
	case from.ID == to.ID:
		_, err = run(ctx, d, from, create, "docker run --rm -v "+source+":/source -v "+target+":/target alpine sh -c 'cp -a /source/. /target/'")
	default:
		const archive = "volume-data.tar.gz"
		err = transfer{
			from: from, to: to, local: "volume-clones", fromName: args.SourceVolume, toName: args.TargetVolume, archive: archive,
			pack: func(directory string) []string {
				return []string{"docker run --rm -v " + source + ":/source -v " + directory + ":/clone alpine sh -c 'cd /source && tar czf /clone/" + archive + " .'"}
			},
			unpack: func(directory string) []string {
				return []string{create, "docker run --rm -v " + target + ":/target -v " + directory + ":/clone alpine sh -c 'cd /target && tar xzf /clone/" + archive + "'"}
			},
		}.run(ctx, d)
	}
	if err != nil || !configuration.plain() {
		return err
	}
	return ignoreComposeOptions(ctx, d, args.PersistentVolume.ID, args.TargetVolume)
}

// inspectVolume returns nil when the volume does not exist.
func inspectVolume(ctx context.Context, d *live.Deps, s *remote.Server, name string) (*volumeConfiguration, error) {
	out, err := run(ctx, d, s, "docker volume inspect "+remote.Quote(name)+" 2>/dev/null || echo '[]'")
	if err != nil {
		return nil, err
	}
	value, err := apiwrite.Decode([]byte(out))
	if err != nil {
		return nil, nil
	}
	list, _ := value.([]any)
	if len(list) == 0 {
		return nil, nil
	}
	volume, ok := list[0].(*apiwrite.Map)
	if !ok {
		return nil, nil
	}
	c := &volumeConfiguration{driver: "local"}
	if driver, _ := volume.Get("Driver").(string); driver != "" {
		c.driver = driver
	}
	options, _ := volume.Get("Options").(*apiwrite.Map)
	if options == nil {
		return c, nil
	}
	for _, name := range options.Keys() {
		if n, err := strconv.ParseInt(name, 10, 64); name == "" || err == nil && strconv.FormatInt(n, 10) == name {
			continue // PHP turns the name into an integer key.
		}
		// "docker volume create --opt" cuts at the first "=", so such a name becomes another option.
		if strings.Contains(name, "=") {
			return nil, errors.New("a volume has an invalid driver option name")
		}
		switch value := options.Get(name).(type) {
		case nil, []any, *apiwrite.Map:
		default:
			c.options = append(c.options, option{name, apiwrite.String(value)})
		}
	}
	return c, nil
}

// createVolume is one "sh -c" line, so that the sudo parser never changes an option value. Without the
// labels, Docker Compose warns on each start that it did not create the volume.
func createVolume(c volumeConfiguration, project, name string) string {
	command := "docker volume create"
	if c.driver != "local" {
		command += " --driver " + remote.Quote(c.driver)
	}
	for _, o := range c.options {
		command += " --opt " + remote.Quote(o.name+"="+o.value)
	}
	if !apiwrite.Blank(project) {
		command += " --label " + remote.Quote("com.docker.compose.project="+project) + " --label " + remote.Quote("com.docker.compose.volume="+name)
	}
	return "sh -c " + remote.Quote(command+" "+remote.Quote(name))
}

// composeProject is the UUID of the service or of the resource that owns the volume, or "" without one.
func composeProject(u *apiwrite.Unit, volume *models.LocalPersistentVolume) (string, error) {
	class := phpvalue.OrEmpty(volume.ResourceType)
	for _, kind := range append([]string{"application", "service_application", "service_database"}, apiwrite.Databases...) {
		if apiwrite.ModelOf(kind).Class != class {
			continue
		}
		owner, err := u.Load(kind, "id=$1", volume.ResourceID)
		if err != nil || owner == nil {
			return "", err
		}
		if strings.HasPrefix(kind, "service_") {
			if owner, err = u.Load("service", "id=$1", owner.Raw("service_id")); err != nil || owner == nil {
				return "", err
			}
		}
		return owner.UUID(), nil
	}
	return "", nil
}

// ignoreComposeOptions gives a volume without driver options the name-only Compose declaration.
func ignoreComposeOptions(ctx context.Context, d *live.Deps, id int64, name string) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		row, err := models.Load[models.LocalPersistentVolume](u.Ctx, "id=$1", id)
		if err != nil || row == nil || row.Name != name || row.IgnoresComposeDriverOptions {
			return err
		}
		return models.UpdateQuietly(u.Ctx, row, apiwrite.M("ignores_compose_driver_options", true))
	})
}
