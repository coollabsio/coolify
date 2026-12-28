package apiwrite

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"app/internal/cryptreader"
	"go.laravel.com/crypt"
)

// Model is the Eloquent metadata of one class in app/Models. models.json is
// generated from PHP (scripts/test-laravel-go-writes --update-metadata), and the
// harness fails when it is out of date.
type Model struct {
	Type               string // Snake case class name, the resource type in audit events.
	Class              string
	Table              string
	Timestamps         bool `json:"timestamps"`
	CreatedAt          bool `json:"created_at"`
	SoftDeletes        bool `json:"soft_deletes"`
	PublicID           bool `json:"public_id"`
	Audited            bool
	SkipCreatedChanges bool     `json:"skip_created_changes"`
	AuditExclude       []string `json:"audit_exclude"`
	Hidden             []string
	Casts              map[string]string
	Defaults           json.RawMessage
	ClearsSearchCache  bool `json:"clears_search_cache"`
	SafeStrings        bool `json:"safe_strings"`
	Mutators           []string
	Accessors          []string
	Hooks              map[string][]string
}

//go:embed models.json
var modelsJSON []byte

var models = sync.OnceValue(func() map[string]*Model {
	out, err := parseModels(modelsJSON)
	if err != nil {
		panic(err)
	}
	return out
})

// ModelOf returns the model by its snake case class name, for example "team" or
// "standalone_postgresql".
func ModelOf(kind string) *Model {
	m := models()[kind]
	if m == nil {
		panic("unknown model " + kind)
	}
	return m
}

func modelByClass(class string) *Model {
	for _, m := range models() {
		if m.Class == class {
			return m
		}
	}
	return nil
}

type (
	// Mutator ports set<Field>Attribute(). It returns the raw column value.
	Mutator func(u *Unit, rec *Record, value any) (any, error)
	// Accessor ports get<Field>Attribute() for an audited column.
	Accessor func(u *Unit, rec *Record, value any) (any, error)
	// Hook ports the closures that a model registers for one event. Return an
	// error to stop the write.
	Hook func(u *Unit, rec *Record) error
)

var (
	mutators  = map[string]Mutator{}
	accessors = map[string]Accessor{}
	hooks     = map[string]Hook{}
)

func register[T any](registry map[string]T, key string, value T) {
	if _, ok := registry[key]; ok {
		panic("registered twice: " + key)
	}
	registry[key] = value
}

// RegisterMutator, RegisterAccessor and RegisterHook port model code. Call them
// from init() in hooks_<type>.go in this package, so each port exists once.
// A write that needs an unported one fails instead of skipping it.
func RegisterMutator(kind, field string, fn Mutator)   { register(mutators, kind+"."+field, fn) }
func RegisterAccessor(kind, field string, fn Accessor) { register(accessors, kind+"."+field, fn) }

// RegisterHook takes creating, created, updating, updated, saving, saved,
// deleting, deleted, retrieved or forceDeleting. created, updated and deleted run after the audit event.
func RegisterHook(kind, event string, fn Hook) { register(hooks, kind+"."+event, fn) }

func (u *Unit) fire(rec *Record, event string) error {
	key := rec.Model.Type + "." + event
	if fn := hooks[key]; fn != nil {
		return fn(u, rec)
	}
	if files := rec.Model.Hooks[event]; len(files) > 0 {
		return fmt.Errorf("model hook %s in %s is not ported: use RegisterHook", key, strings.Join(files, ", "))
	}
	return nil
}

const timeFormat = "2006-01-02 15:04:05"

func (m *Model) isDate(field string) bool {
	cast := m.Casts[field]
	return cast == "datetime" || cast == "date" || cast == "immutable_datetime" || strings.HasPrefix(cast, "datetime:") ||
		m.CreatedAt && (field == "created_at" || field == "updated_at") || m.SoftDeletes && field == "deleted_at"
}

func isJSONCast(cast string) bool {
	return slices.Contains([]string{"array", "json", "json:unicode", "object", "collection"}, strings.TrimPrefix(cast, "encrypted:"))
}

func isEncrypted(cast string) bool {
	return cast == "encrypted" || strings.HasPrefix(cast, "encrypted:")
}

// read casts a raw column value like getAttribute().
func (m *Model) read(key *crypt.Encrypter, field string, raw any) (any, error) {
	cast := m.Casts[field]
	if raw == nil {
		return nil, nil
	}
	if isEncrypted(cast) {
		text, err := cryptreader.String(key, String(raw))
		if err != nil {
			return nil, err
		}
		if cast == "encrypted" {
			return text, nil
		}
		raw = text
	}
	switch {
	case isJSONCast(cast):
		if value, err := Decode([]byte(String(raw))); err == nil {
			return value, nil
		}
		return nil, nil
	case cast == "bool" || cast == "boolean":
		return Bool(raw), nil
	case cast == "int" || cast == "integer":
		return Int(raw), nil
	case cast == "float" || cast == "double" || cast == "real":
		return Float(raw), nil
	case cast == "string":
		return String(raw), nil
	case m.isDate(field):
		return JSONTime(raw), nil
	}
	return raw, nil
}

// write turns a PHP value into the raw column value like setAttribute().
func (m *Model) write(key *crypt.Encrypter, field string, value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	cast := m.Casts[field]
	switch {
	case m.isDate(field):
		at, err := parseTime(value)
		if err != nil {
			return nil, err
		}
		return at.Format(timeFormat), nil
	case cast == "":
		// The query builder formats a date in a column without a cast.
		if at, ok := value.(time.Time); ok {
			return at.UTC().Format(timeFormat), nil
		}
	case cast == "hashed", strings.Contains(cast, `\`) && !strings.HasPrefix(cast, `App\Enums\`):
		return nil, fmt.Errorf("cast %s of %s.%s is not ported: use RegisterMutator", cast, m.Type, field)
	}
	if isJSONCast(cast) {
		raw, err := Encode(value)
		if err != nil {
			return nil, err
		}
		value = string(raw)
	}
	if isEncrypted(cast) {
		return key.EncryptString(String(value)), nil
	}
	return value, nil
}

func parseTime(value any) (time.Time, error) {
	switch v := value.(type) {
	case time.Time:
		return v.UTC(), nil
	case string:
		for _, layout := range []string{timeFormat, "2006-01-02 15:04:05.999999", "2006-01-02 15:04:05-07", time.RFC3339, "2006-01-02"} {
			if at, err := time.Parse(layout, v); err == nil {
				return at.UTC(), nil
			}
		}
	}
	return time.Time{}, errors.New("invalid date value")
}

// JSONTime formats a raw timestamp as Carbon does in a JSON response.
func JSONTime(raw any) any {
	at, err := parseTime(raw)
	if raw == nil || err != nil {
		return nil
	}
	return at.Format("2006-01-02T15:04:05.000000Z")
}

// unchanged reports whether a raw value equals the original one. It ports
// HasAttributes::originalIsEquivalent().
func (m *Model) unchanged(key *crypt.Encrypter, field string, value, original any) bool {
	cast := m.Casts[field]
	switch {
	case identical(value, original):
		return true
	case value == nil:
		return false
	case m.isDate(field):
		a, errA := parseTime(value)
		b, errB := parseTime(original)
		return errA == nil && errB == nil && a.Format(timeFormat) == b.Format(timeFormat)
	case isEncrypted(cast) && len(key.Keys()) > 1:
		return false
	case cast != "" && !strings.Contains(cast, `\`):
		if original == nil && !isJSONCast(cast) {
			return false
		}
		a, errA := m.read(key, field, value)
		b, errB := m.read(key, field, original)
		return errA == nil && errB == nil && identical(a, b)
	}
	return isNumeric(value) && isNumeric(original) && String(value) == String(original)
}
