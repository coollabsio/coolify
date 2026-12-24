package dockerconf

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/remote"
)

// Delete is LocalFileVolume::deleteStorageOnServer() for one server. It never deletes a path outside the resource
// directory, a host file, or a file that the Compose file does not mount anymore.
func (f Files) Delete(ctx context.Context, volume *apiwrite.Record) error {
	if apiwrite.Bool(volume.Raw("is_host_file")) || volume.Raw("compose_status") == "detached" {
		return nil
	}
	t, err := f.target(ctx, volume)
	if err != nil {
		return err
	}
	if t.directory == "" {
		if t.bind || apiwrite.Bool(volume.Raw("is_directory")) {
			return nil
		}
		return f.AssertNoSymlink(ctx, t.path)
	}
	for _, directory := range []string{t.directory, f.Directories[0]} {
		if err := f.AssertConfined(ctx, directory, t.path); err != nil {
			return err
		}
	}
	quoted := remote.Quote(t.path)
	isFile, err := f.run(ctx, false, "test -f "+quoted+" && echo OK || echo NOK")
	if err != nil {
		return err
	}
	isDirectory, err := f.run(ctx, false, "test -d "+quoted+" && echo OK || echo NOK")
	if err != nil {
		return err
	}
	remove := "rm -rf " + quoted + " > /dev/null 2>&1 || true"
	switch {
	case t.path == "/":
	case isFile == "OK":
		_, err = f.run(ctx, false, remove)
	case isDirectory == "OK":
		_, err = f.run(ctx, false, remove, "rmdir "+quoted+" > /dev/null 2>&1 || true")
	}
	return err
}
