package storageprobe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"path"
	"slices"
	"strings"

	"app/internal/outbound"
)

// Files is S3Storage::filesystem() of an SFTP, FTPS or WebDAV storage: the parts that restores, retention and deletions
// need. Names are relative to the base path. Close it.
type Files struct{ fileDisk }

type fileDisk interface {
	disk
	isFile(name string) (bool, error)
	isDirectory(name string) (bool, error)
	size(name string) (int64, error)
	// download fails when the server sends more than size bytes.
	download(name string, to io.Writer, size int64) error
}

// emptyDirectories is DeletesEmptyDirectories. The server refuses a directory with content, so a file that another
// backup writes at the same time stays. The result is false when the server refused.
type emptyDirectories interface {
	removeEmptyDirectory(name string) (bool, error)
}

// Open connects with the first request. An SFTP storage needs its saved host key.
func Open(ctx context.Context, client *outbound.Client, s Storage) (*Files, error) {
	if s.Type == "sftp" && s.HostKey == "" {
		return nil, errors.New(HostKeyMissing)
	}
	base, err := s.basePath()
	if err != nil {
		return nil, err
	}
	d, err := open(ctx, client, s, base)
	if err != nil {
		return nil, err
	}
	return &Files{d}, nil
}

func (f *Files) Close() { f.close() }

// Exists is true for a file and for a directory.
func (f *Files) Exists(name string) (bool, error) {
	name, err := normalized(name)
	if err != nil {
		return false, err
	}
	return f.exists(name)
}

func (f *Files) exists(name string) (bool, error) {
	if found, err := f.isFile(name); err != nil || found {
		return found, err
	}
	return f.isDirectory(name)
}

func (f *Files) Size(name string) (int64, error) {
	name, err := normalized(name)
	if err != nil {
		return 0, err
	}
	return f.size(name)
}

// Download writes a file that has the size that Size returned. A file that got shorter is an error.
func (f *Files) Download(name string, to io.Writer, size int64) error {
	name, err := normalized(name)
	if err != nil {
		return err
	}
	counted := &counter{Writer: to}
	if err := f.download(name, counted, size); err != nil {
		return err
	}
	if counted.written != size {
		return fmt.Errorf("The storage sent %d of %d bytes.", counted.written, size)
	}
	return nil
}

type counter struct {
	io.Writer
	written int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.written += int64(n)
	return n, err
}

// Remove deletes one file without a check.
func (f *Files) Remove(name string) error {
	name, err := normalized(name)
	if err != nil {
		return err
	}
	return f.remove(name)
}

// Delete removes files and then their directories that are empty now. A file that is gone counts as deleted.
func (f *Files) Delete(ctx context.Context, names []string) error {
	var directories []string
	for _, name := range names {
		if directory := path.Dir(strings.Trim(name, "/")); !slices.Contains(directories, directory) {
			directories = append(directories, directory)
		}
		name, err := normalized(name)
		if err != nil {
			return err
		}
		found, err := f.exists(name)
		if err == nil && found {
			err = f.remove(name)
		}
		if err != nil {
			return err
		}
	}
	d, ok := f.fileDisk.(emptyDirectories)
	if !ok {
		return nil
	}
	for _, directory := range directories {
		for directory != "." && directory != "" {
			removed, err := d.removeEmptyDirectory(directory)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				log.Print("storageprobe: cannot delete an empty backup directory")
			}
			if !removed {
				break
			}
			directory = path.Dir(directory)
		}
	}
	return nil
}

// normalized is WhitespacePathNormalizer of Flysystem. It refuses a path that leaves the base path.
func normalized(name string) (string, error) {
	if HasControlCharacters(name) {
		return "", errors.New("Corrupted path detected: " + name)
	}
	var parts []string
	for part := range strings.SplitSeq(strings.ReplaceAll(name, `\`, "/"), "/") {
		switch part {
		case "", ".":
		case "..":
			if len(parts) == 0 {
				return "", errors.New("Path traversal detected: " + name)
			}
			parts = parts[:len(parts)-1]
		default:
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/"), nil
}
