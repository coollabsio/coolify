// Package nodesetup turns a host into a Node: the checks before it is added, its place in a cluster, and the installation of Podman
// and Sentinel over SSH.
package nodesetup

import (
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"app/internal/clusternode"
	"app/internal/remote"
	"app/models"
)

// podmanVersion and its checksums in scripts/prepare.sh belong together. They come from the SHA256SUMS file of the release at
// github.com/coollabsio/podman.
const podmanVersion = "6.2.1"

//go:embed scripts
var scripts embed.FS

// script fills the placeholders "@@name@@" of a file. The caller quotes the values.
func script(name string, values ...string) string {
	text, err := scripts.ReadFile("scripts/" + name)
	if err != nil {
		panic(err)
	}
	for i := 0; i+1 < len(values); i += 2 {
		values[i] = "@@" + values[i] + "@@"
	}
	return strings.NewReplacer(values...).Replace(string(text))
}

func encoded(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }

// oneCommand lets a user without root run the whole script with one sudo, because the runner adds sudo to each command.
func oneCommand(script string) string {
	return "printf %s " + remote.Quote(encoded(script)) + " | base64 -d | bash"
}

func hostCommand(node *models.Node, script string) string {
	if node.User == "root" {
		return script
	}
	return oneCommand(script)
}

func run(ctx context.Context, runner *remote.Runner, node *models.Node, command string, timeout time.Duration) (string, error) {
	out, err := runner.Run(ctx, clusternode.SSH(node), []string{command}, remote.Opts{Timeout: timeout, DisableMultiplexing: true})
	return out.Text, err
}

// Failure is a failed step of the installation. Shown is for the user, and Detail can have the output of the server.
type Failure struct{ Shown, Detail string }

func (f *Failure) Error() string { return strings.TrimSpace(f.Shown + "\n" + f.Detail) }

// Problem is a refused action of the user. Without a field, it is about the state of the server.
type Problem struct{ Field, Message string }

func (p *Problem) Error() string { return p.Message }

var errGone = errors.New("the server no longer exists")
