package golden

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Reply struct {
	Stdout, Stderr string
	ExitCode       int
}

type Transport struct {
	Now          time.Time
	advanceSleep bool
	hosts        map[string]string
	server, http []any
	counts       []int
	recorded     Transcript
}

func NewTransport(fixture map[string]any) *Transport {
	t := &Transport{hosts: map[string]string{}}
	for _, key := range []string{"server", "build_server"} {
		server, _ := fixture[key].(map[string]any)
		name, _ := server["name"].(string)
		if ip, ok := server["ip"].(string); ok {
			t.hosts[name] = ip
		}
	}
	stamp, _ := fixture["now"].(string)
	t.Now, _ = time.Parse(time.RFC3339, stamp)
	t.advanceSleep, _ = fixture["sleeps_move_time"].(bool)
	t.server, _ = fixture["server_replies"].([]any)
	t.http, _ = fixture["http_replies"].([]any)
	t.counts = make([]int, len(t.server))
	t.recorded.Operation, _ = fixture["operation"].(string)
	t.recorded.Files = map[string]string{}
	return t
}

// Call accepts the normalized call that the destination receives. Files are
// recorded separately at the point of writing, as in the PHP golden decoder.
func (t *Transport) Call(c Call) Reply {
	return t.record(c, c.Input)
}

var teeCommand = regexp.MustCompile(`^(?:sudo )?(docker exec -i \S+ )?tee ('(?:[^']|'\\'')*'|\S+)(?: > /dev/null)?$`)

// Stdin normalizes tee writes without executing the command. Replies still
// match the original stdin, even if the transcript uses a file placeholder.
func (t *Transport) Stdin(host, command, input string) Reply {
	c := Call{Via: "stdin", Host: host, Command: command, Input: input}
	if parts := teeCommand.FindStringSubmatch(command); parts != nil {
		if parts[1] != "" {
			host = "helper"
		}
		path := strings.ReplaceAll(strings.Trim(parts[2], "'"), `'\''`, "'")
		t.WriteFile(host, path, input)
		c.Input = "<file " + path + ">"
	}
	return t.record(c, input)
}

func (t *Transport) record(c Call, input string) Reply {
	t.recorded.Calls = append(t.recorded.Calls, c)
	command := c.Script + c.Command + "\n" + input
	for i, v := range t.server {
		r, _ := v.(map[string]any)
		if host, ok := r["host"].(string); ok && host != t.hosts[c.Host] && host != c.Host {
			continue
		}
		match, _ := r["match"].(string)
		if match == "" || !strings.Contains(command, match) {
			continue
		}
		output := r["stdout"]
		if list, ok := output.([]any); ok {
			output = nil
			if len(list) > 0 {
				output = list[min(t.counts[i], len(list)-1)]
				t.counts[i]++
			}
		}
		seconds, _ := r["duration"].(int)
		t.Now = t.Now.Add(time.Duration(seconds) * time.Second)
		code, _ := r["exit_code"].(int)
		return Reply{text(output), text(r["stderr"]), code}
	}
	return Reply{}
}

func text(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func (t *Transport) WriteFile(host, path, contents string) {
	t.recorded.Files[host+":"+path] = contents
}

func (t *Transport) HTTP(request Request) (int, any) {
	t.recorded.HTTP = append(t.recorded.HTTP, request)
	for _, v := range t.http {
		r, _ := v.(map[string]any)
		match, _ := r["match"].(string)
		if match == "" || !strings.Contains(request.Method+" "+request.URL, match) {
			continue
		}
		status, ok := r["status"].(int)
		if !ok {
			status = 200
		}
		body := r["body"]
		if body == nil {
			body = ""
		}
		return status, body
	}
	return 200, ""
}

func (t *Transport) Sleep(d time.Duration) {
	if t.advanceSleep {
		t.Now = t.Now.Add(d)
	}
}

func (t *Transport) Transcript(failure error) Transcript {
	out := t.recorded
	out.Calls = slices.Clone(out.Calls)
	out.Files = maps.Clone(out.Files)
	out.HTTP = slices.Clone(out.HTTP)
	if failure != nil {
		message := failure.Error()
		out.Error = &message
	}
	return out
}
