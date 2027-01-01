package websession

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"app/internal/memorybudget"
	"app/internal/phpvalue"
)

// Input is $request->input() after TrimStrings and ConvertEmptyStringsToNull.
type Input map[string]any

const (
	maxBody = 8 << 20
	// The limits of PHP: json_decode(), max_input_vars and max_file_uploads. PHP reads JSON that is nested deeper as no input,
	// and ignores the other variables and files.
	maxDepth     = 511
	maxVariables = 1000
	maxFiles     = 20
	// maxValues limits the memory of a decoded JSON body, which Go reads before it knows the user.
	maxValues = 250_000
)

// ErrTooLarge and ErrBody describe a body that Go does not read.
var (
	ErrTooLarge = errors.New("request body is too large")
	ErrBody     = errors.New("request body cannot be read")
	// ErrBusy means that other large requests use the memory.
	ErrBusy = errors.New("too many large requests")
)

// The middleware keeps the spaces of passwords, and the last line end of a Dockerfile and a Compose file.
var untrimmed = map[string]bool{"current_password": true, "password": true, "password_confirmation": true, "value": true,
	"dockerfile": true, "dockerComposeRaw": true}

// File is an uploaded file in a temporary file. The handler can move it away.
type File struct {
	Path string
	Size int64
	// Name is the last part of the file name that the browser sent. Never use it as a path.
	Name string
}

// Reserve takes the memory that ReadInput needs for the body. It counts the values of a JSON body before the decoding.
func Reserve(r *http.Request, memory *memorybudget.Reservation) error {
	size := r.ContentLength
	if size < 0 || size > maxBody {
		size = maxBody
	}
	// The body, its copies and its texts.
	if !memory.Add(4 * size) {
		return ErrBusy
	}
	if r.Body == nil || !strings.Contains(r.Header.Get("Content-Type"), "json") {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return ErrBody
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if !memory.AddValues(min(phpvalue.JSONSize(raw), maxValues)) {
		return ErrBusy
	}
	return nil
}

// ReadInput merges the query with a JSON, URL-encoded or multipart body. The body wins. It refuses a file.
func ReadInput(r *http.Request) (Input, error) {
	input, _, err := readInput(r, false, "")
	return input, err
}

// ReadUpload is ReadInput for a request with files. The caller limits the size of the body, and removes the files.
// They are in new temporary files in the directory, or in the default directory for "".
func ReadUpload(r *http.Request, directory string) (Input, map[string]File, error) {
	return readInput(r, true, directory)
}

func readInput(r *http.Request, upload bool, directory string) (Input, map[string]File, error) {
	input, body := Input{}, Input{}
	var files map[string]File
	collect(input, r.URL.RawQuery)
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		switch {
		case strings.Contains(kind, "/json") || strings.Contains(kind, "+json"):
			raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
			if err != nil {
				return nil, nil, ErrBody
			}
			if len(raw) > maxBody {
				return nil, nil, ErrTooLarge
			}
			// A handler can read the body as it was sent: $request->getContent().
			r.Body = io.NopCloser(strings.NewReader(string(raw)))
			if phpvalue.JSONSize(raw) > maxValues {
				return nil, nil, ErrTooLarge
			}
			decoder := json.NewDecoder(strings.NewReader(string(raw)))
			decoder.UseNumber()
			var value map[string]any
			// PHP reads an invalid body as no input.
			if !tooDeep(raw) && decoder.Decode(&value) == nil && !decoder.More() {
				body = value
			}
		case kind == "application/x-www-form-urlencoded":
			raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
			if err != nil {
				return nil, nil, ErrBody
			}
			if len(raw) > maxBody {
				return nil, nil, ErrTooLarge
			}
			collect(body, string(raw))
		case kind == "multipart/form-data":
			if !upload {
				r.Body = http.MaxBytesReader(nil, r.Body, maxBody)
			}
			var err error
			if files, err = readParts(r, body, upload, directory); err != nil {
				RemoveFiles(files)
				return nil, nil, err
			}
		}
	}
	for key, value := range body {
		input[key] = value
	}
	for key, value := range input {
		input[key] = clean(name{}.child(key), value)
	}
	return input, files, nil
}

// RemoveFiles deletes the temporary files that a handler did not move away.
func RemoveFiles(files map[string]File) {
	for _, file := range files {
		_ = os.Remove(file.Path)
	}
}

func readParts(r *http.Request, body Input, upload bool, directory string) (files map[string]File, err error) {
	files = map[string]File{}
	parts, err := r.MultipartReader()
	if err != nil {
		return files, ErrBody
	}
	text, variables, uploads := 0, 0, 0
	for {
		part, err := parts.NextPart()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return files, bodyError(err)
		}
		_, attributes, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		name, isFile := attributes["filename"]
		if !isFile {
			value, err := io.ReadAll(io.LimitReader(part, int64(maxBody-text)+1))
			if err != nil {
				return files, bodyError(err)
			}
			if text += len(value); text > maxBody {
				return files, ErrTooLarge
			}
			variables++
			if key := part.FormName(); key != "" && variables <= maxVariables {
				place(body, key, string(value))
			}
			continue
		}
		if name == "" {
			// A file input without a choice.
			continue
		}
		key := part.FormName()
		if !upload || key == "" || strings.Contains(key, "[") {
			return files, ErrBody
		}
		if uploads++; uploads > maxFiles {
			continue
		}
		if old, ok := files[key]; ok {
			_ = os.Remove(old.Path)
		}
		target, err := os.CreateTemp(directory, "upload-*")
		if err != nil {
			return files, err
		}
		file := File{Path: target.Name(), Name: name[strings.LastIndexAny(name, `/\`)+1:]}
		files[key] = file
		file.Size, err = io.Copy(target, part)
		if err = errors.Join(err, target.Close()); err != nil {
			return files, bodyError(err)
		}
		files[key] = file
	}
}

// bodyError keeps a full disk apart from a body that the client broke.
func bodyError(err error) error {
	if errors.As(err, new(*http.MaxBytesError)) {
		return ErrTooLarge
	}
	if errors.As(err, new(*os.PathError)) {
		return err
	}
	return ErrBody
}

// ParseQuery is parse_str().
func ParseQuery(raw string) map[string]any {
	out := Input{}
	collect(out, raw)
	return out
}

func collect(into Input, encoded string) {
	variables := 0
	for pair := range strings.SplitSeq(encoded, "&") {
		if pair == "" {
			continue
		}
		if variables++; variables > maxVariables {
			return
		}
		key, value, _ := strings.Cut(pair, "=")
		key, keyErr := url.QueryUnescape(key)
		value, valueErr := url.QueryUnescape(value)
		if key != "" && keyErr == nil && valueErr == nil {
			place(into, key, value)
		}
	}
}

// place adds a[b][]=value as PHP does. The nesting depth is limited, as max_input_nesting_level does.
func place(into map[string]any, key, value string) {
	name, rest, nested := strings.Cut(key, "[")
	if !nested || !strings.HasSuffix(rest, "]") || strings.Count(rest, "[") > 16 {
		into[key] = value
		return
	}
	parts := strings.Split(strings.TrimSuffix(rest, "]"), "][")
	target := into
	for i, part := range parts {
		child, ok := target[name].(map[string]any)
		if !ok {
			if list, isList := target[name].([]any); isList && part == "" && i == len(parts)-1 {
				target[name] = append(list, value)
				return
			}
			if part == "" && i == len(parts)-1 {
				target[name] = []any{value}
				return
			}
			child = map[string]any{}
			target[name] = child
		}
		target, name = child, part
	}
	target[name] = value
}

// tooDeep tells whether arrays and objects are nested deeper than json_decode() allows.
func tooDeep(raw []byte) bool {
	depth, quoted := 0, false
	for i := 0; i < len(raw); i++ {
		switch letter := raw[i]; {
		case quoted && letter == '\\':
			i++
		case letter == '"':
			quoted = !quoted
		case quoted:
		case letter == '[' || letter == '{':
			if depth++; depth > maxDepth {
				return true
			}
		case letter == ']' || letter == '}':
			depth--
		}
	}
	return false
}

// name is the path of a value in the input, such as data.0.value. It has only what the exceptions of TrimStrings need, because
// the whole path of each value can be much longer than the body.
type name struct {
	parts int
	data  bool   // The first part is data.
	last  string // The last part.
}

func (n name) child(key string) name {
	if n.parts == 0 {
		first, _, _ := strings.Cut(key, ".")
		n.data = first == "data"
	}
	n.parts += strings.Count(key, ".") + 1
	n.last = key[strings.LastIndexByte(key, '.')+1:]
	return n
}

func (n name) untrimmed() bool {
	return n.parts == 1 && untrimmed[n.last] || n.parts > 2 && n.data && n.last == "value"
}

func clean(at name, value any) any {
	switch v := value.(type) {
	case string:
		if !at.untrimmed() {
			v = phpvalue.StrTrim(v)
		}
		if v == "" {
			return nil
		}
		return v
	case []any:
		for i := range v {
			v[i] = clean(at.child(strconv.Itoa(i)), v[i])
		}
	case map[string]any:
		for key := range v {
			v[key] = clean(at.child(key), v[key])
		}
	}
	return value
}

// String returns a string input, or "".
func (in Input) String(key string) string {
	text, _ := in[key].(string)
	return text
}

// Bool is $request->boolean(): 1, true, on and yes.
func (in Input) Bool(key string) bool {
	switch v := in[key].(type) {
	case bool:
		return v
	case json.Number:
		return v.String() == "1"
	case string:
		switch strings.ToLower(v) {
		case "1", "true", "on", "yes":
			return true
		}
	}
	return false
}
