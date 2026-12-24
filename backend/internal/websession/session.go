// Package websession shares the browser sessions of the PHP application: the encrypted cookies, the database
// store and the PHP-serialized payload.
package websession

import (
	"crypto/rand"
	"math/big"
	"slices"
	"strings"

	"app/internal/phpserialize"
)

const (
	teamKey    = "currentTeam"
	teamClass  = `App\Models\Team`
	bagClass   = `Illuminate\Support\ViewErrorBag`
	errorClass = `Illuminate\Support\MessageBag`
)

// Session is one PHP session. Entries that Go does not know stay as PHP wrote them.
type Session struct {
	id     string
	data   *Value
	exists bool
	// drop holds the ids to delete at the next save, after Regenerate or Invalidate.
	drop []string
}

// Random returns n characters of the alphabet of Str::random.
func Random(n int) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	out, limit := make([]byte, n), big.NewInt(int64(len(alphabet)))
	for i := range out {
		index, err := rand.Int(rand.Reader, limit)
		if err != nil {
			panic(err)
		}
		out[i] = alphabet[index.Int64()]
	}
	return string(out)
}

func validID(id string) bool {
	if len(id) != 40 {
		return false
	}
	for _, c := range []byte(id) {
		if (c < '0' || c > '9') && (c|0x20 < 'a' || c|0x20 > 'z') {
			return false
		}
	}
	return true
}

func newSession(id string) *Session {
	if !validID(id) {
		id = Random(40)
	}
	return &Session{id: id, data: List()}
}

func (s *Session) ID() string    { return s.id }
func (s *Session) Token() string { return s.String("_token") }

func (s *Session) RegenerateToken() { s.Put("_token", Random(40)) }

// Get reads a key as session()->get() does: the exact key, then the path of a dotted key.
func (s *Session) Get(key string) *Value {
	if v := s.data.Get(key); v != nil {
		return v
	}
	v := s.data
	for part := range strings.SplitSeq(key, ".") {
		if v = v.Get(part); v == nil {
			return nil
		}
	}
	return v
}

func (s *Session) String(key string) string {
	text, _ := s.Get(key).Str()
	return text
}

// Int reads an integer. PHP can also store it as a numeric string.
func (s *Session) Int(key string) (int64, bool) { return integer(s.Get(key)) }

func integer(v *Value) (int64, bool) {
	if n, ok := v.Integer(); ok {
		return n, true
	}
	if text, ok := v.Str(); ok {
		return phpserialize.Name(text).Index()
	}
	return 0, false
}

func (s *Session) Has(key string) bool { return s.Get(key).Kind() != phpserialize.Null }

// Put stores scalars, slices and maps. A dotted key makes nested arrays, as Arr::set does.
func (s *Session) Put(key string, value any) {
	parts := strings.Split(key, ".")
	array := s.data
	for _, part := range parts[:len(parts)-1] {
		next := array.Get(part)
		if next.Kind() != phpserialize.Array {
			next = List()
			array.Set(part, next)
		}
		array = next
	}
	array.Set(parts[len(parts)-1], phpserialize.From(value))
}

func (s *Session) Forget(keys ...string) {
	for _, key := range keys {
		if s.data.Get(key) != nil {
			s.data.Delete(key)
			continue
		}
		parts := strings.Split(key, ".")
		array := s.data
		for _, part := range parts[:len(parts)-1] {
			array = array.Get(part)
		}
		array.Delete(parts[len(parts)-1])
	}
}

func (s *Session) Pull(key string) *Value {
	v := s.Get(key)
	s.Forget(key)
	return v
}

// Flash keeps a value for the next request only.
func (s *Session) Flash(key string, value any) {
	s.Put(key, value)
	s.push("_flash.new", key)
	s.dropFlash("_flash.old", key)
}

func (s *Session) push(list, key string) {
	if s.Get(list).Kind() != phpserialize.Array {
		s.Put(list, List())
	}
	s.Get(list).Append(phpserialize.Text(key))
}

func (s *Session) dropFlash(list, key string) {
	kept := List()
	for _, item := range s.Get(list).Items() {
		if text, _ := item.Value.Str(); text != key {
			kept.Append(item.Value)
		}
	}
	s.Put(list, kept)
}

// Reflash keeps all flashed values for one more request.
func (s *Session) Reflash() {
	var keys []string
	for _, item := range slices.Concat(s.Get("_flash.new").Items(), s.Get("_flash.old").Items()) {
		if key, ok := item.Value.Str(); ok && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	s.Put("_flash.new", List())
	for _, key := range keys {
		s.push("_flash.new", key)
	}
	s.Put("_flash.old", List())
}

func (s *Session) age() {
	for _, item := range s.Get("_flash.old").Items() {
		if key, ok := item.Value.Str(); ok {
			s.Forget(key)
		}
	}
	flashed := s.Get("_flash.new")
	if flashed.Kind() != phpserialize.Array {
		flashed = List()
	}
	s.Put("_flash.old", flashed)
	s.Put("_flash.new", List())
}

// FieldError is one validation message.
type FieldError struct{ Field, Message string }

// FlashErrors stores the validation errors of a named bag ("" is the default bag). PHP pages call methods on this
// value, so it has the shape of a ViewErrorBag. The class names are constants and only the strings vary.
func (s *Session) FlashErrors(bag string, errors ...FieldError) {
	if bag == "" {
		bag = "default"
	}
	messages := List()
	for _, e := range errors {
		if messages.Get(e.Field) == nil {
			messages.Set(e.Field, List())
		}
		messages.Get(e.Field).Append(phpserialize.Text(e.Message))
	}
	bags := List()
	bags.Set(bag, phpserialize.Inert(errorClass).WithProtected("messages", messages).WithProtected("format", phpserialize.Text(":message")))
	s.Flash("errors", phpserialize.Inert(bagClass).WithProtected("bags", bags))
}

// Errors returns the first message of each field, by bag, in order.
func (s *Session) Errors() map[string][]FieldError {
	out := map[string][]FieldError{}
	for _, bag := range s.Get("errors").Protected(bagClass, "bags").Items() {
		var fields []FieldError
		for _, field := range bag.Value.Protected(errorClass, "messages").Items() {
			for _, message := range field.Value.Items() {
				if text, ok := message.Value.Str(); ok {
					fields = append(fields, FieldError{field.Key.String(), text})
					break
				}
			}
		}
		if len(fields) > 0 {
			out[bag.Key.String()] = fields
		}
	}
	return out
}

// FlashInput keeps the submitted form for old().
func (s *Session) FlashInput(input map[string]any) { s.Flash("_old_input", input) }

// TeamID returns the id of the current team. PHP stores the Eloquent model, Go stores ["id" => id].
func (s *Session) TeamID() (int64, bool) { return teamID(s.Get(teamKey)) }

func teamID(team *Value) (int64, bool) {
	if team.Kind() == phpserialize.Object {
		team = team.Protected(teamClass, "attributes")
	}
	return integer(team.Get("id"))
}

// SetTeamID changes the current team. PHP replaces the array with the model of this id on its next request.
func (s *Session) SetTeamID(id int64) {
	if current, ok := s.TeamID(); ok && current == id {
		return
	}
	s.Put(teamKey, map[string]any{"id": id})
}

// Regenerate changes the session id and the CSRF token, and deletes the old row. Call it at each change of
// privileges, or an attacker who planted the old id keeps the session.
func (s *Session) Regenerate() {
	s.drop = append(s.drop, s.id)
	s.id, s.exists = Random(40), false
	s.RegenerateToken()
}

// Invalidate removes all data and regenerates the session.
func (s *Session) Invalidate() {
	s.data = List()
	s.Regenerate()
}
