package export

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"

	"app/internal/phpvalue"
)

// The PHP registry is the source of fields.json. To update it, run the export case of
// scripts/test-laravel-go-extended with UPDATE_EXPORT_FIELDS=1.
//
//go:embed fields.json
var registry []byte

type field struct {
	Table, Column, Path string
	Default             any
	JSON, Format, Cast  string
}

type kind struct {
	name          string
	Table, Model  string
	Fields        []field
	Applications  []field
	Databases     []field
	volumes, keys []string
}

var kinds = load()

func load() []kind {
	var parsed map[string]kind
	if err := json.Unmarshal(registry, &parsed); err != nil {
		panic(err)
	}
	// The order of the resources in the file, and the volumes and variables that Coolify creates.
	list := []kind{
		{name: "application"}, {name: "service"},
		{name: "postgresql", volumes: []string{"postgres-data"}},
		{name: "mysql", volumes: []string{"mysql-data"}},
		{name: "mariadb", volumes: []string{"mariadb-data"}},
		{name: "mongodb", volumes: []string{"mongodb-configdb", "mongodb-db"}},
		{name: "redis", volumes: []string{"redis-data"}, keys: []string{"REDIS_PASSWORD", "REDIS_USERNAME"}},
		{name: "keydb", volumes: []string{"keydb-data"}},
		{name: "dragonfly", volumes: []string{"dragonfly-data"}},
		{name: "clickhouse", volumes: []string{"clickhouse-data"}},
		{name: "sqlite", volumes: []string{"sqlite-data"}},
	}
	for i, k := range list {
		full := parsed[k.name]
		full.name, full.volumes, full.keys = k.name, k.volumes, k.keys
		list[i] = full
	}
	return list
}

// special are the paths that need more than one column. They have their own code.
var special = map[string]bool{
	"name": true, "server": true, "destination": true, "source.app": true, "source.deploy_key": true,
	"domains": true, "labels": true, "template": true, "compose": true,
}

func text(row *phpvalue.Map, column string) string { return toText(row.Get(column)) }

// toText is the string cast of a scalar.
func toText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		// A PHP string cast keeps 14 significant digits.
		short, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 14, 64), 64)
		return strconv.FormatFloat(short, 'f', -1, 64)
	case bool:
		if v {
			return "1"
		}
	}
	return ""
}

func toFloat(value any) float64 {
	v, _ := strconv.ParseFloat(toText(value), 64)
	return v
}

func toInt(value any) int64 { return int64(math.Trunc(toFloat(value))) }

func truthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != "" && v != "0"
	case []any:
		return len(v) > 0
	case *phpvalue.Map:
		return v.Len() > 0
	}
	return toFloat(value) != 0
}

func filled(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return phpvalue.Filled(v)
	case []any:
		return len(v) > 0
	case *phpvalue.Map:
		return v.Len() > 0
	}
	return true
}

func isEmptyValue(value any) bool {
	return value == "" || value == nil || !filled(value) && !isText(value)
}

func isText(value any) bool { _, ok := value.(string); return ok }

// cast is FieldValues::cast(). Integers become int64, so that two casts compare with ==.
func cast(kind string, value any) any {
	if value == nil {
		return nil
	}
	switch kind {
	case "boolean":
		return truthy(value)
	case "integer":
		switch v := value.(type) {
		case json.Number, int64, float64:
			return toInt(v)
		case bool:
			return v
		case string:
			if _, err := strconv.ParseFloat(phpvalue.Trim(v), 64); err == nil {
				return toInt(phpvalue.Trim(v))
			}
		}
		return value
	case "number":
		return toFloat(value)
	case "string":
		switch value.(type) {
		case []any, *phpvalue.Map:
			return value
		}
		return toText(value)
	}
	return value
}

var generatedCookie = regexp.MustCompile(`^lb(_[a-z0-9]{10})?$`)

// GeneratedCookieName tells whether Coolify chose the name of the sticky session cookie. Such a name is not a setting of coolify.json.
func GeneratedCookieName(name string) bool { return generatedCookie.MatchString(name) }

func isGenerated(value any) bool {
	name, ok := value.(string)
	return ok && GeneratedCookieName(name)
}

func isDefault(f field, value any) bool {
	if f.Column == "sticky_session_cookie_name" && isGenerated(value) {
		return true
	}
	if isEmptyValue(value) {
		return isEmptyValue(f.Default)
	}
	return phpvalue.SameScalar(cast(f.JSON, f.Default), value)
}

// attribute reads a column with the cast and the accessor of its model.
func attribute(f field, row *phpvalue.Map) any {
	value := row.Get(f.Column)
	raw, isText := value.(string)
	switch {
	case value == nil:
		return nil
	case f.Column == "image":
		return cleanImage(toText(value))
	case f.Column == "custom_nginx_configuration":
		return decodeLoose(raw)
	case f.Column == "custom_network_aliases":
		if aliases, err := phpvalue.Decode([]byte(raw)); err == nil {
			if list, ok := aliases.([]any); ok {
				parts := make([]string, len(list))
				for i, alias := range list {
					parts[i] = toText(alias)
				}
				return strings.Join(parts, ",")
			}
		}
	case f.Cast == "array" && isText:
		decoded, err := phpvalue.Decode([]byte(raw))
		if err != nil {
			return nil
		}
		return decoded
	}
	return value
}

var (
	lineBreak = regexp.MustCompile(`\r\n|[\n\v\f\r]`)
	htmlTag   = regexp.MustCompile(`<[^>]*>`)
	control   = regexp.MustCompile(`[\x00-\x1F\x7F]`)
	notBase64 = regexp.MustCompile(`[^A-Za-z0-9+/]`)
)

// cleanImage is sanitize_string(), which the image accessor applies.
func cleanImage(image string) string {
	image = html.EscapeString(htmlTag.ReplaceAllString(image, ""))
	image = strings.NewReplacer("&#34;", "&quot;", "&#39;", "&apos;").Replace(image)
	return phpvalue.Trim(control.ReplaceAllString(image, ""))
}

func decodeLoose(text string) string {
	decoded, _ := base64.RawStdEncoding.DecodeString(notBase64.ReplaceAllString(text, ""))
	return string(decoded)
}

// decodeBase64 gives the text itself when it is not strict base64.
func decodeBase64(text string) string {
	compact := strings.NewReplacer(" ", "", "\t", "", "\r", "", "\n", "").Replace(text)
	trimmed := strings.TrimRight(compact, "=")
	if len(compact) != len(trimmed) && len(compact)%4 != 0 {
		return text
	}
	decoded, err := base64.RawStdEncoding.DecodeString(trimmed)
	if err != nil {
		return text
	}
	return string(decoded)
}

func toFile(f field, stored any) any {
	if stored == nil {
		return nil
	}
	switch f.Format {
	case "base64":
		stored = decodeBase64(toText(stored))
	case "lines":
		lines := []any{}
		for _, line := range lineBreak.Split(toText(stored), -1) {
			if line = phpvalue.Trim(line); line != "" {
				lines = append(lines, line)
			}
		}
		stored = lines
	case "json_text":
		if raw, ok := stored.(string); ok {
			decoded, err := phpvalue.Decode([]byte(raw))
			if err != nil {
				return nil
			}
			stored = decoded
		}
	}
	return cast(f.JSON, stored)
}

// readFields adds each column that differs from its default.
func readFields(result *phpvalue.Map, fields []field, rows map[string]*phpvalue.Map) {
	for _, f := range fields {
		if special[f.Path] {
			continue
		}
		value := toFile(f, attribute(f, rows[f.Table]))
		if value != nil && !isDefault(f, value) {
			result.SetPath(f.Path, value)
		}
	}
}

func normalizeDomain(domain string) string {
	domain = phpvalue.Trim(domain)
	url, ok := phpvalue.ParseURL(domain)
	if !ok || url.Host == "" {
		return strings.TrimRight(domain, "/")
	}
	scheme := strings.ToLower(url.Scheme)
	if scheme == "" {
		scheme = "http"
	}
	result := scheme + "://" + strings.ToLower(url.Host)
	if url.HasPort {
		result += ":" + strconv.Itoa(url.Port)
	}
	result += strings.TrimRight(url.Path, "/")
	if url.HasQuery {
		result += "?" + url.Query
	}
	return result
}

func domainList(stored string) []any {
	domains := []any{}
	for domain := range strings.SplitSeq(stored, ",") {
		if domain = phpvalue.Trim(domain); domain != "" {
			domains = append(domains, normalizeDomain(domain))
		}
	}
	return domains
}
