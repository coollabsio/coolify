// Package composestore connects the Compose parser in internal/compose with the
// database. It reads the rows of a service or a Compose application, runs the
// parser, and writes the changed rows in the order of PHP.
//
// The parser applies the model events itself, so the writes skip the hooks of
// apiwrite and keep the audit events. Use it in the transaction that locks the
// resource. Live jobs use it through apiwrite.Service.InTx.
package composestore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/envvars"
)

// store holds the rows behind the state of one parser call.
type store struct {
	unit   *apiwrite.Unit
	owner  *envvars.Owner
	rows   map[any]*apiwrite.Record // *Part, *Volume, *File, *Database, *Variable or *Preview
	owners map[any]*apiwrite.Record // the resource of each *Volume and *File
}

// Service is a service with the state for the parser. Change State only through
// the methods of the parser, then call Save.
type Service struct {
	store
	Record  *apiwrite.Record
	State   *compose.Service
	Written any // The *servicefiles.Files that the legacy parser wrote.
}

// Application is a Compose application with the state for the parser.
type Application struct {
	store
	Record *apiwrite.Record
	State  *compose.Application
}

// ParseService is $service->parse(): it reads the rows, runs serviceParser() and
// saves the result. The document is empty for a file that is not valid YAML.
// A *compose.Error is an exception of the parser.
func ParseService(u *apiwrite.Unit, service *apiwrite.Record) (*php.Array, error) {
	s, err := LoadService(u, service)
	if err != nil {
		return nil, err
	}
	return s.Parse()
}

// ParseApplication is $application->parse().
func ParseApplication(u *apiwrite.Unit, application *apiwrite.Record, options compose.ApplicationParse) (*php.Array, error) {
	a, err := LoadApplication(u, application)
	if err != nil {
		return nil, err
	}
	return a.Parse(options)
}

// Parse runs serviceParser() and saves the rows.
func (s *Service) Parse() (*php.Array, error) {
	document, err := compose.ParseService(s.State)
	if err != nil {
		return nil, err
	}
	if err := s.Save(); err != nil {
		return nil, err
	}
	if s.State.IsLegacy() {
		if s.Written, err = WriteLegacyFiles(s.unit, s.Record); err != nil {
			return document, &FilesError{err}
		}
	}
	return document, nil
}

// FilesError tells that the legacy parser saved the rows, but not the files on the server.
type FilesError struct{ Err error }

func (e *FilesError) Error() string { return e.Err.Error() }
func (e *FilesError) Unwrap() error { return e.Err }

// WriteLegacyFiles is the saveComposeConfigs() call of the legacy service parser: it writes the files on the server. The
// package servicefiles, which needs this one, sets it.
var WriteLegacyFiles = func(*apiwrite.Unit, *apiwrite.Record) (any, error) {
	return nil, errors.New("composestore: servicefiles is not linked")
}

// Parse runs applicationParser() and saves the rows.
func (a *Application) Parse(options compose.ApplicationParse) (*php.Array, error) {
	document, err := compose.ParseApplication(a.State, options)
	if err != nil {
		return nil, err
	}
	return document, a.Save()
}

// Part gives the state of a service application or database, or nil.
func (s *Service) Part(rec *apiwrite.Record) *compose.Part {
	for _, part := range s.State.Parts {
		if row := s.rows[part]; row.ID() == rec.ID() && row.Model.Type == rec.Model.Type {
			return part
		}
	}
	return nil
}

// PartRecord gives the row of a part.
func (s *Service) PartRecord(part *compose.Part) *apiwrite.Record { return s.rows[part] }

// SetDomain is $part->update(['fqdn' => $fqdn]) with the model events of the
// domain, followed by updateCompose() when parse is true.
func (s *Service) SetDomain(part *compose.Part, fqdn *string, updateCompose bool) error {
	if err := compose.SetDomain(s.State, part, fqdn); err != nil {
		return err
	}
	if err := s.Save(); err != nil || !updateCompose {
		return err
	}
	return s.UpdateCompose(part)
}

// UpdateCompose is updateCompose($part).
func (s *Service) UpdateCompose(part *compose.Part) error {
	if err := compose.UpdateCompose(s.State, part); err != nil {
		return err
	}
	return s.Save()
}

// ParsingVersion is the compose_parsing_version of a service or an application for the parser.
func ParsingVersion(rec *apiwrite.Record) string {
	if version := rec.Raw("compose_parsing_version"); version != nil && String(version) != "" {
		return String(version)
	}
	return "0"
}

// String is (string) $value of a raw column.
func String(value any) string { return apiwrite.String(value) }

var release = sync.OnceValues(func() (string, error) {
	if version := os.Getenv("COOLIFY_VERSION"); version != "" && version != "0" {
		return version, nil
	}
	var file struct{ Stable struct{ Coolify string } }
	raw, err := os.ReadFile(filepath.Join(root(), "release.json"))
	if err == nil {
		err = json.Unmarshal(raw, &file)
	}
	if err == nil && file.Stable.Coolify == "" {
		err = errors.New("missing stable.coolify in release.json")
	}
	return file.Stable.Coolify, err
})

func text(rec *apiwrite.Record, field string) *string {
	value := rec.Get(field)
	if value == nil {
		return nil
	}
	out := apiwrite.String(value)
	return &out
}

func flag(rec *apiwrite.Record, field string) bool { return apiwrite.Bool(rec.Raw(field)) }

// flagOr is $model->$field ?? $default.
func flagOr(rec *apiwrite.Record, field string, fallback bool) bool {
	if rec.Raw(field) == nil {
		return fallback
	}
	return flag(rec, field)
}

func array(rec *apiwrite.Record, field string) *php.Array {
	raw := rec.Raw(field)
	if raw == nil {
		return nil
	}
	value, _ := php.DecodeJSON(apiwrite.String(raw)).(*php.Array)
	return value
}

func list(rec *apiwrite.Record, field string) []string {
	values := array(rec, field)
	if values == nil {
		return nil
	}
	out := []string{}
	for _, value := range values.Values() {
		out = append(out, php.String(value))
	}
	return out
}

func number(id int64) int { return int(id) }

// column gives the raw column value of a state field.
func column(value any) any {
	switch v := value.(type) {
	case *string:
		if v == nil {
			return nil
		}
		return *v
	case *php.Array:
		if v == nil {
			return nil
		}
		return php.EncodeJSON(v)
	case []string:
		if v == nil {
			return nil
		}
		return php.EncodeJSON(php.Strings(v...))
	}
	return value
}

// set assigns raw columns in the given order. A JSON column with an equal value
// stays as it is.
func set(rec *apiwrite.Record, columns ...any) {
	for i := 0; i < len(columns); i += 2 {
		field, value := columns[i].(string), column(columns[i+1])
		if value == nil && !rec.Has(field) {
			continue
		}
		rec.SetRaw(field, value)
	}
}

func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// serialized is encrypt($value) for a string.
func (s *store) serialized(value *string) any {
	if value == nil {
		return nil
	}
	return s.unit.Crypt.EncryptString("s:" + strconv.Itoa(len(*value)) + `:"` + *value + `";`)
}

func (s *store) encrypted(value *string) any {
	if value == nil {
		return nil
	}
	return s.unit.Crypt.EncryptString(*value)
}

func isInside(path, directory string) bool {
	return path == directory || strings.HasPrefix(path, directory+"/")
}
