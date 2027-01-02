// Package servicefiles writes the files of a service on its server before a start: the Compose file, the environment
// files and the mounts. It ports Service::saveComposeConfigs() and Service::isConfigurationChanged().
package servicefiles

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dockerconf"
	"app/internal/envvars"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/secretmanager"
	"app/internal/sqltext"
	"app/internal/storages"
	"app/models"
)

// Files are the files of a parsed service.
type Files struct {
	Service *apiwrite.Record
	Parts   []*apiwrite.Record // The applications, then the databases.
	Workdir string

	skip    func(part *apiwrite.Record, mount *models.LocalFileVolume) bool // leaves a new mount for the next start
	content dockerconf.Files
	inTx    func(context.Context, func(*apiwrite.Unit) error) error
	names   []string // Of the Compose services.
	lines   []string // KEY=value
	scopes  map[string][]string
}

// Read collects the rows of a service after its parse. The caller holds the lock of the service.
func Read(u *apiwrite.Unit, service *apiwrite.Record, server *remote.Server) (*Files, error) {
	f := &Files{Service: service, Workdir: composestore.Workdir(service.UUID()), inTx: u.InTx, names: compose.ServiceNames(service.Text("docker_compose"))}
	f.content = dockerconf.Files{Remote: u.Remote, Queue: u.Queue, Crypt: u.Crypt, Server: server, Directories: storages.Directories(service), Bind: f.bind}
	for _, kind := range []string{"service_application", "service_database"} {
		parts, err := u.List(kind, "ctid", "service_id=$1", service.ID())
		if err != nil {
			return nil, err
		}
		f.Parts = append(f.Parts, parts...)
	}
	return f, nil
}

func init() {
	composestore.WriteLegacyFiles = func(u *apiwrite.Unit, service *apiwrite.Record) (any, error) {
		if !php.Truthy(service.Text("docker_compose_raw")) {
			return nil, nil
		}
		server, err := remote.LoadServer(u.Ctx, u.Tx, apiwrite.Int(service.Raw("server_id")))
		if err != nil {
			return nil, err
		}
		files, err := ReadForEdit(u, service, server)
		if err != nil {
			return nil, err
		}
		// PHP writes the files in the transaction of the caller too, so a refused change stops before the commit.
		files.inTx = func(_ context.Context, fn func(*apiwrite.Unit) error) error { return fn(u) }
		return files, files.Save(u.Ctx)
	}
}

// Reuse takes the variables that the legacy parser wrote, because PHP asks a secret manager only once.
func (f *Files) Reuse(written any) {
	if files, ok := written.(*Files); ok {
		f.lines, f.scopes = files.lines, files.scopes
	}
}

// ReadForEdit is Read for a save without a start. It leaves the new mounts outside the resource directory for the next start.
func ReadForEdit(u *apiwrite.Unit, service *apiwrite.Record, server *remote.Server) (*Files, error) {
	f, err := Read(u, service, server)
	if err == nil {
		f.skip = func(part *apiwrite.Record, mount *models.LocalFileVolume) bool {
			return storages.New(u, mount, part, service).IsOutside()
		}
	}
	return f, err
}

// Environment builds the lines of the .env file and asks the secret managers of the service. A secret that it cannot
// read is a *secretmanager.Error. Save calls it when the caller did not.
func (f *Files) Environment(ctx context.Context) error {
	if f.lines != nil {
		return nil
	}
	return f.inTx(ctx, f.environment)
}

// environment reads the variables in the order of the table, because the query of PHP has no order.
func (f *Files) environment(u *apiwrite.Unit) error {
	f.lines = nil
	for _, name := range f.names {
		f.lines = append(f.lines, "SERVICE_NAME_"+phpvalue.ASCIIUpper(strings.NewReplacer("-", "_", ".", "_").Replace(name))+"="+name)
	}
	owner, err := envvars.OwnerOf(u, f.Service)
	if err != nil {
		return err
	}
	rows, err := variables(u, f.Service)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(rows, func(row *models.EnvironmentVariable) bool { return row.Key == "COOLIFY_RESOURCE_UUID" }) {
		f.lines = append(f.lines, "COOLIFY_RESOURCE_UUID="+f.Service.UUID())
	}
	secrets := secretmanager.For(u, owner, notify.AppURL()+"/settings/advanced")
	source := f.Service.Text("docker_compose_raw")
	if f.Service.Raw("docker_compose_raw") == nil {
		source = f.Service.Text("docker_compose")
	}
	f.scopes = scopes(rows)
	// Magic variables come first and references to them second, so Docker Compose can resolve the others.
	groups := [3][]string{}
	for _, row := range rows {
		key := row.Key
		value, err := envvars.Value(u, row)
		if err != nil {
			return err
		}
		resolved, err := owner.Resolve(value, nil, envvars.Everything)
		if err != nil {
			return err
		}
		text, secret := "", false
		if resolved != nil {
			if text, secret, err = secrets.Resolve(row, *resolved); err != nil {
				return err
			}
		}
		if value == nil && !row.PreserveComposeNull && compose.UnsetVariable(source, key) {
			continue
		}
		line := key + "="
		if resolved != nil {
			exact, err := owner.UsesExactEscaping(row)
			if err != nil {
				return err
			}
			switch {
			case secret:
				line += secretmanager.Dotenv(text)
			case exact:
				line += dotenv(row, text)
			default:
				line += envvars.LegacyEscaped(row, text)
			}
		}
		group := 2
		switch {
		case strings.HasPrefix(key, "SERVICE_"):
			group = 0
		case value != nil && (strings.HasPrefix(*value, "$SERVICE_") || strings.HasPrefix(*value, "${SERVICE_")):
			group = 1
		}
		groups[group] = append(groups[group], line)
	}
	f.lines = append(f.lines, slices.Concat(groups[:]...)...)
	return nil
}

func variables(u *apiwrite.Unit, service *apiwrite.Record) ([]*models.EnvironmentVariable, error) {
	return models.List[models.EnvironmentVariable](u.Ctx, "ctid", "resourceable_type=$1 AND resourceable_id=$2", service.Model.Class, service.ID())
}

// scopes is composeEnvironmentVariableScopes(): the keys that only some Compose services get.
func scopes(rows []*models.EnvironmentVariable) map[string][]string {
	out := map[string][]string{}
	for _, row := range rows {
		if services, limited := row.ComposeServices.Decode().([]any); limited {
			names := []string{}
			for _, name := range services {
				names = append(names, apiwrite.String(name))
			}
			out[row.Key] = names
		}
	}
	return out
}

var dotenvEscapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// dotenv is escapeComposeEnvFileValue(). Only plain values allow $VAR of Docker Compose.
func dotenv(row *models.EnvironmentVariable, value string) string {
	start := phpvalue.TrimLeft(value)
	document := (strings.HasPrefix(start, "{") || strings.HasPrefix(start, "[")) && php.ValidJSON(value)
	escaped := dotenvEscapes.Replace(value)
	if document || row.IsLiteral || row.IsMultiline {
		escaped = strings.ReplaceAll(escaped, "$", `\$`)
	}
	return `"` + escaped + `"`
}

// Save is saveComposeConfigs(forStart: true).
func (f *Files) Save(ctx context.Context) error {
	document := f.Service.Text("docker_compose")
	if !php.Truthy(document) {
		return nil
	}
	server := f.content.Server
	prepare := []string{"mkdir -p " + f.Workdir}
	if !server.IsNonRoot() {
		prepare = []string{"mkdir -p /data/coolify && chmod 700 /data/coolify || true", prepare[0]}
	}
	if _, err := f.content.Remote.Run(ctx, server, prepare, remote.Opts{}); err != nil {
		return err
	}
	if err := f.content.Remote.WriteFile(ctx, server, f.Workdir+"/docker-compose.yml", document, remote.Opts{}); err != nil {
		return err
	}
	if err := f.Environment(ctx); err != nil {
		return err
	}
	// Each file gets its name after it is complete, so Docker Compose never reads a part of it.
	temporary, err := f.temporary(ctx, f.lines)
	if err != nil {
		return err
	}
	moves := []string{"mv " + temporary + " " + f.Workdir + "/.env"}
	for _, name := range f.names {
		temporary, err := f.temporary(ctx, f.linesFor(name))
		if err != nil {
			return err
		}
		moves = append(moves, "mv "+remote.Quote(temporary)+" "+remote.Quote(f.Workdir+"/"+compose.EnvironmentFile(name)))
	}
	if _, err := f.content.Remote.Run(ctx, server, moves, remote.Opts{}); err != nil {
		return err
	}
	return f.saveMounts(ctx)
}

// temporary writes an environment file with a random name.
func (f *Files) temporary(ctx context.Context, lines []string) (path string, err error) {
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return "", err
	}
	path = f.Workdir + "/" + id + ".env.tmp"
	return path, f.content.Remote.WriteFile(ctx, f.content.Server, path, strings.Join(lines, "\n"), remote.Opts{})
}

func (f *Files) linesFor(service string) []string {
	return slices.DeleteFunc(slices.Clone(f.lines), func(line string) bool {
		key, _, _ := strings.Cut(line, "=")
		services, limited := f.scopes[key]
		return limited && !slices.Contains(services, service)
	})
}

// saveMounts writes the new mounts now, so "docker compose up" does not create directories in their place. A mount that
// cannot be written does not stop the start.
func (f *Files) saveMounts(ctx context.Context) error {
	for _, part := range f.Parts {
		pending, err := f.mounts(ctx, part, " AND pending_initialization")
		if err != nil {
			return err
		}
		for _, mount := range pending {
			if f.skip != nil && f.skip(part, mount) {
				continue
			}
			adopted, err := f.content.Save(ctx, mount)
			if err == nil {
				err = f.update(ctx, mount, func(u *apiwrite.Unit, row *models.LocalFileVolume) error {
					if adopted != nil {
						if err := models.Update(u.Ctx, row, apiwrite.M("content", *adopted, "is_directory", false)); err != nil {
							return err
						}
					}
					return models.UpdateQuietly(u.Ctx, row, apiwrite.M("pending_initialization", false))
				})
			}
			if err := f.skipped(ctx, "prepare", mount, err); err != nil {
				return err
			}
		}
		mounts, err := f.mounts(ctx, part, "")
		if err != nil {
			return err
		}
		for _, mount := range mounts {
			if err := f.skipped(ctx, "save the host path of", mount, f.pin(ctx, mount)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *Files) skipped(ctx context.Context, action string, mount *models.LocalFileVolume, err error) error {
	if err != nil && ctx.Err() == nil {
		log.Printf("cannot %s storage %v of a service", action, mount.ID)
	}
	return ctx.Err()
}

func (f *Files) mounts(ctx context.Context, part *apiwrite.Record, where sqltext.SQL) (mounts []*models.LocalFileVolume, err error) {
	err = f.inTx(ctx, func(u *apiwrite.Unit) error {
		mounts, err = models.List[models.LocalFileVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2"+where, part.Model.Class, part.ID())
		return err
	})
	return mounts, err
}

func (f *Files) update(ctx context.Context, mount *models.LocalFileVolume, change func(*apiwrite.Unit, *models.LocalFileVolume) error) error {
	return f.inTx(ctx, func(u *apiwrite.Unit) error {
		row, err := models.Lock[models.LocalFileVolume](u.Ctx, mount.ID)
		if err != nil || row == nil {
			return err
		}
		return change(u, row)
	})
}

// pin is pinComposeHostPath(). Later starts mount the path that Docker Compose resolved now, also when the variable
// changes, so the data never moves without the user.
func (f *Files) pin(ctx context.Context, mount *models.LocalFileVolume) error {
	if mount.IsHostFile || !strings.Contains(mount.FsPath, "$") {
		return nil
	}
	path, isBind, err := f.bind(ctx, mount)
	if err != nil || !isBind {
		return err
	}
	return f.update(ctx, mount, func(u *apiwrite.Unit, row *models.LocalFileVolume) error {
		return models.UpdateQuietly(u.Ctx, row, apiwrite.M("fs_path", path, "variable_fs_path", nil))
	})
}

// bind is composeBindHostPath(). It is false for a storage that the Compose file does not mount.
func (f *Files) bind(ctx context.Context, mount *models.LocalFileVolume) (path string, isBind bool, err error) {
	i := slices.IndexFunc(f.Parts, func(part *apiwrite.Record) bool {
		return part.Model.Class == phpvalue.OrEmpty(mount.ResourceType) && mount.ResourceID != nil && part.ID() == *mount.ResourceID
	})
	if i < 0 {
		return "", false, errors.New("the storage has no resource")
	}
	name, source, target := f.Parts[i].Text("name"), mount.FsPath, phpvalue.OrEmpty(mount.MountPath)
	if !compose.MountsBind(f.Service.Text("docker_compose_raw"), name, target) {
		return "", false, nil
	}
	if err := compose.CheckBindSource(source); err != nil {
		return "", true, err
	}
	path, err = f.content.ServiceBind(ctx, f.Service.UUID(), name, source, target)
	return path, true, err
}

// EnsureContent writes the content files that are missing on the server and gives the commands that show the result in
// the log of the start. Without a part, it checks all parts.
func (f *Files) EnsureContent(ctx context.Context, part *apiwrite.Record) ([]string, error) {
	var mounts []*models.LocalFileVolume
	for _, p := range f.Parts {
		if part == nil || p.Model.Class == part.Model.Class && p.ID() == part.ID() {
			rows, err := f.mounts(ctx, p, "")
			if err != nil {
				return nil, err
			}
			mounts = append(mounts, rows...)
		}
	}
	if part == nil {
		slices.SortFunc(mounts, func(a, b *models.LocalFileVolume) int { return int(a.ID - b.ID) })
	}
	var commands []string
	_, err := f.content.Ensure(ctx, mounts, func(message, _ string) { commands = append(commands, "echo "+remote.Quote(message)) })
	return commands, err
}
