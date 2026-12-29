package application

import (
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// BuildTimeEnvPath is the file with the variables of a build in the container of a deployment.
const BuildTimeEnvPath = "/artifacts/build-time.env"

var (
	composeFileFlag = apiwrite.Regex(`/(?:^|\s)(?:-f(?:[=\s]|[.\/~]|$)|--file(?:=|\s))/`)
	envFileFlag     = apiwrite.Regex(`/(?:^|\s)--env-file(?:=|\s)/`)
	composeWords    = regexp.MustCompile(`docker[\s\v]+compose`)
	buildWords      = regexp.MustCompile(`( builder build| buildx build| build)(?:[\s\v]|$)`)
	groupReference  = regexp.MustCompile(`\\[\\$]|\\[0-9]{1,2}|\$[0-9]{1,2}|\$\{[0-9]{1,2}\}`)
)

// InjectComposeFlags is injectDockerComposeFlags().
func InjectComposeFlags(command, composeFile, envFile string) string {
	replacement := "docker compose"
	if !composeFileFlag.Match(command) {
		replacement += " -f " + composeFile
	}
	if !envFileFlag.Match(command) {
		replacement += " --env-file " + envFile
	}
	at := composeWords.FindStringIndex(command)
	if at == nil {
		return command
	}
	return command[:at[0]] + expandGroups(replacement, command[at[0]:at[1]]) + command[at[1]:]
}

// InjectBuildArgs is injectDockerComposeBuildArgs().
func InjectBuildArgs(command, args string) string {
	if !php.Truthy(phpvalue.Trim(args)) {
		return command
	}
	at := buildWords.FindStringSubmatchIndex(command)
	if at == nil {
		return command
	}
	word := command[at[2]:at[3]]
	return command[:at[2]] + word + " " + expandGroups(args, word, word) + command[at[3]:]
}

// expandGroups is what preg_replace() does with $1, ${1} and \1 in a replacement. PHP also does it with these texts in
// a build argument.
func expandGroups(replacement string, groups ...string) string {
	return groupReference.ReplaceAllStringFunc(replacement, func(reference string) string {
		if reference == `\\` || reference == `\$` {
			return reference[1:]
		}
		if number := php.Int(strings.Trim(reference, `\${}`)); number < len(groups) {
			return groups[number]
		}
		return ""
	})
}
