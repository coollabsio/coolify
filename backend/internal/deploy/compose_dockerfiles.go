package deploy

import (
	slash "path"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/phpvalue"
	"app/internal/remote"
)

// modifyComposeDockerfiles is modify_dockerfiles_for_compose(): it declares the build-time variables in the Dockerfile
// of each service, because Docker ignores the ones that the Dockerfile does not declare.
func (d *deployment) modifyComposeDockerfiles(file *php.Array) {
	if d.application.Text("build_pack") != "dockercompose" {
		return
	}
	if !d.setting.InjectBuildArgsToDockerfile {
		d.hiddenLine("Skipping Docker Compose Dockerfile ARG injection (disabled in settings).")
		return
	}
	d.ensureEnvironment()
	variables := d.envArgs
	if variables.Len() == 0 {
		d.line("No build-time variables to add to Dockerfiles.")
		return
	}
	services := composeServices(file)
	for _, name := range services.StringKeys() {
		if service := services.Array(name); service != nil && service.Get("build") != nil {
			d.modifyComposeDockerfile(name, service.Get("build"), variables.StringKeys())
		}
	}
}

func (d *deployment) modifyComposeDockerfile(service string, build any, variables []string) {
	written, ok := composeDockerfile(build)
	if !ok {
		d.line("%s", skippedArgsMessage(service, build, variables))
		return
	}
	// Docker Compose resolves relative paths from the project directory.
	path := written
	if !strings.HasPrefix(path, "/") {
		path = d.workdir + "/" + path
	}
	// BusyBox realpath in the helper image has no options. A missing file prints nothing.
	d.run(command{text: d.inHelper("resolved_path=$(realpath " + remote.Quote(path) + ` 2>/dev/null) && test -f "$resolved_path" && printf '%s' "$resolved_path" || true`),
		hidden: true, save: "dockerfile_check_" + service})
	// A context can leave the base directory, but never the cloned repository.
	path = phpvalue.StrTrim(d.saved["dockerfile_check_"+service])
	if !strings.HasPrefix(path, d.basedir+"/") {
		d.line("%s", "Dockerfile not found for service "+service+" at "+written+", skipping ARG injection.")
		return
	}
	quoted := remote.Quote(path)
	d.run(command{text: d.inHelper("cat " + quoted), hidden: true, save: "dockerfile_content_" + service})
	content := d.saved["dockerfile_content_"+service]
	if !php.Truthy(content) {
		return
	}
	lines := strings.Split(phpvalue.StrTrim(content), "\n")
	stages := fromLines(lines)
	if len(stages) == 0 {
		d.line("%s", "No FROM instruction found in Dockerfile for service "+service+", skipping.")
		return
	}
	var keys []string
	for _, key := range variables {
		if reachesService(key, d.composeEnvironmentScopes(), d.composeServiceBaseName(service)) {
			keys = append(keys, d.validBuildtimeKey(key, "the generated Dockerfile"))
		}
	}
	if len(keys) == 0 {
		d.line("%s", "Service "+service+": No build-time variables to add.")
		return
	}
	if config.Get().Local() {
		d.line("[DEBUG] ========================================")
		d.line("%s", "[DEBUG] Docker Compose ARG Injection - Service: "+service)
		d.line("[DEBUG] ========================================")
		d.line("[DEBUG] ARGs to inject: %d", len(keys))
		for _, key := range keys {
			d.line("%s", "[DEBUG]   - "+key)
		}
	}
	lines, added := declareInStages(lines, stages, keys)
	if added > 0 {
		d.run(command{text: d.inHelper("echo '" + phpvalue.Base64(strings.Join(lines, "\n")) + "' | base64 -d | tee " + quoted + " > /dev/null"), hidden: true})
		info := ""
		if len(stages) > 1 {
			info = " (multi-stage build, added to " + strconv.Itoa(len(stages)) + " stages)"
		}
		d.line("%s", "Added "+strconv.Itoa(added)+" ARG declarations to Dockerfile for service "+service+info+".")
	} else {
		d.line("%s", "Service "+service+": All required ARG declarations already exist.")
	}
	if d.dockerSecrets && php.Truthy(d.buildSecrets) {
		d.modifyDockerfileForSecrets(quoted, service)
		d.line("%s", "Modified Dockerfile for service "+service+" to use build secrets.")
	}
}

// declareInStages adds an ARG line for each key after each FROM instruction. A stage keeps the keys that the ARG lines
// at its start declare already.
func declareInStages(lines []string, stages []int, keys []string) (changed []string, added int) {
	for i, from := range stages {
		end := len(lines)
		if i+1 < len(stages) {
			end = stages[i+1]
		}
		next := 0
		if i > 0 {
			next = stages[i-1] + 1
		}
		changed = append(changed, lines[next:from+1]...)
		var declared []string
		for _, line := range lines[from+1 : end] {
			if !strings.HasPrefix(phpvalue.StrTrim(line), "ARG") {
				break
			}
			if _, argument, found := strings.Cut(phpvalue.Trim(line), " "); found {
				declared = append(declared, variableName(argument))
			}
		}
		for _, key := range keys {
			if !slices.Contains(declared, key) {
				changed = append(changed, "ARG "+key)
				added++
			}
		}
	}
	return append(changed, lines[stages[len(stages)-1]+1:]...), added
}

var remoteContext = apiwrite.Regex(`~^[a-z][a-z0-9+.-]*://|^git@~i`)

// buildField is data_get($build, $field, $default) for a build section.
func buildField(build any, field string, fallback any) any {
	if section, ok := build.(*php.Array); ok && section.Has(field) {
		return section.Get(field)
	}
	return fallback
}

// composeDockerfile is resolveComposeDockerfilePath(). It gives false when Coolify cannot read the Dockerfile: for a
// remote context, a path with a variable and an inline Dockerfile. The path is not trusted.
func composeDockerfile(build any) (path string, ok bool) {
	section, isSection := build.(*php.Array)
	context, isText := build.(string)
	dockerfile, isFile := buildField(build, "dockerfile", "Dockerfile").(string)
	if isSection {
		context, isText = buildField(build, "context", ".").(string)
	}
	if !isText || !isFile || context == "" || isSection && section.Has("dockerfile_inline") || strings.Contains(context+dockerfile, "$") || remoteContext.Match(context) {
		return "", false
	}
	if strings.HasPrefix(dockerfile, "/") {
		return dockerfile, true
	}
	return strings.TrimRight(context, "/") + "/" + dockerfile, true
}

// contextOutsideRepository is composeBuildContextOutsideRepository(). Remote and absolute contexts, and contexts with
// a variable, are not checked.
func contextOutsideRepository(build any, baseDirectory string) (context string, outside bool) {
	if section, ok := build.(*php.Array); ok {
		build = section.Get("context")
	}
	context, _ = build.(string)
	if context == "" || strings.HasPrefix(context, "/") || strings.Contains(context, "$") || remoteContext.Match(context) {
		return "", false
	}
	depth := 0
	for segment := range strings.SplitSeq(strings.Trim(baseDirectory, "/")+"/"+context, "/") {
		switch segment {
		case "", ".":
		case "..":
			if depth--; depth < 0 {
				return context, true
			}
		default:
			depth++
		}
	}
	return "", false
}

// ensureBuildContextsInRepository is ensure_compose_build_contexts_inside_repository(). Docker only reports an unclear
// lstat error for such a build.
func (d *deployment) ensureBuildContextsInRepository(file *php.Array) {
	// A custom build command with its own project directory resolves the contexts from there.
	if strings.Contains(d.application.Text("docker_compose_custom_build_command"), "--project-directory") {
		return
	}
	base := "/" + strings.Trim(d.application.Text("base_directory"), "/")
	services := composeServices(file)
	for _, name := range services.StringKeys() {
		context, outside := contextOutsideRepository(buildField(services.Get(name), "build", nil), base)
		if !outside {
			continue
		}
		message := `The build context "` + context + `" of service "` + name + `" is outside the repository. Coolify runs Docker Compose in the base directory (` + base + `), not in the directory of the Compose file, so relative paths resolve from the base directory.`
		if directory := strings.Trim(parentDirectory(d.composeLocation), "/"); directory != "" {
			location := strings.TrimRight(d.composeLocation, "/")
			message += " If the paths in the file are relative to the Compose file, set Base Directory to " + strings.TrimRight(base, "/") + "/" + directory +
				" and Docker Compose Location to " + location[strings.LastIndexByte(location, '/'):] + "."
		} else {
			message += " Change the build context so that it stays inside the repository."
		}
		throw(failure("%s", message))
	}
}

// skippedArgsMessage is composeArgInjectionSkippedMessage(). It shows only valid names of variables, and never values.
func skippedArgsMessage(service string, build any, variables []string) string {
	section, isSection := build.(*php.Array)
	context, isText := build.(string)
	dockerfile := ""
	if isSection {
		context, isText = section.Get("context").(string)
		dockerfile, _ = section.Get("dockerfile").(string)
	}
	reason := "Coolify cannot read the build definition"
	switch {
	case isSection && section.Has("dockerfile_inline"):
		reason = "the service uses an inline Dockerfile (dockerfile_inline)"
	case isText && remoteContext.Match(context):
		reason = "the build context is a remote Git URL"
	case strings.Contains(context, "$") || strings.Contains(dockerfile, "$"):
		reason = "the build context or Dockerfile path uses variables"
	}
	var own, generated []string
	for _, name := range variables {
		switch {
		case !apiwrite.PatternOf("ENVIRONMENT_VARIABLE_KEY_PATTERN").Match(name):
		case strings.HasPrefix(name, "COOLIFY_"):
			generated = append(generated, name)
		default:
			own = append(own, name)
		}
	}
	names := append(own, generated...)
	message := "Skipping ARG injection for service " + service + ": " + reason + ". Docker ignores build-time variables that the Dockerfile does not declare, so add 'ARG <NAME>' lines to the Dockerfile for the ones you need"
	if len(names) == 0 {
		return message + "."
	}
	message += ": " + strings.Join(names[:min(10, len(names))], ", ")
	if more := len(names) - 10; more > 0 {
		message += " and " + strconv.Itoa(more) + " more"
	}
	return message + "."
}

// addComposeBuildSecrets is add_build_secrets_to_compose().
func (d *deployment) addComposeBuildSecrets(file *php.Array) {
	d.ensureEnvironment()
	variables := d.envArgs
	if variables.Len() == 0 {
		return
	}
	secrets := php.NewArray()
	for _, key := range variables.StringKeys() {
		key = d.validBuildtimeKey(key, "the Compose build secret environment")
		secrets.Set(key, php.Map("environment", key))
	}
	hash := d.secretsHash(d.rawBuildSecrets(variables))
	services := composeServices(file)
	for _, name := range services.Keys() {
		if service := services.Array(name); service == nil || service.Get("build") == nil {
			continue
		}
		service, build := buildSection(services.Array(name))
		used := build.Array("secrets")
		if used == nil {
			used = php.NewArray()
		}
		for _, key := range secrets.StringKeys() {
			if reachesService(key, d.composeEnvironmentScopes(), d.composeServiceBaseName(php.String(name))) && !slices.Contains(used.Values(), any(key)) {
				used.Append(key)
			}
		}
		build.Set("secrets", used)
		// Docker does not use secret values for the build cache, so the hash is a build argument.
		args := listOrMap(build.Get("args"))
		if args.Len() > 0 && args.IsList() {
			args.Append("COOLIFY_BUILD_SECRETS_HASH=" + hash)
		} else {
			args.Set("COOLIFY_BUILD_SECRETS_HASH", hash)
		}
		build.Set("args", args)
		services.Set(name, service)
	}
	declared := file.Array("secrets").Clone()
	if declared == nil {
		declared = php.NewArray()
	}
	for _, key := range secrets.Keys() {
		declared.Set(key, secrets.Get(key))
	}
	file.Set("secrets", declared)
	d.line("Added build secrets configuration to docker-compose file (using environment variables).")
}

// buildFiles are the paths of a Compose file that a build reads in the helper container: contexts, Dockerfiles and the
// files of secrets. Remote and absolute paths are not in the list.
func buildFiles(document *php.Array) []string {
	var paths []string
	add := func(value any) {
		path, _ := value.(string)
		if path != "" && !strings.HasPrefix(path, "/") && !remoteContext.Match(path) && !strings.HasPrefix(path, "service:") && !strings.HasPrefix(path, "target:") && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	services := composeServices(document)
	for _, name := range services.Keys() {
		service := services.Array(name)
		if service == nil || service.Get("build") == nil {
			continue
		}
		build := service.Get("build")
		if context, ok := build.(string); ok {
			add(context)
		} else {
			add(buildField(build, "context", "."))
		}
		if path, ok := composeDockerfile(build); ok {
			add(path)
		} else if file, _ := buildField(build, "dockerfile", nil).(string); strings.Contains(file, "$") {
			add(file)
		}
		contexts, _ := buildField(build, "additional_contexts", nil).(*php.Array)
		if contexts == nil {
			continue
		}
		for _, key := range contexts.Keys() {
			value, _ := contexts.Get(key).(string)
			if contexts.IsList() {
				_, value, _ = strings.Cut(value, "=")
			}
			add(value)
		}
	}
	if secrets := document.Array("secrets"); secrets != nil && len(paths) > 0 {
		for _, key := range secrets.Keys() {
			if secret := secrets.Array(key); secret != nil {
				add(secret.Get("file"))
			}
		}
	}
	return paths
}

// ensureForkBuildFilesInRepository stops the preview of a fork when a path of a build leaves the checkout through a
// symbolic link. The Compose file comes from the base branch, but the fork decides what the paths are.
func (d *deployment) ensureForkBuildFilesInRepository() {
	if !d.previewMayComeFromFork() {
		return
	}
	paths := buildFiles(d.loadedCompose())
	if len(paths) == 0 {
		return
	}
	stop := func(path string) {
		if path == "" {
			path = "of a service"
		}
		message := "Deployment stopped: the build path " + path + " in the Docker Compose file leads to a place outside of the repository, or it cannot be resolved. A pull request that can come from a fork builds only from paths inside the repository."
		d.warn("%s", message)
		throw(loggedFailure(message))
	}
	for _, path := range paths {
		if strings.Contains(path, "$") {
			stop(path)
		}
	}
	d.run(command{text: d.inHelper(outsideScript(d.basedir, d.workdir, paths)), hidden: true, save: "build_files_location", ignoreErrors: true})
	if found := d.savedText("build_files_location"); found != "inside" {
		stop(strings.TrimPrefix(found, "outside "))
	}
}

// outsideScript prints "inside", or "outside" with the first path that leaves the checkout. Paths that do not exist fail
// in the build. Docker Compose removes ".." from the text of a path before it follows links, so each path is also checked
// in that form.
func outsideScript(checkout, directory string, paths []string) string {
	var words []string
	for _, path := range paths {
		for _, form := range []string{path, slash.Clean(directory + "/" + path)} {
			if !slices.Contains(words, form) {
				words = append(words, form)
			}
		}
	}
	return "root=$(realpath " + remote.Quote(checkout) + ") && cd " + remote.Quote(directory) + " && found=inside && for path in " + remote.QuoteAll(words) + "; do " +
		`if [ -e "$path" ] || [ -L "$path" ]; then real=$(realpath "$path" 2>/dev/null); case "$real/" in "$root"/*) ;; *) found="outside $path"; break ;; esac; fi; ` +
		`done && echo "$found"`
}
