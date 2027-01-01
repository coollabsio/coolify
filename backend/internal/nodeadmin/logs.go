package nodeadmin

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/remote"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	DefaultLogLimit = 200
	MaxLogLimit     = 500
	logTime         = 12 * time.Second
)

// Sources are FetchNodeLogs::SOURCES in their order.
var Sources = []string{"sentinel", "corrosion", "discovery_dns", "journal"}

var sourceLabels = map[string]string{
	"sentinel": "Sentinel", "corrosion": "Corrosion", "discovery_dns": "Discovery DNS", "journal": "System journal (SSH)",
}

var journalUnits = map[string]string{
	"sentinel": "sentinel.service", "corrosion": "corrosion.service", "discovery_dns": "coolify-discovery-dns.service", "journal": "sentinel.service",
}

// SourceLabel is FetchNodeLogs::SOURCES[$source].
func SourceLabel(source string) string { return sourceLabels[source] }

// LogEvent is one event of NodeServiceLogs::read().
type LogEvent struct {
	TimestampUnixMs int64             `json:"timestamp_unix_ms"`
	Level           string            `json:"level"`
	Component       string            `json:"component"`
	Message         string            `json:"message"`
	Fields          map[string]string `json:"fields"`
}

// LogsResult is the answer of NodeServiceLogs::read().
type LogsResult struct {
	Events    []LogEvent `json:"events"`
	Transport any        `json:"transport"`
	Truncated bool       `json:"truncated"`
	LoadError any        `json:"loadError"`
}

var (
	bearerPattern = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+`)
	jwtPattern    = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]*)?`)
	secretPrefix  = regexp.MustCompile(`(?i)\b([A-Za-z0-9_-]*(?:token|password|passwd|secret|api[_-]?key)["']?\s*[=:]\s*["']?)`)
	ansiPattern   = regexp.MustCompile(`\x1b\[[0-9;]*m`)
)

// Redact is FetchNodeLogs::redact().
func Redact(text string) string {
	text = bearerPattern.ReplaceAllString(text, "$1 [redacted]")
	text = jwtPattern.ReplaceAllString(text, "[redacted]")
	matches := secretPrefix.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var out strings.Builder
	last := 0
	for _, at := range matches {
		out.WriteString(text[last:at[1]])
		last = at[1]
		end := at[1]
		for end < len(text) && !strings.ContainsRune(" \t\r\n\"'&,;", rune(text[end])) {
			end++
		}
		value := text[at[1]:end]
		switch {
		case end == at[1]:
			// No value follows the key. PHP's pattern does not match it.
		case strings.HasPrefix(strings.ToLower(value), "[redacted]"):
			out.WriteString(value)
		default:
			out.WriteString("[redacted]")
		}
		last = end
	}
	out.WriteString(text[last:])
	return out.String()
}

// FetchNodeLogs is App\Actions\Sentinel\FetchNodeLogs::handle().
func FetchNodeLogs(ctx context.Context, s *apiwrite.Service, node *models.Node, source string, limit int) (LogsResult, error) {
	if _, ok := sourceLabels[source]; !ok {
		return LogsResult{}, errors.New("Unknown log source.")
	}
	if limit < 1 || limit > MaxLogLimit {
		return LogsResult{}, errors.New("The log limit must be between 1 and " + strconv.Itoa(MaxLogLimit) + ".")
	}
	if source != "journal" {
		result, ok, err := readLogsThroughLink(ctx, node, source, limit)
		if ok {
			return result, nil
		}
		if err != nil {
			return LogsResult{}, err
		}
	}
	return readLogsThroughSSH(ctx, s, node, source, limit)
}

func readLogsThroughLink(ctx context.Context, node *models.Node, source string, limit int) (LogsResult, bool, error) {
	if supported, known := clusternode.Supports(node, protocol.CapabilityLogsRead); known && !supported {
		return LogsResult{}, false, nil
	}
	enum := controlv1.LogSource_LOG_SOURCE_SENTINEL
	switch source {
	case "corrosion":
		enum = controlv1.LogSource_LOG_SOURCE_CORROSION
	case "discovery_dns":
		enum = controlv1.LogSource_LOG_SOURCE_DISCOVERY_DNS
	}
	ctx, cancel := context.WithTimeout(ctx, logTime)
	defer cancel()
	result, err := nodelink.Send(ctx, clusternode.Link(), node.UUID, &controlv1.Command{
		CommandType: protocol.CapabilityLogsRead,
		Payload:     &controlv1.Command_LogsRead{LogsRead: &controlv1.LogsReadRequest{Source: enum, Limit: uint32(limit)}},
	})
	switch {
	case errors.Is(err, nodelink.ErrOffline), errors.Is(err, nodelink.ErrUnsupported), errors.Is(err, nodelink.ErrDisconnected), errors.Is(err, nodelink.ErrOutcomeUnknown), errors.Is(err, context.DeadlineExceeded):
		return LogsResult{}, false, nil
	case err != nil:
		return LogsResult{}, false, Refusal("Sentinel could not read " + sourceLabels[source] + " logs: " + err.Error())
	}
	answer := result.GetLogsRead()
	if answer == nil {
		return LogsResult{}, false, Refusal("Sentinel returned an invalid log response.")
	}
	events := make([]LogEvent, 0, len(answer.GetEvents()))
	for _, event := range answer.GetEvents() {
		if len(events) >= MaxLogLimit {
			break
		}
		fields := map[string]string{}
		for name, value := range event.GetFields() {
			fields[name] = Redact(value)
		}
		events = append(events, LogEvent{TimestampUnixMs: event.GetTimestampUnixMs(), Level: event.GetLevel(), Component: event.GetComponent(),
			Message: Redact(event.GetMessage()), Fields: fields})
	}
	return LogsResult{Events: events, Transport: "flux", Truncated: answer.GetTruncated()}, true, nil
}

func readLogsThroughSSH(ctx context.Context, s *apiwrite.Service, node *models.Node, source string, limit int) (LogsResult, error) {
	unit, ok := journalUnits[source]
	if !ok {
		return LogsResult{}, errors.New("Unknown log source.")
	}
	command := "journalctl --unit " + remote.Quote(unit) + " --no-pager --output json --lines " + strconv.Itoa(limit)
	out, err := s.Remote.Run(ctx, clusternode.SSH(node), []string{command}, remote.Opts{Timeout: 30 * time.Second, DisableMultiplexing: true, MaxAttempts: 1})
	if err != nil {
		return LogsResult{}, err
	}
	events := parseJournal(out.Text, unit)
	return LogsResult{Events: events, Transport: "ssh", Truncated: len(events) >= limit}, nil
}

// parseJournal is FetchNodeLogs::parseJournal().
func parseJournal(output, unit string) []LogEvent {
	component := strings.TrimSuffix(unit, ".service")
	events := []LogEvent{}
	for line := range strings.Lines(strings.TrimSpace(output)) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		decoder := json.NewDecoder(strings.NewReader(line))
		decoder.UseNumber()
		var entry map[string]any
		if decoder.Decode(&entry) != nil {
			continue
		}
		timestamp, ok := numberValue(entry["__REALTIME_TIMESTAMP"])
		if !ok {
			continue
		}
		message, ok := journalMessage(entry["MESSAGE"])
		if !ok {
			continue
		}
		fields := map[string]string{}
		if pid, ok := entry["_PID"]; ok && pid != nil && !isCollection(pid) {
			if n, ok := numberValue(pid); ok {
				fields["pid"] = strconv.FormatInt(n, 10)
			} else if text, ok := pid.(string); ok {
				fields["pid"] = text
			}
		}
		level := "info"
		if priority, ok := numberValue(entry["PRIORITY"]); ok {
			switch {
			case priority <= 3:
				level = "error"
			case priority == 4:
				level = "warn"
			case priority <= 6:
				level = "info"
			default:
				level = "debug"
			}
		}
		events = append(events, LogEvent{TimestampUnixMs: timestamp / 1000, Level: level, Component: component,
			Message: Redact(ansiPattern.ReplaceAllString(message, "")), Fields: fields})
	}
	return events
}

func isCollection(value any) bool {
	switch value.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

func numberValue(value any) (int64, bool) {
	switch v := value.(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n, true
		}
		if f, err := v.Float64(); err == nil {
			return int64(f), true
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			return n, true
		}
	case float64:
		return int64(v), true
	case int64:
		return v, true
	}
	return 0, false
}

func journalMessage(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case []any:
		bytes := make([]byte, 0, len(v))
		for _, item := range v {
			n, ok := numberValue(item)
			if !ok || n < 0 || n > 255 {
				return "", false
			}
			bytes = append(bytes, byte(n))
		}
		return string(bytes), true
	}
	return "", false
}

// ReadServiceLogs is NodeServiceLogs::read().
func ReadServiceLogs(ctx context.Context, s *apiwrite.Service, node *models.Node, source string, limit int) LogsResult {
	result, err := FetchNodeLogs(ctx, s, node, source, limit)
	if err != nil {
		message := "Could not read logs from this Node."
		if refusal, ok := errors.AsType[Refusal](err); ok {
			message = string(refusal)
		}
		return LogsResult{Events: []LogEvent{}, Transport: nil, Truncated: false, LoadError: message}
	}
	return result
}
