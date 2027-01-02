package containerfiles

import (
	"context"
	"time"

	"app/internal/remote"
)

// UploadTo sends a file, or a folder as .tar.gz, from the server to a presigned URL. disposition is the header
// Content-Disposition that the URL was signed with.
func (f *Filesystem) UploadTo(ctx context.Context, path string, directory bool, url, disposition string) error {
	download, err := f.downloadCommand(ctx, path, directory)
	if err != nil {
		return err
	}
	script := "tmp=$(mktemp /tmp/coolify-download-XXXXXXXXXX) || exit 1; " +
		`trap 'rm -f "$tmp"' EXIT; ` +
		download + ` > "$tmp" && ` +
		"curl -fsS --retry 2 " + DispositionHeader(disposition) + ` -T "$tmp" ` + remote.Quote(url)
	_, err = f.Remote.Run(ctx, f.Server, []string{"sh -c " + remote.Quote(script)}, remote.Opts{Timeout: time.Hour})
	return err
}

// DispositionHeader is the curl option for the header Content-Disposition.
func DispositionHeader(disposition string) string {
	return "-H " + remote.Quote("Content-Disposition: "+disposition)
}
