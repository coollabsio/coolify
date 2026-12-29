package loadcompose

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/phpvalue"
	"app/internal/remote"
)

const (
	maxSize   = 5 * 1024 * 1024 // Application::MAX_DOCKER_COMPOSE_SIZE_BYTES
	tooLarge  = "__COOLIFY_COMPOSE_TOO_LARGE__"
	maxFiles  = 20
	oldestTag = "2.25.0" // Older versions of Docker Compose read env_file and make the paths absolute.
)

// enterSubmodule goes into the Git submodule that contains $file, and strips the path of the submodule from $file.
const enterSubmodule = `while sub=$(git ls-tree -r HEAD | while read -r mode type object path; do ` +
	`if [ "$mode" = 160000 ]; then case "$file" in "$path"/*) echo "$path"; break ;; esac; fi; done) && [ -n "$sub" ]; ` +
	`do { cd "$sub" && [ -e .git ]; } || { echo "The Git submodule $sub is not checked out." >&2; exit 1; }; file="${file#"$sub"/}"; done;`

// Refused is a DeploymentException: the repository has a Compose file or an include that Coolify does not use.
type Refused struct{ Message string }

func (r *Refused) Error() string { return r.Message }

func refuse(format string, args ...any) error { return &Refused{fmt.Sprintf(format, args...)} }

// HasIncludes tells if a Compose file has an include section.
func HasIncludes(source string) bool {
	document, err := compose.ParseWithoutTags(source)
	file, _ := document.(*php.Array)
	return err == nil && file != nil && file.Has("include")
}

// flattener is ComposeIncludeFlattener: it makes one Compose file of a file with includes. Docker Compose does the
// merge, but it sees only the files that Coolify checked and copied to an empty folder.
type flattener struct {
	run            func(ctx context.Context, ignoreErrors bool, commands ...string) (string, error)
	checkout, flat string
}

// Flatten resolves the includes of file in a checkout of the repository, with flat as an empty directory outside of it.
// run runs the commands where the checkout is. A *Refused is an include that Coolify does not use.
func Flatten(ctx context.Context, run func(ctx context.Context, ignoreErrors bool, commands ...string) (string, error), checkout, flat, file, directory string) (string, error) {
	return flattener{run: run, checkout: checkout, flat: flat}.flatten(ctx, file, directory)
}

// include is a file, and the directory from which Docker Compose resolves the paths in it.
type include struct{ file, directory string }

// flatten resolves the includes of file. Both paths are in the repository.
func (f flattener) flatten(ctx context.Context, file, directory string) (string, error) {
	version, err := f.run(ctx, true, "docker compose version --short")
	if err != nil {
		return "", err
	}
	version = strings.TrimLeft(phpvalue.Trim(version), "v")
	if !fullVersion.MatchString(version) || phpvalue.CompareVersions(version, oldestTag) < 0 {
		found := "no Docker Compose"
		if version != "" {
			found = "Docker Compose " + version
		}
		return "", refuse("The include section needs Docker Compose %s or later on the server. The server has %s.", oldestTag, found)
	}
	pending := []include{{file, directory}}
	files := []string{file}
	contents := map[string]string{}
	var envFiles []string
	for i := 0; i < len(pending); i++ {
		current := pending[i]
		if _, read := contents[current.file]; !read {
			if contents[current.file], err = f.copy(ctx, current.file); err != nil {
				return "", err
			}
		}
		parsed, _ := compose.ParseWithoutTags(contents[current.file])
		document, _ := parsed.(*php.Array)
		if document == nil {
			return "", refuse("%s is not a Docker Compose file.", current.file)
		}
		if part, unreadable := UnreadablePart(document); unreadable {
			return "", refuse("%s has \"%s\", which Coolify cannot check. Write the key as plain text.", current.file, part)
		}
		next, env, err := includes(document, current.directory)
		if err != nil {
			return "", err
		}
		extended, err := extends(document, current.directory)
		if err != nil {
			return "", err
		}
		for _, entry := range slices.Concat(next, extended) {
			if slices.Contains(pending, entry) {
				continue
			}
			if !slices.Contains(files, entry.file) {
				if len(files) >= maxFiles {
					return "", refuse("A Docker Compose file can include and extend at most %d files.", maxFiles-1)
				}
				files = append(files, entry.file)
			}
			pending = append(pending, entry)
		}
		for _, file := range env {
			if !slices.Contains(envFiles, file) {
				envFiles = append(envFiles, file)
			}
		}
	}
	merged, err := f.merge(ctx, file, directory, envFiles)
	if err != nil {
		return "", err
	}
	parsed, err := yaml.ParseWith(merged, yaml.ParseOptions{})
	if err != nil {
		return "", err
	}
	document, _ := parsed.(*php.Array)
	if document == nil {
		return "", errors.New("docker compose config returned no Compose file.")
	}
	markBindSources(document)
	merged = yaml.Dump(document, yaml.Options{Inline: 10, Indent: 2})
	if len(merged) > maxSize {
		return "", errMergedSize
	}
	return merged, nil
}

var (
	fullVersion   = regexp.MustCompile(`^\d+\.\d+\.\d+`)
	errMergedSize = refuse("The Docker Compose file with its included files exceeds the 5 MiB size limit.")
)

// shell runs a script as one line, so a non-root user runs its redirects as root too.
func (f flattener) shell(ctx context.Context, script string) (string, error) {
	return f.run(ctx, false, "sh -c "+remote.Quote(script))
}

// copy writes a file from the Git objects to the flat folder and returns its content.
func (f flattener) copy(ctx context.Context, file string) (string, error) {
	target := remote.Quote(f.flat + "/" + file)
	content, err := f.shell(ctx, "mkdir -p "+remote.Quote(path.Dir(f.flat+"/"+file))+" && cd "+remote.Quote(f.checkout)+" && file="+remote.Quote(file)+"; "+enterSubmodule+
		` git show "HEAD:$file" > `+target+fmt.Sprintf(` && if [ "$(wc -c < %s)" -gt %d ]; then echo %s; else cat %s; fi`, target, maxSize, tooLarge, target))
	if content == tooLarge {
		return "", refuse("%s exceeds the 5 MiB size limit.", file)
	}
	return content, err
}

// merge runs Docker Compose. It stops without the env_file of an include. The output keeps the variables, so an empty
// file is enough.
func (f flattener) merge(ctx context.Context, file, directory string, envFiles []string) (string, error) {
	var script []string
	for _, envFile := range envFiles {
		script = append(script, "mkdir -p "+remote.Quote(path.Dir(f.flat+"/"+envFile))+" && touch "+remote.Quote(f.flat+"/"+envFile))
	}
	script = append(script, "cd "+remote.Quote(f.flat)+" && COMPOSE_EXPERIMENTAL_GIT_REMOTE=0 COMPOSE_EXPERIMENTAL_OCI_REMOTE=0 docker compose --project-directory "+
		remote.Quote("./"+directory)+" -f "+remote.Quote("./"+file)+" config --no-interpolate --no-path-resolution --no-normalize")
	merged, err := f.shell(ctx, strings.Join(script, " && "))
	if len(merged) > maxSize {
		return "", errMergedSize
	}
	return merged, err
}

var (
	plainKey  = regexp.MustCompile(`\A(?:x-|[\w.-]+\z)`)
	mapInText = regexp.MustCompile(`:(?:[\s\v]|\z)`)
)

// UnreadablePart is the first key or text that this parser and Docker Compose can read differently. The parser keeps YAML
// markup before a key as text, as Symfony YAML does. Only the parts that Coolify checks are searched, and Compose accepts
// no other key names in them. document has no merge tags.
func UnreadablePart(document *php.Array) (part string, unreadable bool) {
	services, secrets := document.Array("services"), document.Array("secrets")
	maps := []any{document, document.Get("services"), document.Get("secrets")}
	var mapsOrTexts []any
	if include := document.Array("include"); include != nil {
		mapsOrTexts = include.Values()
	}
	if services != nil {
		maps = append(maps, services.Values()...)
	}
	if secrets != nil {
		maps = append(maps, secrets.Values()...)
	}
	if services != nil {
		for _, value := range services.Values() {
			service, _ := value.(*php.Array)
			mapsOrTexts = append(mapsOrTexts, service.Get("extends"), service.Get("build"))
			if contexts, ok := service.Array("build").Get("additional_contexts").(string); ok {
				maps = append(maps, contexts)
			}
		}
	}
	for _, value := range mapsOrTexts {
		if php.IsArray(value) {
			maps = append(maps, value)
		}
	}
	for _, value := range maps {
		if text, ok := value.(string); ok {
			return phpvalue.Shorten(text, 60), true
		}
		if entries, _ := value.(*php.Array); entries != nil {
			for _, key := range entries.StringKeys() {
				if !plainKey.MatchString(key) {
					return phpvalue.Shorten(key, 60), true
				}
			}
		}
	}
	for _, value := range mapsOrTexts {
		if text, ok := value.(string); ok && mapInText.MatchString(text) {
			return phpvalue.Shorten(text, 60), true
		}
	}
	return "", false
}

// includes are the files and the environment files in the include section.
func includes(document *php.Array, directory string) (files []include, envFiles []string, err error) {
	if !document.Has("include") {
		return nil, nil, nil
	}
	section, _ := document.Get("include").(*php.Array)
	if section == nil || !section.IsList() {
		return nil, nil, refuse("The include section must be a list.")
	}
	for _, value := range section.Values() {
		if text, ok := value.(string); ok {
			value = php.Map("path", text)
		}
		entry, _ := value.(*php.Array)
		if entry == nil || entry.Get("path") == nil {
			return nil, nil, refuse("Each include entry needs a path.")
		}
		paths, _ := entry.Get("path").(*php.Array)
		if text, ok := entry.Get("path").(string); ok {
			paths = php.Strings(text)
		}
		if paths == nil || paths.Len() == 0 || !paths.IsList() {
			return nil, nil, refuse("Each include path must be a string or a non-empty list of strings.")
		}
		var group []string
		for _, value := range paths.Values() {
			file, err := repositoryPath(value, directory, "include path")
			if err != nil {
				return nil, nil, err
			}
			group = append(group, file)
		}
		project := directoryOf(group[0])
		if value := entry.Get("project_directory"); value != nil {
			if project, err = repositoryPath(value, directory, "include project_directory"); err != nil {
				return nil, nil, err
			}
		}
		for _, file := range group {
			files = append(files, include{file, project})
		}
		var env []any
		switch value := entry.Get("env_file").(type) {
		case nil:
		case *php.Array:
			env = value.Values()
		default:
			env = []any{value}
		}
		for _, value := range env {
			file, err := repositoryPath(value, directory, "include env_file")
			if err != nil {
				return nil, nil, err
			}
			envFiles = append(envFiles, file)
		}
	}
	return files, envFiles, nil
}

// extends are the files of the extends.file references. Docker Compose reads them too while it loads the model.
func extends(document *php.Array, directory string) (files []include, err error) {
	services, _ := document.Get("services").(*php.Array)
	if services == nil {
		return nil, nil
	}
	for _, value := range services.Values() {
		service, _ := value.(*php.Array)
		if service == nil {
			continue
		}
		reference, _ := service.Get("extends").(*php.Array)
		if reference == nil || reference.Get("file") == nil {
			continue
		}
		file, err := repositoryPath(reference.Get("file"), directory, "extends file")
		if err != nil {
			return nil, err
		}
		files = append(files, include{file, directoryOf(file)})
	}
	return files, nil
}

var (
	scpPath       = regexp.MustCompile(`^[\w.-]+@[\w.-]+:`)
	unsafeInclude = regexp.MustCompile(`[\x00-\x1f\\]`)
)

// repositoryPath resolves a path of a Compose file and refuses a path outside of the repository.
func repositoryPath(value any, directory, label string) (string, error) {
	text, _ := value.(string)
	switch {
	case phpvalue.Trim(text) == "":
		return "", refuse("Each %s must be a non-empty string.", label)
	case strings.Contains(text, "://") || scpPath.MatchString(text):
		return "", refuse("Remote includes are not supported (%s). Add the file to the repository instead.", text)
	case strings.Contains(text, "$"):
		return "", refuse("The %s %s cannot use variables.", label, text)
	case unsafeInclude.MatchString(text):
		return "", refuse("The %s %s contains characters that are not allowed.", label, text)
	case strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~"):
		return "", refuse("The %s %s must be a relative path inside the repository.", label, text)
	}
	var segments []string
	for segment := range strings.SplitSeq(directory+"/"+text, "/") {
		switch segment {
		case "", ".":
		case "..":
			if len(segments) == 0 {
				return "", refuse("The %s %s must stay inside the repository.", label, text)
			}
			segments = segments[:len(segments)-1]
		default:
			segments = append(segments, segment)
		}
	}
	return strings.Join(segments, "/"), nil
}

func directoryOf(file string) string {
	if directory := path.Dir(file); directory != "." {
		return directory
	}
	return ""
}

// markBindSources adds "./" to the relative bind sources. Docker Compose leaves it out, but the parser needs it to
// tell a host path from the name of a volume.
func markBindSources(document *php.Array) {
	services, _ := document.Get("services").(*php.Array)
	if services == nil {
		return
	}
	for _, value := range services.Values() {
		service, _ := value.(*php.Array)
		if service == nil {
			continue
		}
		volumes, _ := service.Get("volumes").(*php.Array)
		if volumes == nil {
			continue
		}
		for _, value := range volumes.Values() {
			volume, _ := value.(*php.Array)
			if volume == nil || volume.Get("type") != any("bind") {
				continue
			}
			if source, _ := volume.Get("source").(string); source != "" && !strings.ContainsAny(source[:1], "./~$") {
				volume.Set("source", "./"+source)
			}
		}
	}
}
