package remote

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"strings"
)

// quotedOptions are the ssh options that SshMultiplexingHelper escapes. The others hold only fixed text and numbers.
var quotedOptions = []string{"ControlPath=", "HostKeyAlias=", "UserKnownHostsFile=", "ProxyCommand="}

func sessionWord(previous, word string) string {
	if word == "UserKnownHostsFile=/dev/null" {
		return word
	}
	if previous == "-i" || previous == "-p" {
		return Quote(word)
	}
	for _, option := range quotedOptions {
		if strings.HasPrefix(word, option) {
			name, value, _ := strings.Cut(word, "=")
			return name + "=" + Quote(value)
		}
	}
	return word
}

// SessionCommand is SshMultiplexingHelper::generateSshCommand() without a time limit: the text that the terminal server
// parses and runs in a PTY. The text must stay the same as in PHP, because the terminal server checks each option.
func (r *Runner) SessionCommand(ctx context.Context, s *Server, command string) (string, error) {
	argv, err := r.sshArgv(ctx, s, "", false, 0)
	if err != nil {
		return "", err
	}
	words := argv[:len(argv)-2] // Without user@host and the command.
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = sessionWord(words[max(i-1, 0)], word)
	}
	// Nobody can guess the delimiter, so the command cannot end the document. PHP uses a bcrypt hash of the same length.
	secret := make([]byte, 60)
	rand.Read(secret)
	delimiter := base64.StdEncoding.EncodeToString(secret)
	return strings.Join(quoted, " ") + " " + Quote(s.User) + "@" + Quote(s.IP) + " '" + batchShell + "' << \\" + delimiter + "\n" +
		strings.ReplaceAll(command, delimiter, "") + "\n" + delimiter, nil
}
