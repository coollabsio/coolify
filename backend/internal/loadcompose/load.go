// Package loadcompose reads the Compose file of an application from its Git repository, as
// Application::loadComposeFile() does. The server of the application clones the repository without a checkout.
package loadcompose

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	_ "app/internal/application" // The model events of the application.
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/envvars"
	"app/internal/gitclone"
	"app/internal/gitsource"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/models"
)

// Deps are the parts of live.Deps that the load needs.
type Deps struct {
	DB     *sqltext.DB
	Remote *remote.Runner
	HTTP   *outbound.Client
	Write  *apiwrite.Service
	Cache  remote.RedisCache
	// Credentials are the ones that a deployment uses already. Nil reads them.
	Credentials *gitclone.Credentials
}

// ErrNotFound is returned for an application that does not exist.
var ErrNotFound = errors.New("the application does not exist")

// Options are the arguments of loadComposeFile() for a record that LoadInto changes.
type Options struct {
	// Unit keeps the file and parser writes in the API update transaction. A failed reload rolls back the whole request.
	Unit *apiwrite.Unit
	// BaseDirectory and Location are the values that the application gets when Coolify cannot use the file. Nil keeps
	// the ones of the record.
	BaseDirectory, Location any
	// PageOpen is a load that no user asked for. It refuses each new reference to a shared variable.
	PageOpen bool
}

type load struct {
	*Deps
	Options
	app                 *apiwrite.Record
	pending             map[string]any // The unsaved changes of the record. The first save of the load has them.
	shallow, submodules bool
	server              *remote.Server
	repository          *repository
	id                  string // Of the folder below /tmp on the server.
	directory, file     string // base_directory without a slash at the end, and docker_compose_location.
}

// Load reads the Compose file of an application, checks it, saves it and parses it. Its errors have the HTML that PHP
// shows to the user.
func Load(ctx context.Context, d *Deps, applicationID int64) error {
	l := &load{Deps: d}
	_, err := l.load(ctx, applicationID)
	return err
}

// LoadInto is $application->loadComposeFile() for a record that can have unsaved changes. The load saves them, also when it
// refuses the file. It gives the parsed file. Callers that already hold the application lock must supply Unit.
func LoadInto(ctx context.Context, d *Deps, app *apiwrite.Record, o Options) (*php.Array, error) {
	l := &load{Deps: d, Options: o, app: app, pending: map[string]any{}}
	for _, column := range app.Dirty() {
		l.pending[column] = app.Raw(column)
	}
	return l.load(ctx, app.ID())
}

func (l *load) load(ctx context.Context, applicationID int64) (*php.Array, error) {
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	l.id = id
	if err := l.read(ctx, applicationID); err != nil {
		return nil, err
	}
	l.repository, err = newRepository(ctx, l.Deps, l.app, id)
	// PHP adds its summary only to a RuntimeException.
	if clock, connection := (*gitsource.ClockError)(nil), (*outbound.ConnectionError)(nil); errors.As(err, &clock) || errors.As(err, &connection) {
		return nil, err
	}
	if err == nil {
		_, err = l.run(ctx, false, l.repository.probe())
	}
	if err != nil {
		const summary = "Failed to read Git source."
		return nil, errors.New(summary + " Please verify repository access and try again." + l.reason(summary, err.Error()))
	}
	source, err := l.content(ctx)
	if err == nil {
		err = l.check(source)
	}
	var document *php.Array
	if err == nil {
		document, err = l.save(ctx, source)
	}
	if refused := (*unusable)(nil); errors.As(err, &refused) {
		if l.Unit != nil {
			return nil, refused.error
		}
		return nil, cmp.Or(l.restore(ctx), refused.error)
	}
	return document, err
}

// unusable is an error of the file, after which PHP restores the application.
type unusable struct{ error }

// restore saves the application with its earlier place of the file.
func (l *load) restore(ctx context.Context) error {
	if len(l.pending) == 0 {
		return nil
	}
	return l.inTx(ctx, func(u *apiwrite.Unit) error {
		if err := l.lock(u); err != nil {
			return err
		}
		for column, value := range map[string]any{"base_directory": l.BaseDirectory, "docker_compose_location": l.Location} {
			if value != nil {
				l.app.SetRaw(column, value)
			}
		}
		return u.Save(l.app)
	})
}

// lock locks the application and reads it again. The unsaved changes stay.
func (l *load) lock(u *apiwrite.Unit) error {
	if err := lock(u, l.app); err != nil {
		return err
	}
	for column, value := range l.pending {
		l.app.SetRaw(column, value)
	}
	return nil
}

func (l *load) inTx(ctx context.Context, fn func(*apiwrite.Unit) error) error {
	if l.Unit != nil {
		return fn(l.Unit)
	}
	return l.Write.InTx(ctx, fn)
}

func (l *load) read(ctx context.Context, id int64) error {
	var server sql.NullInt64
	err := l.inTx(ctx, func(u *apiwrite.Unit) error {
		if l.app == nil {
			// A queued job also gets an application in the trash.
			rows, err := u.ListTrashed("application", "id", "id=$1", id)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return ErrNotFound
			}
			l.app = rows[0]
		}
		settings, err := models.List[models.ApplicationSetting](u.Ctx, "id", "application_id=$1", id)
		if err != nil {
			return err
		}
		if len(settings) > 0 {
			l.shallow = settings[0].IsGitShallowCloneEnabled
			l.submodules = settings[0].IsGitSubmodulesEnabled
		}
		return u.Tx.QueryRowContext(ctx, `SELECT coalesce(d.server_id, w.server_id) FROM applications a
 LEFT JOIN standalone_dockers d ON d.id=a.destination_id AND a.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=a.destination_id AND a.destination_type='App\Models\SwarmDocker' WHERE a.id=$1`, id).Scan(&server)
	})
	if err != nil {
		return err
	}
	l.directory, l.file = strings.TrimRight(l.app.Text("base_directory"), "/"), l.app.Text("docker_compose_location")
	l.server, err = remote.LoadServer(ctx, l.DB, server.Int64)
	return err
}

func (l *load) run(ctx context.Context, ignoreErrors bool, commands ...string) (string, error) {
	output, err := l.Remote.Run(ctx, l.server, commands, remote.Opts{IgnoreErrors: ignoreErrors})
	return output.Text, err
}

// content reads the file, and resolves its includes.
func (l *load) content(ctx context.Context) (source string, err error) {
	defer func() {
		if err != nil {
			err = &unusable{err}
		}
	}()
	folder := "/tmp/" + l.id
	source, err = l.fetch(ctx, folder)
	// The folder also goes away when the job was cancelled.
	if _, cleanupErr := l.run(context.WithoutCancel(ctx), true, "rm -rf "+folder); cleanupErr != nil && err == nil {
		err = cleanupErr
	}
	if err == nil {
		return source, nil
	}
	place := l.place()
	if refused := (*Refused)(nil); errors.As(err, &refused) {
		return "", &Refused{phpvalue.EscapeHTML("The Docker Compose file at " + place + " has an include that Coolify cannot use, so Coolify did not load it. " + refused.Message)}
	}
	text := err.Error()
	switch {
	case strings.Contains(text, "The Docker Compose file is a symbolic link."):
		return "", errors.New("Docker Compose file at " + place + " is a symbolic link. Coolify reads only regular files from the repository. Commit the file itself instead of a link to it.")
	case strings.Contains(text, "No such file"):
		return "", errors.New("Docker Compose file not found at: " + place + "<br><br>Check if you used the right extension (.yaml or .yml) in the compose file name.")
	case strings.Contains(text, "fatal: repository") && strings.Contains(text, "does not exist"):
		if l.repository.deployKey {
			return "", errors.New("Your deploy key does not have access to the repository. Please check your deploy key and try again.")
		}
		return "", errors.New("Repository does not exist. Please check your repository URL and try again.")
	case strings.Contains(text, "exceeds the 5 MiB size limit"):
		return "", err
	}
	const summary = "Failed to read the Docker Compose file from the repository."
	return "", errors.New(summary + l.reason(summary, text))
}

func (l *load) fetch(ctx context.Context, folder string) (string, error) {
	checkout := folder + "/checkout"
	file := strings.TrimLeft(l.directory+l.file, "/")
	enter := ""
	if l.submodules {
		enter = enterSubmodule
	}
	git := l.repository.gitCommand()
	// The read is in the script of the clone, because git downloads the content of the file only now, and a private key
	// exists only until the script exits. File descriptor 3 keeps stdout for the file.
	read := "file=" + remote.Quote(file) + "; " + enter + ` git ls-tree HEAD -- "$file" | { read -r mode type object path; case "$mode" in 100644|100755) ;; ` +
		`120000) echo 'The Docker Compose file is a symbolic link.' >&2; exit 1 ;; *) echo 'No such file' >&2; exit 1 ;; esac; ` +
		fmt.Sprintf(`if [ "$(%s cat-file -s "$object" </dev/null)" -gt %d ]; then echo '%s'; else %s cat-file blob "$object" </dev/null; fi; }`, git, maxSize, tooLarge, git)
	// mkdir fails when the folder exists, so no other user of the server can prepare it.
	source, err := l.run(ctx, false, "mkdir -m 700 "+folder, "sh -c "+remote.Quote("cd "+folder+" || exit 1; exec 3>&1; "+l.checkout(checkout, file, false)+
		" && cd "+checkout+" && exec >&3 3>&- && { "+read+"; }"))
	if err != nil {
		return "", err
	}
	if source == tooLarge || len(source) > maxSize {
		return "", errors.New("Docker Compose file exceeds the 5 MiB size limit.")
	}
	if !HasIncludes(source) {
		return source, nil
	}
	// Later commands read the included files, after the credentials are gone, so this clone has every file.
	if _, err := l.run(ctx, false, "sh -c "+remote.Quote("cd "+folder+" || exit 1; rm -rf "+checkout+" && "+l.checkout(checkout, file, true))); err != nil {
		return "", err
	}
	return flattener{run: l.run, checkout: checkout, flat: folder + "/flat"}.flatten(ctx, file, strings.Trim(l.directory, "/"))
}

// checkout clones the repository, and the one submodule that contains the Compose file.
func (l *load) checkout(directory, file string, withContents bool) string {
	command := l.repository.clone(directory, l.shallow, l.submodules, withContents)
	if !l.submodules {
		return command
	}
	depth := ""
	if l.shallow {
		depth = " --depth=1"
	}
	return command + " && cd " + remote.Quote(directory) + " && git read-tree HEAD && git ls-files -s | while read -r mode object stage path; do " +
		`if [ "$mode" = 160000 ]; then case ` + remote.Quote(file) + ` in "$path"/*) ` + l.repository.gitCommand() + " submodule update --init --recursive" + depth +
		` -- "$path" >/dev/null || exit 1 ;; esac; fi; done`
}

func (l *load) place() string {
	return l.directory + l.file + " (branch: " + l.app.Text("git_branch") + ")"
}

func (l *load) check(source string) error {
	if !php.Truthy(source) {
		return &unusable{errors.New("Docker Compose file at " + l.place() + " is empty.<br><br>Check that the file in the repository has content and that your changes are committed and pushed.")}
	}
	if err := compose.Validate(source); err != nil {
		return &unusable{&Refused{phpvalue.EscapeHTML("The Docker Compose file at " + l.place() + " is not safe to use, so Coolify did not load it. " + err.Error())}}
	}
	return nil
}

func (l *load) save(ctx context.Context, source string) (*php.Array, error) {
	return l.store(ctx, source, func(u *apiwrite.Unit) error {
		owner, err := envvars.OwnerOf(u, l.app)
		if err != nil {
			return err
		}
		// A user must load a new reference to a shared variable, a deployment cannot add one.
		deny := envvars.DenyWithoutUser
		if l.PageOpen {
			deny = envvars.DenyAlways
		}
		err = owner.AuthorizeComposeReferences(l.app.Text("docker_compose_raw"), source, deny)
		if invalid := (*apiwrite.ValidationError)(nil); errors.As(err, &invalid) {
			return &unusable{&Refused{phpvalue.EscapeHTML("Coolify did not load the Docker Compose file at " + l.place() + ". " + invalid.Message)}}
		}
		return err
	})
}

// Store is saveLoadedComposeFile() for a file that the caller checked. It reads the application again.
func Store(ctx context.Context, write *apiwrite.Service, app *apiwrite.Record, source string) error {
	_, err := (&load{Deps: &Deps{Write: write}, app: app}).store(ctx, source, func(*apiwrite.Unit) error { return nil })
	return err
}

func (l *load) store(ctx context.Context, source string, check func(u *apiwrite.Unit) error) (document *php.Array, err error) {
	app := l.app
	// PHP keeps the file when the parser fails, so the parser has its own transaction.
	if err := l.inTx(ctx, func(u *apiwrite.Unit) error {
		if err := l.lock(u); err != nil {
			return err
		}
		if err := check(u); err != nil {
			return err
		}
		if err := app.Set("docker_compose_raw", source); err != nil {
			return err
		}
		if l.Unit != nil {
			return u.SaveWithoutAudit(app)
		}
		return u.Save(app)
	}); err != nil {
		return nil, err
	}
	err = l.inTx(ctx, func(u *apiwrite.Unit) (err error) {
		if err := lock(u, app); err != nil {
			return err
		}
		if document, err = composestore.ParseApplication(u, app, compose.ApplicationParse{}); err != nil {
			return err
		}
		if err := u.Refresh(app); err != nil {
			return err
		}
		domains := app.Text("docker_compose_domains")
		services := document.Array("services")
		if !php.Truthy(domains) || services == nil || services.Len() == 0 {
			return nil
		}
		var kept any
		if text := compose.DomainsOfServices(domains, services.StringKeys()); text != nil {
			kept = *text
		}
		if err := app.Set("docker_compose_domains", kept); err != nil {
			return err
		}
		if l.Unit != nil {
			return u.SaveWithoutAudit(app)
		}
		return u.Save(app)
	})
	return document, err
}

// lock locks the application and reads it again.
func lock(u *apiwrite.Unit, app *apiwrite.Record) error {
	found, err := u.Exists("(SELECT 1 FROM applications WHERE id=$1 FOR UPDATE) a", app.ID())
	if err == nil && !found {
		err = ErrNotFound
	}
	if err != nil {
		return err
	}
	return u.Refresh(app)
}

var (
	urlCredential = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s\v@'"]+@`)
	// Git and SSH print these around the real cause.
	gitNoise = []string{"Cloning into", "Warning: Permanently added", "Control socket connect(", "ControlSocket ", "mux_client_",
		"Please make sure you have the correct access rights", "and the repository exists."}
	brokenConnection = []string{"RPC failed", "early EOF", "unexpected disconnect while reading sideband packet"}
)

// reason is gitFailureReason(): the last lines of the error for the user, without the credentials in URLs.
func (l *load) reason(summary, text string) string {
	text = urlCredential.ReplaceAllString(phpvalue.Trim(text), "$1***@")
	log.Printf("%s Application %s, server %s: %s", summary, l.app.UUID(), l.server.UUID, text)
	const fetchKey = " Open Source > SSH host keys and use Fetch current host key. Compare the fingerprint with the Git host administrator before you accept it."
	if strings.Contains(text, "you have requested strict checking") {
		return "<br><br>Reason: " + phpvalue.EscapeHTML("No SSH host key is saved for this Git host, and the SSH client on the server (OpenSSH older than 7.6) cannot trust a new host key on first use."+fetchKey)
	}
	if strings.Contains(text, "Host key verification failed") {
		return "<br><br>Reason: " + phpvalue.EscapeHTML("The Git host sent an SSH host key that is not the saved or published key."+fetchKey)
	}
	var lines, shown []string
	for line := range strings.SplitSeq(text, "\n") {
		if line = phpvalue.Trim(line); !php.Truthy(line) {
			continue
		}
		lines = append(lines, line)
		if !hasAny(line, gitNoise, strings.HasPrefix) {
			shown = append(shown, line)
		}
	}
	shown = shown[max(0, len(shown)-10):]
	if len(shown) == 0 && len(lines) > 0 {
		shown = lines[len(lines)-1:]
	}
	hint := ""
	if hasAny(text, brokenConnection, strings.Contains) {
		hint = "The connection to the Git host broke while the server downloaded the repository. This is a network problem between the server and the Git host (for example a firewall, proxy, NAT, MTU, or a timeout of the Git host). Try again."
		if !l.shallow {
			hint += " For a large repository, set Clone depth to Shallow clone on the Advanced page of the application."
		}
		hint = "<br><br>" + phpvalue.EscapeHTML(hint)
	}
	if len(shown) == 0 {
		return hint
	}
	for i, line := range shown {
		shown[i] = phpvalue.EscapeHTML(phpvalue.Shorten(line, 300))
	}
	return hint + "<br><br>Reason: " + strings.Join(shown, "<br>")
}

func hasAny(text string, parts []string, matches func(string, string) bool) bool {
	for _, part := range parts {
		if matches(text, part) {
			return true
		}
	}
	return false
}
