package logdrain

import (
	"cmp"
	"errors"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
)

// variable is one line of the .env file. The configuration of Fluent Bit reads it as ${name}.
type variable struct{ name, value string }

type files struct {
	config, parsers string
	env             []variable
}

const defaultParsers = `
[PARSER]
    Name        empty_line_skipper
    Format      regex
    Regex       /^(?!\s*$).+/
`

// pipeline is the input and the filters of every drain. Rename keeps a key that exists, so the container labels fill a
// field only when the container does not have the Coolify variables. Then the labels are removed.
const pipeline = `
[SERVICE]
    Flush     5
    Daemon    off
    Log_Level warn
    Parsers_File  parsers.conf
[INPUT]
    Name              forward
    Buffer_Chunk_Size 1M
    Buffer_Max_Size   6M
[FILTER]
    Name grep
    Match *
    Exclude log ^127\.0\.0\.1\s
[FILTER]
    Name                modify
    Match               *
    Set                 coolify.server_name {server}
    Rename              COOLIFY_APP_NAME coolify.app_name
    Rename              COOLIFY_PROJECT_NAME coolify.project_name
    Rename              COOLIFY_SERVER_IP coolify.server_ip
    Rename              COOLIFY_ENVIRONMENT_NAME coolify.environment_name
    Rename              coolify.resourceName coolify.app_name
    Rename              coolify.projectName coolify.project_name
    Rename              coolify.environmentName coolify.environment_name
    Rename              coolify.serviceName coolify.service_name
    Remove              coolify.resourceName
    Remove              coolify.projectName
    Remove              coolify.environmentName
`

const newRelicOutput = `[OUTPUT]
    Name nrlogs
    Match *
    license_key ${LICENSE_KEY}
    # https://log-api.eu.newrelic.com/log/v1 - EU
    # https://log-api.newrelic.com/log/v1 - US
    base_uri ${BASE_URI}
`

const axiomOutput = `[OUTPUT]
    Name            http
    Match           *
    Host            ${AXIOM_DOMAIN}
    Port            443
    URI             /v1/ingest/${AXIOM_DATASET_NAME}
    # Authorization Bearer should be an API token
    Header Authorization Bearer ${AXIOM_API_KEY}
    compress gzip
    format json
    json_date_key _time
    json_date_format iso8601
    tls On
`

var gaps = regexp.MustCompile(`[\s\x00-\x1F\x7F]+`)

// filesOf is fluentBitFiles(). config is logDrainConfig() of the settings.
func filesOf(kind Type, config *apiwrite.Map, server string) (files, error) {
	// Fluent Bit reads its config line by line and splits Set on spaces, so the name must be one word.
	input := strings.Replace(pipeline, "{server}", gaps.ReplaceAllString(php.TrimSpace(server), "-"), 1)
	text := func(key string) string { return apiwrite.String(config.Get(key)) }
	switch kind {
	case NewRelic:
		return files{input + newRelicOutput, defaultParsers, []variable{{"LICENSE_KEY", text("license_key")}, {"BASE_URI", text("base_uri")}}}, nil
	case Axiom:
		domain := php.TrimSpace(text("domain"))
		if domain == "0" {
			domain = ""
		}
		return files{input + axiomOutput, defaultParsers, []variable{
			{"AXIOM_DOMAIN", cmp.Or(domain, "us-east-1.aws.edge.axiom.co")}, {"AXIOM_DATASET_NAME", text("dataset_name")}, {"AXIOM_API_KEY", text("api_key")},
		}}, nil
	}
	own := files{config: text("config"), parsers: text("parser_config")}
	if reason := CheckFluentBit(own.config, false); reason != "" {
		return own, errors.New("Custom log drain config is not allowed: " + reason)
	}
	if reason := CheckFluentBit(own.parsers, true); reason != "" {
		return own, errors.New("Custom log drain parser config is not allowed: " + reason)
	}
	return own, nil
}

// envFile writes one NAME=value for each line, as Docker Compose reads it. A line break could add a variable.
func envFile(env []variable) (string, error) {
	var out strings.Builder
	for _, v := range env {
		if strings.ContainsAny(v.value, "\r\n\x00") {
			return "", errors.New("The log drain value " + v.name + " must be on one line.")
		}
		out.WriteString(v.name + "=" + v.value + "\n")
	}
	return out.String(), nil
}
