package deploy

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/remote"
)

// addRepositoryEnvironmentFiles is withRepositoryEnvFiles(): each service gets its env files from the repository and
// then its own runtime env file, so the variables of Coolify override the defaults. A relative path is read from the
// directory of the Compose file and written from the project directory.
func (d *deployment) addRepositoryEnvironmentFiles(file *php.Array) {
	directory := strings.Trim(parentDirectory(d.composeLocation), "/")
	services := composeServices(file)
	if d.composeVersion() < 3 {
		for _, name := range services.Keys() {
			service := services.Array(name).Clone()
			service.Set("env_file", php.List(compose.EnvironmentFile(php.String(name))))
			services.Set(name, service)
		}
		return
	}
	entries := func(service *php.Array) (own []any) {
		for _, entry := range environmentFileEntries(service.Get("env_file")) {
			if !compose.IsCoolifyFile(environmentFilePath(entry)) {
				own = append(own, entry)
			}
		}
		return own
	}
	var candidates []string
	for _, name := range services.Keys() {
		for _, entry := range entries(services.Array(name)) {
			if path := projectPath(environmentFilePath(entry), directory); php.Truthy(path) && !slices.Contains(candidates, path) {
				candidates = append(candidates, path)
			}
		}
	}
	existing := d.existingRepositoryFiles(candidates)
	for _, name := range services.Keys() {
		service := services.Array(name).Clone()
		files := php.NewArray()
		for _, entry := range entries(service) {
			path := projectPath(environmentFilePath(entry), directory)
			if path == "" || !slices.Contains(existing, path) {
				d.warn("%s", "Warning: the env_file "+environmentFilePath(entry)+" of service "+php.String(name)+" is not a file in the repository. Coolify skips it.")
				continue
			}
			if long, ok := entry.(*php.Array); ok {
				long = long.Clone()
				long.Set("path", path)
				files.Append(long)
			} else if php.Truthy(path) {
				files.Append(path)
			}
		}
		service.Set("env_file", compose.EnvironmentFiles(files, php.String(name)))
		services.Set(name, service)
	}
}

// environmentFileEntries is composeEnvFileEntries().
func environmentFileEntries(section any) []any {
	switch section := section.(type) {
	case nil:
		return nil
	case *php.Array:
		return section.Values()
	}
	return []any{section}
}

// environmentFilePath is composeEnvFileEntryPath().
func environmentFilePath(entry any) string {
	if long, ok := entry.(*php.Array); ok {
		entry = long.Get("path")
	}
	return php.String(entry)
}

// projectPath is composeEnvFileProjectPath(). It is "" for a path outside of the project directory.
func projectPath(path, composeDirectory string) string {
	if path == "" || strings.HasPrefix(path, "/") {
		return ""
	}
	var segments []string
	for segment := range strings.SplitSeq(strings.Trim(composeDirectory, "/")+"/"+path, "/") {
		switch segment {
		case "", ".":
		case "..":
			if len(segments) == 0 {
				return ""
			}
			segments = segments[:len(segments)-1]
		default:
			segments = append(segments, segment)
		}
	}
	return strings.Join(segments, "/")
}

// parentDirectory is dirname() for an absolute path.
func parentDirectory(path string) string {
	path = strings.TrimRight(path, "/")
	return strings.TrimRight(path[:strings.LastIndexByte(path, '/')+1], "/")
}

// existingRepositoryFiles are the paths that are regular files inside of the repository, also through a symlink.
func (d *deployment) existingRepositoryFiles(paths []string) (existing []string) {
	if len(paths) == 0 {
		return nil
	}
	const key = "repository_env_files"
	d.run(command{text: d.inHelper("wd=$(readlink -f " + remote.Quote(d.workdir) + "); for p in " + quotedWords(paths) +
		`; do r=$(readlink -f "$wd/$p") && [ -f "$r" ] && case "$r" in "$wd"/*) echo "$p";; esac; done; true`), hidden: true, ignoreErrors: true, save: key})
	for line := range strings.SplitSeq(d.savedText(key), "\n") {
		if line = trim(line); php.Truthy(line) {
			existing = append(existing, line)
		}
	}
	return existing
}

// quotedWords are the words as arguments of a shell command.
func quotedWords(words []string) string {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = remote.Quote(word)
	}
	return strings.Join(quoted, " ")
}

// scopeComposeEnvironment is scope_compose_service_environment(). The command line gives its build arguments to each
// build, so a variable for some services is a build argument in the Compose file.
func (d *deployment) scopeComposeEnvironment(file *php.Array) {
	scopes := d.composeEnvironmentScopes()
	if d.setting.UseBuildSecrets || d.buildArgs == nil {
		return
	}
	services := composeServices(file)
	for _, name := range services.Keys() {
		service := services.Array(name)
		if service.Get("build") == nil || d.envArgs == nil {
			continue
		}
		var scoped []string
		for _, key := range d.envArgs.StringKeys() {
			if scopes.Has(key) && reachesService(key, scopes, d.composeServiceBaseName(php.String(name))) {
				scoped = append(scoped, key)
			}
		}
		if len(scoped) == 0 {
			continue
		}
		service, build := buildSection(service)
		args := listOrMap(build.Get("args"))
		for _, key := range scoped {
			key = d.validBuildtimeKey(key, "the Compose build arguments")
			switch {
			case !args.IsList():
				if !args.Has(key) {
					args.Set(key, nil)
				}
			case !slices.ContainsFunc(args.Values(), func(arg any) bool { return variableName(php.String(arg)) == key }):
				args.Append(key)
			}
		}
		build.Set("args", args)
		services.Set(name, service)
	}
}

// buildSection copies a service with its build section, which is a mapping in the copy.
func buildSection(service *php.Array) (copied, build *php.Array) {
	copied = service.Clone()
	if build = copied.Array("build"); build == nil {
		build = php.Map("context", copied.Get("build"))
		copied.Set("build", build)
	}
	return copied, build
}

// listOrMap is `$value ?? []` for the build arguments or the labels of a service.
func listOrMap(value any) *php.Array {
	switch value := value.(type) {
	case nil:
		return php.NewArray()
	case *php.Array:
		return value.Clone()
	}
	throw(&exception{message: "The build arguments and labels in the Compose file must be a list or a mapping."})
	return nil
}

// variableName is the part of a KEY=value line before "=".
func variableName(line string) string {
	name, _, _ := strings.Cut(line, "=")
	return name
}

// reachesService is composeVariableReachesService().
func reachesService(key string, scopes *php.Array, service string) bool {
	return !scopes.Has(key) || slices.Contains(scopes.Array(key).Values(), any(service))
}

func (d *deployment) hasScopedBuildSecrets() bool {
	return d.dockerSecrets && php.Truthy(d.buildSecrets) && d.composeEnvironmentScopes().Len() > 0
}

// composeEnvironmentScopes is compose_environment_scopes(): the variables that only some Compose services get, with
// the list of these services.
func (d *deployment) composeEnvironmentScopes() *php.Array {
	if d.buildPack != "dockercompose" {
		return php.NewArray()
	}
	if d.composeScopes != nil {
		return d.composeScopes
	}
	scopes := php.NewArray()
	d.tx(func(u *apiwrite.Unit) error {
		owner, err := envvars.OwnerOf(u, d.application)
		if err != nil {
			return err
		}
		variables, err := owner.List(d.pullRequest != 0)
		for _, variable := range variables {
			if variable.ComposeServices == nil {
				continue
			}
			if services, ok := php.DecodeJSON(string(*variable.ComposeServices)).(*php.Array); ok {
				scopes.Set(variable.Key, services)
			}
		}
		return err
	})
	d.composeScopes = scopes
	return scopes
}

// composeServiceBaseName is compose_service_base_name(). A preview adds a suffix to the service names, but the scopes
// use the names of the Compose file.
func (d *deployment) composeServiceBaseName(service string) string {
	if d.pullRequest == 0 {
		return service
	}
	return strings.TrimSuffix(service, withPreviewSuffix("", d.pullRequest))
}

// saveComposeEnvironmentFiles is save_compose_service_environment_files().
func (d *deployment) saveComposeEnvironmentFiles(variables *php.Array, services []string) {
	if len(services) == 0 {
		return
	}
	scopes := d.composeEnvironmentScopes()
	var inWorkdir, inConfiguration []command
	for _, service := range services {
		var lines []string
		for _, line := range variables.Values() {
			if line := php.String(line); reachesService(variableName(line), scopes, d.composeServiceBaseName(service)) {
				lines = append(lines, line)
			}
		}
		content, name := encode(strings.Join(lines, "\n")), compose.EnvironmentFile(service)
		write := func(directory string) string {
			return "echo '" + content + "' | base64 -d | tee " + directory + "/" + name + " > /dev/null"
		}
		inWorkdir = append(inWorkdir, command{text: d.inHelper("rm -f " + d.workdir + "/" + name + " && " + write(d.workdir)), skipLog: true})
		inConfiguration = append(inConfiguration,
			command{text: "rm -f " + d.configurationDir + "/" + name, hidden: true},
			command{text: write(d.configurationDir), skipLog: true})
	}
	d.hiddenLine("Creating the env file of each Compose service.")
	d.run(inWorkdir...)
	d.onMainServer(func() { d.run(inConfiguration...) })
}

// composeBuildInterpolation is compose_build_interpolation_variables(). docker compose build reads the whole Compose
// file, so a required variable of the runtime (${KEY:?}) needs a value. A variable that a build can read stays out, so
// a runtime value never becomes a part of an image.
func (d *deployment) composeBuildInterpolation(file, buildEnvironment *php.Array) []string {
	if file == nil {
		parsed, err := compose.ParseDocument(d.generatedCompose)
		d.checkCompose(err)
		if file, _ = parsed.(*php.Array); file == nil {
			return nil
		}
	}
	file = file.Clone()
	builds := map[string]bool{}
	if secrets := file.Array("secrets"); secrets != nil {
		for _, secret := range secrets.Values() {
			if secret, ok := secret.(*php.Array); ok {
				builds[php.String(secret.Get("environment"))] = true
			}
		}
	}
	services := composeServices(file)
	for _, name := range services.Keys() {
		service := services.Array(name)
		build := service.Get("build")
		if build == nil {
			continue
		}
		if section, ok := build.(*php.Array); ok {
			if args := section.Array("args"); args != nil && args.IsList() {
				for _, arg := range args.Values() {
					builds[variableName(php.String(arg))] = true
				}
			} else if args != nil {
				for _, key := range args.StringKeys() {
					builds[key] = true
				}
			}
		}
		for _, key := range variableReferences(build) {
			builds[key] = true
		}
		service.Delete("build")
	}
	for _, line := range buildEnvironment.Values() {
		builds[variableName(php.String(line))] = true
	}
	wanted := map[string]bool{}
	for _, key := range variableReferences(file) {
		if !builds[key] {
			wanted[key] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	var lines []string
	for _, line := range d.runtimeVariables().Values() {
		if line := php.String(line); wanted[variableName(line)] {
			lines = append(lines, line)
		}
	}
	return lines
}

// variableReferences are the variables in all texts of a value.
func variableReferences(value any) (keys []string) {
	switch value := value.(type) {
	case string:
		return compose.References(value)
	case *php.Array:
		for _, item := range value.Values() {
			keys = append(keys, variableReferences(item)...)
		}
	}
	return keys
}

// limited is Str::limit() with "..." after a text that is too long.
func limited(text string, columns int) string {
	if short := phpvalue.Limit(text, columns); short != text {
		return short + "..."
	}
	return text
}
