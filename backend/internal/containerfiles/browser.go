package containerfiles

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
)

// ErrName is the InvalidArgumentException for a name that leaves the folder.
var ErrName = error(Refusal("Invalid file name."))

// ChildPath is the path of an entry of a folder. It refuses a name that leaves the folder.
func ChildPath(folder, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", ErrName
	}
	if err := safePath(name, "file name"); err != nil {
		return "", err
	}
	return strings.TrimRight(folder, "/") + "/" + name, nil
}

// UploadName reduces the name of an uploaded file to one safe name.
func UploadName(name string) (string, error) {
	name = base(strings.ReplaceAll(name, `\`, "/"))
	if strings.Trim(name, ".") == "" {
		return "", ErrName
	}
	return name, nil
}

// base is basename().
func base(path string) string {
	path = strings.TrimRight(path, "/")
	return path[strings.LastIndexByte(path, '/')+1:]
}

// Crumb is a folder above the current one.
type Crumb struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

// Breadcrumbs are the folders from / to a path.
func Breadcrumbs(path string) []Crumb {
	crumbs, at := []Crumb{{"/", "/"}}, ""
	for segment := range strings.SplitSeq(path, "/") {
		// array_filter() also drops "0".
		if segment == "" || segment == "0" {
			continue
		}
		at += "/" + segment
		crumbs = append(crumbs, Crumb{segment, at})
	}
	return crumbs
}

var languages = map[string]string{
	"js": "javascript", "mjs": "javascript", "cjs": "javascript", "ts": "typescript", "json": "json", "php": "php", "py": "python", "rb": "ruby", "go": "go",
	"rs": "rust", "java": "java", "sh": "shell", "bash": "shell", "zsh": "shell", "yml": "yaml", "yaml": "yaml", "toml": "ini", "ini": "ini", "env": "ini",
	"conf": "ini", "cnf": "ini", "md": "markdown", "markdown": "markdown", "html": "html", "htm": "html", "xml": "xml", "svg": "xml", "css": "css", "scss": "scss",
	"sql": "sql", "dockerfile": "dockerfile",
}

var languagesByName = map[string]string{
	"dockerfile": "dockerfile", "containerfile": "dockerfile", ".gitignore": "ini", ".dockerignore": "ini", ".editorconfig": "ini", ".npmrc": "ini", ".gitconfig": "ini",
	".bashrc": "shell", ".bash_profile": "shell", ".bash_aliases": "shell", ".profile": "shell", ".zshrc": "shell", ".zprofile": "shell",
}

// Language is the Monaco language of a file name, or "".
func Language(name string) string {
	file := lower(base(name))
	if language := languagesByName[file]; language != "" {
		return language
	}
	if file == ".env" || strings.HasPrefix(file, ".env.") {
		return "ini"
	}
	_, extension, found := cutLast(file, ".")
	if !found {
		return ""
	}
	return languages[extension]
}

func cutLast(text, separator string) (before, after string, found bool) {
	i := strings.LastIndex(text, separator)
	if i < 0 {
		return text, "", false
	}
	return text[:i], text[i+len(separator):], true
}

// Listing is the content of a folder.
type Listing struct {
	Entries []Entry
	// Helper tells that the container has no usable shell, so its files are read through a helper container.
	Helper bool
	// Unavailable tells that the helper container did not work either.
	Unavailable bool
	// HelperError is a hint for the user, or "".
	HelperError string
}

var missingImage = regexp.MustCompile(`(?i)Unable to find image|failed to resolve reference|pull access denied|manifest unknown`)

// Browse lists a folder. A container without a usable shell is listed again through the helper container.
func (f *Filesystem) Browse(ctx context.Context, path string) (Listing, error) {
	entries, err := f.List(ctx, path)
	if _, ok := errors.AsType[*ErrShellUnavailable](err); !ok {
		if entries == nil {
			entries = []Entry{}
		}
		return Listing{Entries: entries, Helper: f.Helper}, err
	}
	if !f.Helper {
		other := *f
		other.Helper = true
		return other.Browse(ctx, path)
	}
	log.Printf("the file browser helper container of %s failed: %v", f.Container, err)
	listing := Listing{Entries: []Entry{}, Helper: true, Unavailable: true}
	if missingImage.MatchString(err.Error()) {
		listing.HelperError = "The server could not pull the Coolify helper image (" + f.Image + "). Check that the server can reach the registry."
	}
	return listing, nil
}
