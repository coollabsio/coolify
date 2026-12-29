package terminalserver

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// The file has the results of the Node server. testdata/commands.mjs tells how to write it. TERMINAL_COMMANDS is another file.
func TestCommandsGiveTheArgumentsOfTheNodeServer(t *testing.T) {
	name := "testdata/commands.jsonl"
	if other := os.Getenv("TERMINAL_COMMANDS"); other != "" {
		name = other
	}
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	lines, accepted, different := bufio.NewScanner(file), 0, 0
	for lines.Scan() {
		var command string
		var hosts []string
		var result json.RawMessage
		if err := json.Unmarshal(lines.Bytes(), &[]any{&command, &hosts, &result}); err != nil {
			t.Fatal(err)
		}
		var want []string
		var message string
		if json.Unmarshal(result, &want) != nil {
			json.Unmarshal(result, &message)
		} else if strings.TrimSpace(want[len(want)-1]) == "" {
			want, message = nil, "Invalid SSH command: No remote command found" // Node opens a shell on the server here.
		}
		got, err := sshArguments(command, hosts)
		if err != nil && err.Error() != message || err == nil && !slices.Equal(got, want) {
			if different++; different <= 10 {
				t.Errorf("%q for %q\n got %q %v\nwant %q %s", command, hosts, got, err, want, message)
			}
		}
		if err == nil {
			accepted++
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	if accepted == 0 {
		t.Error("no command was accepted")
	}
	t.Logf("%d accepted, %d different", accepted, different)
}

func TestCommandWithAnotherArgumentIsRefused(t *testing.T) {
	command := func(change func(string) string) string {
		return "ssh " + change("-i /var/www/html/storage/app/ssh/keys/ssh_key@a -o StrictHostKeyChecking=yes -o UserKnownHostsFile='/var/www/html/storage/app/ssh/known_hosts/known_hosts_a' -o PasswordAuthentication=no "+
			"-o ConnectTimeout=10 -o ServerAliveInterval=20 -F /dev/null -o IdentitiesOnly=yes -o ClearAllForwardings=yes -o ForwardAgent=no -o RequestTTY=no -o LogLevel=ERROR -p '22' -- 'root'@'10.0.0.5'") +
			" 'bash -se' << \\S3cret\nexec bash\nS3cret"
	}
	before := func(text string) func(string) string {
		return func(args string) string { return strings.Replace(args, "-i ", text+" -i ", 1) }
	}
	replace := func(old, new string) func(string) string {
		return func(args string) string { return strings.Replace(args, old, new, 1) }
	}
	if _, err := sshArguments(command(before("-o HostKeyAlias='coolify-a'")), []string{"10.0.0.5"}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(string) string{
		before("-o StrictHostKeyChecking=no"), before("-o ConnectTimeout=5"), before("-p 23"), before("-F /dev/null"), before("-i /var/www/html/storage/app/ssh/keys/ssh_key@b"),
		before("-o ProxyCommand='sh -c id'"), before("-oProxyCommand=id"), before("-o PermitLocalCommand=yes"), before("-o proxycommand=id"), before("-o ControlMaster=auto"), before("-v"), before("-E /tmp/log"),
		replace("-F /dev/null ", ""), replace("-F /dev/null", "-F /tmp/config"), replace("-p '22'", "-p '0'"), replace("-p '22'", "-p '65536'"), replace("-p '22'", "-p '+22'"), replace("-p '22' ", ""),
		replace("ssh_key@a", "ssh_key@../../../.env"), replace("known_hosts_a", "../x"), replace("-o LogLevel=ERROR ", ""), replace("ForwardAgent=no", "ForwardAgent=yes"),
		replace("-- ", ""), replace("--", "-- -oProxyCommand=id"), replace("'root'@", "'-oProxyCommand=id'@"), replace("'10.0.0.5'", "'10.0.0.5' id"), replace("'10.0.0.5'", "'10.0.0.6'"), replace("'10.0.0.5'", "'10.0.0.5@10.0.0.6'"),
	} {
		if args, err := sshArguments(command(change), []string{"10.0.0.5"}); err == nil {
			t.Errorf("%q gives %q", command(change), args)
		}
	}
}
