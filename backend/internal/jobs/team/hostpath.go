package team

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
)

func init() {
	live.Register("HostPathCloneJob", cloneHostPath, live.Options{Timeout: time.Hour})
}

func cloneHostPath(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		SourcePath   string           `json:"sourcePath"`
		TargetPath   string           `json:"targetPath"`
		SourceServer handoff.ModelRef `json:"sourceServer"`
		TargetServer handoff.ModelRef `json:"targetServer"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	from, err := server(ctx, d, args.SourceServer.ID)
	if err != nil {
		return err
	}
	to, err := server(ctx, d, args.TargetServer.ID)
	if err != nil {
		return err
	}
	source, target := remote.Quote(args.SourcePath), remote.Quote(args.TargetPath)
	create := []string{"mkdir -p " + remote.Quote(parent(args.TargetPath)), "mkdir -p " + target}
	if from.ID == to.ID {
		if args.SourcePath == args.TargetPath {
			return nil
		}
		_, err := run(ctx, d, from, append(create,
			"docker run --rm -v "+source+":/source:ro -v "+target+":/target alpine sh -c 'cp -a /source/. /target/'")...)
		return err
	}
	const archive = "hostpath-data.tar.gz"
	name := "hostpath-" + rand.Text()
	return transfer{
		from: from, to: to, local: "hostpath-clones", fromName: name, toName: name, archive: archive,
		pack: func(directory string) []string {
			return []string{"test -e " + source,
				"docker run --rm -v " + source + ":/source:ro -v " + directory + ":/clone alpine sh -c 'cd /source && tar czf /clone/" + archive + " .'"}
		},
		unpack: func(directory string) []string {
			return append(create, "docker run --rm -v "+target+":/target -v "+directory+":/clone alpine sh -c 'cd /target && tar xzf /clone/"+archive+"'")
		},
	}.run(ctx, d)
}
