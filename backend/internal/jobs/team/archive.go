// Package team has the live jobs that copy volumes and host folders between servers, and the last
// step of a server migration.
package team

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"app/internal/live"
	"app/internal/remote"
)

const cloneDirectory = "/data/coolify/clone"

var (
	directoryName = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9._-]*\z`)
	mktempPath    = regexp.MustCompile(`\A/var/tmp/coolify-clone\.[A-Za-z0-9]{10}\z`)
)

// server loads a server as SerializesModels does: a deleted server still counts.
func server(ctx context.Context, d *live.Deps, id int64) (*remote.Server, error) {
	s, err := remote.LoadServerWithTrashed(ctx, d.DB, id)
	if errors.Is(err, remote.ErrServerNotFound) {
		err = live.ErrMissingModel
	}
	return s, err
}

func run(ctx context.Context, d *live.Deps, s *remote.Server, commands ...string) (string, error) {
	out, err := d.Remote.Run(ctx, s, commands, remote.Opts{})
	return out.Text, err
}

// stage creates the directory for an archive on the server. Scp reads and writes as the SSH user, and
// /data/coolify is closed to a non-root user on the Coolify host. The random name of mktemp keeps other
// local users from creating the path or a symlink first.
func stage(ctx context.Context, d *live.Deps, s *remote.Server, name string) (string, error) {
	if !s.IsNonRoot() {
		// The name can come from a stored volume name. Only a single directory name may become a path.
		if !directoryName.MatchString(name) {
			return "", fmt.Errorf("Could not create a clone directory on server %s: the name is not a valid directory name.", s.Name)
		}
		directory := cloneDirectory + "/" + name
		base, quoted := remote.Quote(cloneDirectory), remote.Quote(directory)
		_, err := run(ctx, d, s, "mkdir -p "+base, "chmod 700 "+base, "mkdir -p "+quoted, "chmod 700 "+quoted)
		return directory, err
	}
	directory, err := run(ctx, d, s, "mktemp -d /var/tmp/coolify-clone.XXXXXXXXXX")
	if err != nil {
		return "", err
	}
	if !mktempPath.MatchString(directory) {
		return "", fmt.Errorf("Could not create a temporary clone directory on server %s.", s.Name)
	}
	quoted := remote.Quote(directory)
	if _, err := run(ctx, d, s, "chown "+remote.Quote(s.User)+" "+quoted, "chmod 700 "+quoted); err != nil {
		unstage(ctx, d, s, directory)
		return "", err
	}
	return directory, nil
}

func unstage(ctx context.Context, d *live.Deps, s *remote.Server, directory string) {
	if _, err := d.Remote.Run(ctx, s, []string{"rm -rf " + remote.Quote(directory)}, remote.Opts{IgnoreErrors: true}); err != nil {
		log.Printf("live: cannot remove the clone directory on server %d", s.ID)
	}
}

// transfer packs data on one server and unpacks it on another. Coolify carries the archive, because the
// servers do not know each other.
type transfer struct {
	from, to         *remote.Server
	local            string // Directory below storage/app/tmp.
	fromName, toName string
	archive          string
	// pack and unpack get the quoted directory of the archive.
	pack, unpack func(directory string) []string
}

func (t transfer) run(ctx context.Context, d *live.Deps) error {
	temporary := filepath.Join(remote.ConfigFromEnv().StorageDir, "app/tmp", t.local, rand.Text())
	if err := os.MkdirAll(temporary, 0o755); err != nil {
		return err
	}
	var source, target string
	defer func() {
		if os.RemoveAll(temporary) != nil {
			log.Print("live: cannot remove the local clone directory")
		}
		if source != "" {
			unstage(ctx, d, t.from, source)
		}
		if target != "" {
			unstage(ctx, d, t.to, target)
		}
	}()
	directory, err := stage(ctx, d, t.from, t.fromName)
	if err != nil {
		return err
	}
	source = directory
	if _, err := run(ctx, d, t.from, t.pack(remote.Quote(source))...); err != nil {
		return err
	}
	if directory, err = stage(ctx, d, t.to, t.toName); err != nil {
		return err
	}
	target = directory
	local := filepath.Join(temporary, t.archive)
	if _, err := d.Remote.Download(ctx, t.from, source+"/"+t.archive, local, remote.Opts{}); err != nil {
		return err
	}
	if _, err := d.Remote.Upload(ctx, t.to, local, target+"/"+t.archive, remote.Opts{}); err != nil {
		return err
	}
	_, err = run(ctx, d, t.to, t.unpack(remote.Quote(target))...)
	return err
}

// parent is dirname().
func parent(path string) string {
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		if path == "" {
			return ""
		}
		return "/"
	}
	cut := strings.LastIndexByte(trimmed, '/')
	if cut < 0 {
		return "."
	}
	if trimmed = strings.TrimRight(trimmed[:cut], "/"); trimmed == "" {
		return "/"
	}
	return trimmed
}
