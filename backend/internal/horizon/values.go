package horizon

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpserialize"
)

// plain gives a stored value the form that App\Queue\GoHandoff documents: a model is a reference, an enum its value, a
// time a text in UTC, and any other object the map of its properties.
func plain(v *phpserialize.Value) (any, error) {
	switch v.Kind() {
	case phpserialize.Array:
		return entries(v.Items())
	case phpserialize.Enum:
		return enumValue(v.Class()), nil
	case phpserialize.Object:
		return object(v)
	}
	raw, err := json.Marshal(v)
	return json.RawMessage(raw), err
}

func entries(items []phpserialize.Item) (any, error) {
	list, object := make([]any, 0, len(items)), apiwrite.M()
	for i, item := range items {
		value, err := plain(item.Value)
		if err != nil {
			return nil, err
		}
		if at, isInt := item.Key.Index(); list != nil && isInt && at == int64(i) {
			list = append(list, value)
		} else {
			list = nil
		}
		object.Set(item.Key.String(), value)
	}
	if list != nil {
		return list, nil
	}
	return object, nil
}

func object(v *phpserialize.Value) (any, error) {
	class := v.Class()
	switch {
	case class == `Illuminate\Contracts\Database\ModelIdentifier`:
		return reference(v)
	case strings.HasPrefix(class, `Carbon\`) || class == `Illuminate\Support\Carbon` || strings.HasPrefix(class, "DateTime"):
		return moment(v)
	case strings.HasSuffix(class, `\Collection`):
		return plain(v.Property("items"))
	case strings.HasPrefix(class, `Stripe\`):
		// The client keeps the fields of an object below this property.
		fields := v.Property("_values")
		if len(fields.Items()) == 0 {
			return apiwrite.M(), nil
		}
		return plain(fields)
	case strings.HasPrefix(class, `App\Models\`):
		return stored(v)
	case strings.HasPrefix(class, `App\Notifications\Dto\`):
		return entries(v.Properties())
	}
	return nil, fmt.Errorf("an argument has the class %s", class)
}

// stored is a model inside of a plain collection, which PHP stores with its columns. A column is never an array, so an array is
// something that the job added to the model.
func stored(v *phpserialize.Value) (any, error) {
	columns := v.Property("attributes")
	id, ok := columns.Get("id").Integer()
	if !ok {
		return nil, errors.New("an argument is a record without a numeric ID")
	}
	ref := apiwrite.M("model", handoff.ShortName(v.Class()), "id", id)
	for _, item := range columns.Items() {
		if item.Value.Kind() == phpserialize.Array {
			value, err := plain(item.Value)
			if err != nil {
				return nil, err
			}
			ref.Set(item.Key.String(), value)
		}
	}
	return ref, nil
}

// reference is a ModelIdentifier. One with a list of IDs is a collection.
func reference(v *phpserialize.Value) (any, error) {
	class, _ := v.Property("class").Str()
	name := handoff.ShortName(class)
	id := v.Property("id")
	one := func(id *phpserialize.Value) (handoff.ModelRef, error) {
		n, ok := id.Integer()
		if !ok || name == "" {
			return handoff.ModelRef{}, errors.New("an argument is a record without a numeric ID")
		}
		return handoff.Model(name, n), nil
	}
	if id.Kind() != phpserialize.Array {
		if id.Kind() == phpserialize.Null && name == "" {
			return nil, nil
		}
		return one(id)
	}
	list := []any{}
	for _, item := range id.Items() {
		ref, err := one(item.Value)
		if err != nil {
			return nil, err
		}
		list = append(list, ref)
	}
	return list, nil
}

// moment reads the state of a DateTime: a local time and its zone.
func moment(v *phpserialize.Value) (any, error) {
	date, _ := v.Property("date").Str()
	zone, _ := v.Property("timezone").Str()
	location, err := time.LoadLocation(zone)
	if strings.HasPrefix(zone, "+") || strings.HasPrefix(zone, "-") {
		offset, offsetErr := time.Parse("-07:00", zone)
		location, err = offset.Location(), offsetErr
	}
	if err != nil {
		return nil, fmt.Errorf("a time has the unknown zone %q", zone)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04:05.999999", date, location)
	if err != nil {
		return nil, errors.New("an argument is not a valid time")
	}
	return at.UTC().Format(time.DateTime), nil
}

// enumValue is the value of an enum case. The enums of queued arguments name their cases after the values, as in
// FINISHED = 'finished' and BeforeUpdate = 'before_update'.
func enumValue(name string) string {
	name = name[strings.LastIndexByte(name, ':')+1:]
	if name == strings.ToUpper(name) {
		return strings.ToLower(name)
	}
	var out strings.Builder
	for i, char := range name {
		if unicode.IsUpper(char) && i > 0 {
			out.WriteByte('_')
		}
		out.WriteRune(unicode.ToLower(char))
	}
	return out.String()
}
