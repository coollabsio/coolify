package projectconfig

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/gitclone"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/loadcompose"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

const (
	missingMark  = "__COOLIFY_CONFIG_MISSING__"
	tooLargeMark = "__COOLIFY_CONFIG_TOO_LARGE__"
)

// RepositoryFile is a file of the linked repository at one commit.
type RepositoryFile struct {
	Contents, Commit string
	Missing          bool
}

// Unreadable is the reason why the file of a repository could not be read. It has no credentials.
type Unreadable struct{ Reason string }

func (e Unreadable) Error() string { return e.Reason }

var (
	urlCredentials = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/@\s\v'"]+@`)
	newLine        = regexp.MustCompile("\r\n|[\n\v\f\r\u0085  ]")
	fullCommit     = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
)

// readScript prints the commit and the file as base64. It reads the Git objects, so the clone needs no checkout.
func readScript(path string) string {
	return "file=" + remote.Quote(strings.TrimLeft(path, "/")) + `; git rev-parse HEAD || exit 1; git ls-tree HEAD -- "$file" | { read -r mode type object path; case "$mode" in 100644|100755) ;; '') echo '` + missingMark +
		`'; exit 0 ;; 120000) echo 'coolify.json is a symbolic link. Use a regular file.' >&2; exit 1 ;; *) echo 'coolify.json is not a regular file.' >&2; exit 1 ;; esac; if [ "$(git cat-file -s "$object")" -gt ` +
		fmt.Sprint(maxBytes) + ` ]; then echo '` + tooLargeMark + `'; else git cat-file blob "$object" | base64 | tr -d '\n'; echo; fi; }`
}

// checkout reads the linked repository at one commit, with one set of credentials for all requests to the Git provider.
type checkout struct {
	link        *Link
	app         *apiwrite.Record // Unsaved, with the Git settings of the link.
	credentials *gitclone.Credentials
}

// newCheckout prepares a read. An empty commit reads the head of the branch.
func (l *Link) newCheckout(u *apiwrite.Unit, commit string) *checkout {
	app := u.New("application")
	if commit == "" {
		commit = "HEAD"
	}
	id := func(id *int64) any {
		if id == nil {
			return nil
		}
		return *id
	}
	for column, value := range map[string]any{"git_repository": phpvalue.Nullable(l.Repository), "git_branch": phpvalue.Nullable(l.Branch), "git_commit_sha": commit,
		"source_type": phpvalue.Nullable(l.SourceType), "source_id": id(l.SourceID), "private_key_id": id(l.PrivateKeyID), "base_directory": "/"} {
		app.SetRaw(column, value)
	}
	return &checkout{l, app, &gitclone.Credentials{DB: u.Effects.Writer, Write: u.Service, Client: gitsource.ForJob(u.Service, u.HTTP, u.Remote.Cache)}}
}

// ReadRepository is RepositoryFileReader::read(). It saves the open transaction before it connects to the server.
func (l *Link) ReadRepository(u *apiwrite.Unit, commit string) (*RepositoryFile, error) {
	return l.newCheckout(u, commit).read(u)
}

func (c *checkout) read(u *apiwrite.Unit) (*RepositoryFile, error) {
	noServer := Unreadable{"The link has no server to read the repository."}
	if c.link.ReadServerID == nil {
		return nil, noServer
	}
	if err := u.Commit(); err != nil {
		return nil, err
	}
	server, err := remote.LoadServer(u.Ctx, u.Effects.Writer, *c.link.ReadServerID)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, noServer
	}
	if server.IsTransferredAway() {
		return nil, Unreadable{`Server "` + server.Name + `" was transferred to another Coolify instance.`}
	}
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	id = "cfg-" + id
	defer u.Remote.Run(context.WithoutCancel(u.Ctx), server, []string{"rm -rf /tmp/" + id}, remote.Opts{IgnoreErrors: true})
	output, err := c.run(u, server, id)
	if err != nil {
		if u.Ctx.Err() != nil {
			return nil, u.Ctx.Err()
		}
		return nil, Unreadable{urlCredentials.ReplaceAllString(err.Error(), "$1***@")}
	}
	return parseRead(output)
}

func (c *checkout) run(u *apiwrite.Unit, server *remote.Server, id string) (string, error) {
	cache, err := u.Cache()
	if err != nil {
		return "", err
	}
	values, ok := cache.(remote.RedisCache)
	if !ok {
		return "", errors.New("no cache")
	}
	directory := "/tmp/" + id + "/checkout"
	clone, err := loadcompose.CheckoutCommand(u.Ctx, &loadcompose.Deps{Cache: values, Credentials: c.credentials}, c.app, id, directory, true, false)
	if err != nil {
		return "", err
	}
	output, err := u.Remote.Run(u.Ctx, server, []string{"rm -rf /tmp/" + id, "mkdir -p /tmp/" + id, "cd /tmp/" + id,
		"sh -c " + remote.Quote(clone), "cd " + directory, "sh -c " + remote.Quote(readScript(c.link.FilePath))}, remote.Opts{MaxAttempts: 3})
	return output.Text, err
}

func parseRead(output string) (*RepositoryFile, error) {
	lines := append(newLine.Split(strings.Trim(output, " \t\n\r\x00\v"), -1), "")
	file := &RepositoryFile{Commit: strings.TrimSpace(lines[0])}
	if !fullCommit.MatchString(file.Commit) {
		return nil, Unreadable{"Could not read the commit of the repository."}
	}
	switch payload := strings.TrimSpace(lines[1]); payload {
	case missingMark:
		file.Missing = true
	case tooLargeMark:
		return nil, Unreadable{"coolify.json is larger than 1 MiB."}
	default:
		contents, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, Unreadable{"Could not read coolify.json."}
		}
		file.Contents = string(contents)
	}
	return file, nil
}

// Push is a commit of the branch to plan.
type Push struct {
	Trigger string
	Commit  *string  // nil reads the head of the branch.
	Held    []string // Applications whose deployment waits for the plan.
}

func (p Push) commit() any {
	if p.Commit == nil {
		return nil
	}
	return *p.Commit
}

// PlanPush is PlanEnvironmentConfigJob: it reads the file of the branch, plans it, and applies it when the plan is safe.
func PlanPush(u *apiwrite.Unit, linkID int64, p Push) error {
	link, err := loadLink(u, linkID)
	if err != nil || link == nil {
		return err
	}
	if replaced, err := link.replaced(u, p); err != nil || replaced {
		return err
	}
	commit := ""
	if p.Commit != nil {
		commit = *p.Commit
	}
	file, failure := link.ReadRepository(u, commit)
	var unreadable Unreadable
	if failure != nil && !errors.As(failure, &unreadable) {
		return failure
	}
	var held []Held
	for _, application := range p.Held {
		held = append(held, Held{application, p.commit()})
	}
	// The read can take long. One plan of the link is published at a time, and only when no newer push came in meanwhile.
	return u.Block(fmt.Sprint("project-config:plan:", linkID), 2*time.Minute, time.Minute, func() error {
		link, err := loadLink(u, linkID)
		if err != nil {
			return err
		}
		if link == nil {
			return errors.New("the link was removed during its plan")
		}
		if replaced, err := link.replaced(u, p); err != nil || replaced {
			return err
		}
		var revision *models.EnvironmentConfigRevision
		switch {
		case failure != nil:
			revision, err = link.unplanned(u, p, p.commit(), unreadable.Reason, held)
		case file.Missing:
			revision, err = link.unplanned(u, p, file.Commit, "coolify.json was not found at "+link.FilePath+" on "+phpvalue.OrEmpty(link.Branch)+".", held)
		default:
			revision, err = WithoutActor(u, link).Record(File{Raw: file.Contents, Trigger: p.Trigger, Commit: file.Commit, Held: held})
		}
		if err != nil {
			return err
		}
		if err := SupersedeOlder(u, revision); err != nil {
			return err
		}
		return link.Settle(u, revision)
	})
}

func loadLink(u *apiwrite.Unit, id int64) (*Link, error) {
	link, err := models.Load[models.EnvironmentConfigLink](u.Ctx, "id=$1", id)
	if err != nil || link == nil {
		return nil, err
	}
	return LinkOf(u, link)
}

// replaced records a skipped revision when a newer push of the branch replaced this one. Its held deployments wait for the
// newest push.
func (l *Link) replaced(u *apiwrite.Unit, p Push) (bool, error) {
	newest := l.PendingCommitSha
	if p.Commit == nil || newest == nil || *newest == *p.Commit {
		return false, nil
	}
	if _, err := models.Create[models.EnvironmentConfigRevision](u.Ctx, apiwrite.M("link_id", l.ID, "trigger", p.Trigger, "commit_sha", *p.Commit, "status", Skipped, "error", "A newer push replaced this one.")); err != nil {
		return false, err
	}
	if len(p.Held) > 0 {
		l.queuePlan(u, handoff.Args{"trigger": p.Trigger, "commit": *newest, "heldApplicationUuids": p.Held})
	}
	return true, nil
}

func (l *Link) unplanned(u *apiwrite.Unit, p Push, commit any, reason string, held []Held) (*models.EnvironmentConfigRevision, error) {
	return models.Create[models.EnvironmentConfigRevision](u.Ctx, apiwrite.M("link_id", l.ID, "trigger", p.Trigger, "commit_sha", commit, "status", Failed, "error", reason, "held_deployments", heldValue(held)))
}
