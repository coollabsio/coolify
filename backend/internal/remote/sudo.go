package remote

import (
	"fmt"
	"regexp"
	"strings"

	"app/internal/phpvalue"
)

// pcreSpace is PCRE's \s, which also matches a vertical tab.
const pcreSpace = `[\s\x0b]`

var (
	negated       = regexp.MustCompile(`^(` + pcreSpace + `*(?:!` + pcreSpace + `+)+)`)
	shellKeyword  = regexp.MustCompile(`^(cd|command|declare|echo|export|local|readonly|return|true|if|fi|for|done|while|until|case|esac|select|then|else|elif|break|continue|do)(?:` + pcreSpace + `|;|$)`)
	ifCondition   = regexp.MustCompile(`^(` + pcreSpace + `*if` + pcreSpace + `+(?:!` + pcreSpace + `+)*)`)
	mkdirCommand  = regexp.MustCompile(`(?s)^(sudo mkdir -p ([^\s\x0b;&|<>]+))(` + pcreSpace + `*(?:(?:&&|;).*)?)$`)
	oneSudoScript = regexp.MustCompile(`^` + pcreSpace + `*sudo (?:ba)?sh -c '(?:[^']|'\\'')*'` + pcreSpace + `*$`)
)

// SudoLines is parseCommandsByLineForSudo() of PHP. The caller passes the SSH user of a non-root server.
func SudoLines(commands []string, user string) []string {
	lines := make([]string, len(commands))
	for i, line := range commands {
		lines[i] = elevate(addOwnershipAfterMkdir(prefixSudo(line), user))
	}
	return lines
}

func prefixSudo(line string) string {
	trimmed := phpvalue.Trim(line)
	if strings.HasPrefix(trimmed, "#") {
		return line
	}
	if negated.MatchString(line) {
		return negated.ReplaceAllString(line, "${1}sudo ")
	}
	if keyword := shellKeyword.FindStringSubmatch(trimmed); keyword != nil {
		if keyword[1] == "if" {
			return ifCondition.ReplaceAllString(line, "${1}sudo ")
		}
		return line
	}
	return "sudo " + line
}

func elevate(line string) string {
	if oneSudoScript.MatchString(line) {
		return line
	}
	complexPipe := strings.Contains(line, " | sh") || strings.Contains(line, " | bash") || strings.Contains(line, " sh -c ") ||
		(strings.Contains(line, " | ") && (strings.Contains(line, "||") || strings.Contains(line, "&&")))
	if rest, ok := strings.CutPrefix(line, "sudo "); ok && complexPipe {
		return "sudo bash -c " + Quote(rest)
	}
	line = strings.ReplaceAll(line, "$(", "$(sudo ")
	if complexPipe {
		return line
	}
	line = strings.ReplaceAll(line, "||", "|| sudo")
	line = strings.ReplaceAll(line, "&&", "&& sudo")
	return addSudoAfterUnquotedPipes(line)
}

// SudoLine is parseLineForSudo() of PHP, which deployments use for each command. The commands of
// execute_remote_command() that start with "docker exec" get only `sudo` in front, see DeploymentLine.
func SudoLine(command, user string) string {
	if !strings.HasPrefix(command, "cd") && !strings.HasPrefix(command, "command") {
		command = "sudo " + command
	}
	command = addOwnershipAfterMkdir(command, user)
	if oneSudoScript.MatchString(command) {
		return command
	}
	command = strings.ReplaceAll(command, "$(", "$(sudo ")
	command = strings.ReplaceAll(command, "`", "`sudo ")
	command = strings.ReplaceAll(command, "||", "|| sudo ")
	command = strings.ReplaceAll(command, "&&", "&& sudo ")
	return addSudoAfterUnquotedPipes(command)
}

// DeploymentLine is the sudo step of ExecuteRemoteCommand::execute_remote_command().
func DeploymentLine(command, user string) string {
	if user == "root" {
		return command
	}
	if strings.HasPrefix(command, "docker exec") {
		return strings.ReplaceAll(command, "docker exec", "sudo docker exec")
	}
	return SudoLine(command, user)
}

func addOwnershipAfterMkdir(line, user string) string {
	match := mkdirCommand.FindStringSubmatch(line)
	if match == nil {
		return line
	}
	path := phpvalue.Trim(match[2])
	if !strings.HasPrefix(path, "/data/coolify") && !strings.HasPrefix(path, "/tmp/coolify") {
		return line
	}
	return fmt.Sprintf("%s && find %s -user root -exec chown -h %s:%s {} + && chmod o-rwx %s%s", match[1], match[2], user, user, match[2], match[3])
}

func addSudoAfterUnquotedPipes(line string) string {
	var out strings.Builder
	var quote byte
	for i := 0; i < len(line); i++ {
		if quote == 0 && strings.HasPrefix(line[i:], " | ") {
			out.WriteString(" | ")
			if !strings.HasPrefix(line[i+3:], "sudo ") {
				out.WriteString("sudo ")
			}
			i += 2
			continue
		}
		char := line[i]
		out.WriteByte(char)
		switch {
		case char == '\\' && quote != '\'' && i+1 < len(line):
			i++
			out.WriteByte(line[i])
		case quote == 0 && (char == '\'' || char == '"'):
			quote = char
		case char == quote:
			quote = 0
		}
	}
	return out.String()
}

// Quote is escapeshellarg() of PHP.
func Quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// QuoteAll quotes each word and joins them with spaces.
func QuoteAll(words []string) string {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = Quote(word)
	}
	return strings.Join(quoted, " ")
}
