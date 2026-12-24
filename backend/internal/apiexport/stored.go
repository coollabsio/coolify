package apiexport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/phpvalue"

	"go.laravel.com/crypt"
)

// Reader reads the resources of an environment in the form of the file. The plan of a file compares against it.
type Reader struct{ x exporter }

// NewReader reads through a transaction. root is the directory of the PHP application.
func NewReader(ctx context.Context, tx *sql.Tx, enc *crypt.Encrypter, root string) Reader {
	return Reader{exporter{ctx: ctx, tx: tx, crypt: enc, root: root}}
}

// File is the coolify.json of an environment. The caller must be allowed to read the secrets of the team.
func (r Reader) File(environment int64, p access.Principal) (*phpvalue.Map, error) {
	return r.Resource(environment, "", p)
}

// Resource is File with only one resource of the environment.
func (r Reader) Resource(environment int64, uuid string, p access.Principal) (*phpvalue.Map, error) {
	var s scope
	if err := s.read(r.x.ctx, r.x.tx, p.TeamID, "e.id=$2", environment); err != nil {
		return nil, err
	}
	return r.x.export(s, p, uuid)
}

// plainSlashes is JSON_UNESCAPED_SLASHES for the output of apiwrite.Encode.
var plainSlashes = strings.NewReplacer(`\\`, `\\`, `\/`, "/")

// Text is the pretty-printed file, with a final newline.
func Text(file *phpvalue.Map) ([]byte, error) {
	if _, empty := file.Get("resources").(struct{}); empty {
		file.Set("resources", json.RawMessage("{}"))
	}
	raw, err := apiwrite.Encode(file)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(plainSlashes.Replace(string(raw))), "", "    "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// Stored is one resource of an environment.
type Stored struct{ r resource }

// Resources are all resources of an environment, by type in the order of the registry.
func (r Reader) Resources(environment int64) ([]Stored, error) {
	var all []Stored
	for _, k := range kinds {
		found, err := r.x.resources(k, environment)
		if err != nil {
			return nil, err
		}
		for _, one := range found {
			all = append(all, Stored{one})
		}
	}
	return all, nil
}

// Read is the read() of the adapter, with values as json_decode() gives them.
func (r Reader) Read(s Stored) (*phpvalue.Map, error) {
	value, err := r.x.read(s.r)
	if err != nil {
		return nil, err
	}
	result := phpvalue.New()
	for _, key := range value.Keys() {
		result.Set(key, plain(value.Get(key)))
	}
	return result, nil
}

// plain gives numbers their PHP type, and an array with the keys of a list the form of a list.
func plain(value any) any {
	switch v := value.(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		f, _ := v.Float64()
		return f
	case int:
		return int64(v)
	case []any:
		list := make([]any, len(v))
		for i, item := range v {
			list[i] = plain(item)
		}
		return list
	case *phpvalue.Map:
		if v.Len() == 0 {
			return []any{}
		}
		m := phpvalue.New()
		for _, key := range v.Keys() {
			m.Set(key, plain(v.Get(key)))
		}
		return m
	}
	return value
}

func (s Stored) Type() string  { return s.r.kind.name }
func (s Stored) Class() string { return `App\Models\` + s.r.kind.Model }
func (s Stored) ID() int64     { return s.r.id }
func (s Stored) UUID() string  { return s.r.uuid }
func (s Stored) Name() string  { return text(s.r.row, "name") }

// Key is the config_key, "" for a resource that the file does not manage.
func (s Stored) Key() string { return text(s.r.row, "config_key") }

// Managed tells whether the resource has a key.
func (s Stored) Managed() bool { return s.r.row.Get("config_key") != nil }

// Column is the text of a column.
func (s Stored) Column(name string) string { return text(s.r.row, name) }

// Image is the image of a database, as its model gives it.
func (s Stored) Image() any { return attribute(field{Column: "image"}, s.r.row) }

// DockerfileHealthCheck tells whether a deployment found a HEALTHCHECK in the Dockerfile.
func (s Stored) DockerfileHealthCheck() bool { return truthy(s.r.row.Get("custom_healthcheck_found")) }

// Field is a column that the file manages.
type Field struct {
	Table, Column, Path string
	Default             any
	Type, Format        string
}

func fieldsOf(list []field) []Field {
	var out []Field
	for _, f := range list {
		if !special[f.Path] {
			out = append(out, Field{f.Table, f.Column, f.Path, cast(f.JSON, f.Default), f.JSON, f.Format})
		}
	}
	return out
}

func kindOf(name string) kind {
	for _, k := range kinds {
		if k.name == name {
			return k
		}
	}
	return kind{}
}

// Known tells whether the file can have resources of a type.
func Known(kind string) bool { return kindOf(kind).name != "" }

// Fields are the columns of a type with a path of their own.
func Fields(kind string) []Field { return fieldsOf(kindOf(kind).Fields) }

// ServiceFields are the columns of the applications and the databases of a service.
func ServiceFields() (applications, databases []Field) {
	k := kindOf("service")
	return fieldsOf(k.Applications), fieldsOf(k.Databases)
}

// Volumes are the keys of the volumes that Coolify creates with a database.
func Volumes(kind string) []string { return kindOf(kind).volumes }

// VolumeKey is the name of a volume without the UUID of its resource.
func VolumeKey(uuid, name string) string { return volumeKey(uuid, name) }

// NormalizeDomain is FieldValues::normalizeDomain().
func NormalizeDomain(domain string) string { return normalizeDomain(domain) }

// PredefinedNetwork tells whether a template always connects to the predefined network.
func PredefinedNetwork(template string) bool {
	for _, name := range predefinedNetwork {
		if name == template {
			return true
		}
	}
	return false
}
