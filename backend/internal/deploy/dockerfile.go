package deploy

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/phpvalue"
	"app/internal/remote"
)

// dockerInstruction is an instruction of a Dockerfile with its first and its last line.
type dockerInstruction struct {
	keyword    string
	start, end int
}

var (
	escapeDirective = regexp.MustCompile("(?i)^#[\\s\\v]*escape[\\s\\v]*=[\\s\\v]*([\\\\`])[\\s\\v]*$")
	heredocStart    = regexp.MustCompile(`^<<-?(?:"([A-Za-z_][A-Za-z0-9_]*)"|'([A-Za-z_][A-Za-z0-9_]*)'|([A-Za-z_][A-Za-z0-9_]*))`)
	oldFrontend     = regexp.MustCompile(`(?i)^#[\s\v]*syntax[\s\v]*=[\s\v]*[^\s\v]*docker/dockerfile:1\.(\d+)`)
	runArgEnv       = regexp.MustCompile(`(?i)^(RUN|ARG|ENV|#)`)
)

// dockerInstructions is dockerfileInstructions(). Comments, continuation lines and heredoc bodies belong to an
// instruction, so "from app import x" in a heredoc is no instruction.
func dockerInstructions(dockerfile []string) []dockerInstruction {
	escape, continues := `\`, false
	var found []dockerInstruction
	var terminators []string
	for i, line := range dockerfile {
		text := phpvalue.Trim(line)
		if len(terminators) > 0 {
			found[len(found)-1].end = i
			if text == terminators[0] {
				terminators = terminators[1:]
			}
			continue
		}
		if text == "" || text[0] == '#' {
			if match := escapeDirective.FindStringSubmatch(text); match != nil && len(found) == 0 {
				escape = match[1]
			}
			continue
		}
		if continues {
			found[len(found)-1].end = i
		} else {
			keyword := text
			if end := strings.IndexAny(text, " \t"); end >= 0 {
				keyword = text[:end]
			}
			found = append(found, dockerInstruction{phpvalue.ASCIIUpper(keyword), i, i})
		}
		continues = strings.HasSuffix(text, escape)
		switch found[len(found)-1].keyword {
		case "RUN", "COPY", "ADD":
			terminators = heredocs(line)
		}
	}
	return found
}

// heredocs gives the words that end the heredocs of a line. "<<<" starts none.
func heredocs(line string) (words []string) {
	for i := 0; i < len(line); {
		if match := heredocStart.FindStringSubmatch(line[i:]); match != nil && (i == 0 || line[i-1] != '<') {
			words = append(words, match[1]+match[2]+match[3])
			i += len(match[0])
			continue
		}
		i++
	}
	return words
}

// fromLines is findFromInstructionLines(): the last line of each FROM, so the ARGs of a stage can go after it.
func fromLines(dockerfile []string) []int {
	return instructionLines(dockerInstructions(dockerfile), "FROM")
}

// instructionLines gives the last line of each FROM, or the first line of each other instruction.
func instructionLines(instructions []dockerInstruction, keyword string) (lines []int) {
	for _, instruction := range instructions {
		switch {
		case instruction.keyword != keyword:
		case keyword == "FROM":
			lines = append(lines, instruction.end)
		default:
			lines = append(lines, instruction.start)
		}
	}
	return lines
}

var directive = regexp.MustCompile(`(?i)^#\s*(syntax|escape|check)\s*=\s*`)
var strictCheck = regexp.MustCompile(`(?i)(^|;)\s*error=(1|true|t)\b`)

// Docker stops reading parser directives at the first other line.
func directiveIndex(lines []string, name string) int {
	for i, line := range lines {
		match := directive.FindStringSubmatch(line)
		if match == nil {
			break
		}
		if strings.EqualFold(match[1], name) {
			return i
		}
	}
	return -1
}

func allowInjectedArgs(line string) string {
	prefix := directive.FindString(line)
	settings := strings.Split(line[len(prefix):], ";")
	if !strictCheck.MatchString(line[len(prefix):]) {
		return line
	}
	const check = "SecretsUsedInArgOrEnv"
	found := false
	for i, setting := range settings {
		if list, ok := strings.CutPrefix(strings.TrimSpace(setting), "skip="); ok {
			found = true
			if list != "all" && !slices.Contains(strings.Split(list, ","), check) {
				settings[i] = "skip=" + check + "," + list
			}
		}
	}
	if !found {
		settings = append([]string{"skip=" + check}, settings...)
	}
	return prefix + strings.Join(settings, ";")
}

// afterStages adds lines after each FROM instruction.
func afterStages(dockerfile []string, stages []int, added []string) []string {
	var out []string
	check := directiveIndex(dockerfile, "check")
	for i, line := range dockerfile {
		if i == check && len(added) > 0 && len(stages) > 0 {
			line = allowInjectedArgs(line)
		}
		if out = append(out, line); slices.Contains(stages, i) {
			out = append(out, added...)
		}
	}
	return out
}

// dockerfileArg is shellAssignmentForDockerfileArg(): a Dockerfile needs no shell quotes.
func dockerfileArg(assignment string) string {
	key, value, found := strings.Cut(assignment, "=")
	if !found {
		return assignment
	}
	if strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'") {
		value = strings.ReplaceAll(strings.TrimSuffix(value[1:], "'"), `'\''`, "'")
	}
	return key + "=" + value
}

// ensureForkDockerfileInRepository stops the preview of a fork when its Dockerfile leaves the checkout through a symbolic
// link. A missing file fails in the build.
func (d *deployment) ensureForkDockerfileInRepository() {
	if !d.previewMayComeFromFork() {
		return
	}
	d.run(command{text: d.inHelper(outsideScript(d.basedir, d.workdir, []string{"." + d.dockerfileLocation})), hidden: true, save: "dockerfile_location", ignoreErrors: true})
	if d.savedText("dockerfile_location") == "inside" {
		return
	}
	message := "Deployment stopped: the Dockerfile " + d.dockerfileLocation + " leads to a place outside of the repository, or it cannot be resolved. A pull request that can come from a fork builds only from paths inside the repository."
	d.warn("%s", message)
	throw(loggedFailure(message))
}

// addBuildVariablesToDockerfile is add_build_env_variables_to_dockerfile(): it declares the variables as ARG in each
// stage. Build secrets need no ARG.
func (d *deployment) addBuildVariablesToDockerfile() {
	if d.dockerSecrets {
		return
	}
	if !d.setting.InjectBuildArgsToDockerfile {
		d.hiddenLine("Skipping Dockerfile ARG injection (disabled in settings).")
		return
	}
	path := d.workdir + d.dockerfileLocation
	d.run(command{text: d.inHelper("cat " + path), hidden: true, save: "dockerfile", ignoreErrors: true})
	dockerfile := strings.Split(phpvalue.StrTrim(d.saved["dockerfile"]), "\n")
	stages := fromLines(dockerfile)
	if len(stages) == 0 {
		return
	}
	variables := d.withoutLegacyKeys(d.deployedVariables(storedOrder, notBuildpackControl+onlyBuildtime))
	var args []string
	for _, variable := range variables {
		args = append(args, "ARG "+variable.Key)
	}
	for assignment := range strings.SplitSeq(phpvalue.Trim(d.coolifyVariables), " ") {
		if php.Truthy(assignment) {
			args = append(args, "ARG "+dockerfileArg(assignment))
		}
	}
	if len(args) > 0 {
		values := php.NewArray()
		for _, variable := range variables {
			values.Set(variable.Key, remote.Quote(d.resolveVariable(variable)))
		}
		args = append(args, "ARG COOLIFY_BUILD_SECRETS_HASH="+d.secretsHash(values))
	}
	d.debugLine(debugRule)
	d.debugLine("Dockerfile ARG Injection")
	d.debugLine(debugRule)
	d.debugLine("ARGs to inject: %d", len(args))
	for _, arg := range args {
		key, _, _ := strings.Cut(strings.TrimPrefix(arg, "ARG "), "=")
		d.debugLine("  - %s", key)
	}
	content := phpvalue.Base64(strings.Join(afterStages(dockerfile, stages, args), "\n"))
	d.entry(deployqueue.Entry{Text: "Final Dockerfile:", Kind: "info", Hidden: true})
	d.run(command{text: d.inHelper("echo '" + content + "' | base64 -d | tee " + path + " > /dev/null"), hidden: true, skipLog: true})
}

// warnAboutSecretsInDockerfile is warnAboutDockerfileBuildSecretsCompatibility(): build secrets reach a build only inside
// of RUN, and need the Dockerfile frontend 1.10.
func (d *deployment) warnAboutSecretsInDockerfile(dockerfile []string, variables *php.Array) {
	if match := oldFrontend.FindStringSubmatch(dockerfile[0]); match != nil {
		if minor, err := strconv.Atoi(match[1]); err == nil && minor < 10 {
			d.warn("%s", fmt.Sprintf("⚠️ The Dockerfile pins docker/dockerfile:1.%s. Build secrets need docker/dockerfile:1.10 or later. Remove the syntax line or update it, or switch Build secrets off.", match[1]))
		}
	}
	if keys := usedOutsideRun(dockerfile, variables.StringKeys()); len(keys) > 0 {
		d.warn("%s", "⚠️ The Dockerfile uses build-time variables outside RUN instructions: "+strings.Join(keys, ", ")+". With build secrets, these values are only available inside RUN, so these instructions get empty values. Switch Build secrets off on the Environment Variables page if the build needs them.")
	}
}

// usedOutsideRun gives the keys that a line without RUN, ARG and ENV reads.
func usedOutsideRun(dockerfile, keys []string) []string {
	return slices.DeleteFunc(keys, func(key string) bool {
		if !validKey(key) {
			return true
		}
		used := regexp.MustCompile(`\$\{?` + regexp.QuoteMeta(key) + `\b`)
		return !slices.ContainsFunc(dockerfile, func(line string) bool {
			line = phpvalue.TrimLeft(line)
			return !runArgEnv.MatchString(line) && used.MatchString(line)
		})
	})
}

// modifyDockerfileForSecrets is modify_dockerfile_for_secrets(): it mounts the build secrets in each RUN. service is ""
// outside of Compose.
func (d *deployment) modifyDockerfileForSecrets(path, service string) {
	if !php.Truthy(d.buildSecrets) {
		return
	}
	d.run(command{text: d.inHelper("cat " + path), hidden: true, save: "dockerfile_content"})
	dockerfile := strings.Split(phpvalue.StrTrim(d.saved["dockerfile_content"]), "\n")
	if directiveIndex(dockerfile, "syntax") < 0 {
		dockerfile = slices.Insert(dockerfile, 0, "# syntax=docker/dockerfile:1")
	}
	d.ensureEnvironment()
	variables := d.envArgs
	if d.buildPack == "nixpacks" {
		planOnly := d.nixpacksPlanVariables()
		variables = d.nixpacksPlanJSON.Array("variables").Filter(func(key, _ any) bool { return !planOnly.Has(key) })
	}
	if service != "" {
		scopes, name := d.composeEnvironmentScopes(), d.composeServiceBaseName(service)
		variables = variables.Filter(func(key, _ any) bool {
			return !scopes.Has(key) || slices.Contains(scopes.Array(key).Values(), any(name))
		})
	}
	if variables.Len() == 0 {
		return
	}
	var mounts []string
	for _, key := range variables.StringKeys() {
		d.validBuildtimeKey(key, "the generated Dockerfile")
		mounts = append(mounts, "--mount=type=secret,id="+key+",env="+key)
	}
	d.warnAboutSecretsInDockerfile(dockerfile, variables)
	if changed, modified := withSecretMounts(dockerfile, strings.Join(mounts, " ")); modified {
		d.run(command{text: d.inHelper("echo '" + phpvalue.Base64(strings.Join(changed, "\n")) + "' | base64 -d | tee " + path + " > /dev/null"), hidden: true})
	}
}

// withSecretMounts adds the mounts to each RUN without a secret. A RUN reads every ARG of its stage, so a changed hash
// builds it again.
func withSecretMounts(dockerfile []string, mounts string) (changed []string, modified bool) {
	instructions := dockerInstructions(dockerfile)
	stages := instructionLines(instructions, "FROM")
	changed = slices.Clone(dockerfile)
	modified = len(stages) > 0
	for _, i := range instructionLines(instructions, "RUN") {
		if !strings.Contains(changed[i], "--mount=type=secret") {
			changed[i] = "RUN " + mounts + " " + phpvalue.Trim(phpvalue.TrimLeft(changed[i])[3:])
			modified = true
		}
	}
	return afterStages(changed, stages, []string{"ARG COOLIFY_BUILD_SECRETS_HASH"}), modified
}
