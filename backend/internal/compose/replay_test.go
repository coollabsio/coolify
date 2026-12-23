package compose

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"app/internal/compose/php"
)

// record is one parser call of PHP, written by
// scripts/laravel-go-compose-support/trace.php.
type record struct {
	Kind    string
	Test    string
	Options struct {
		ApplicationParse
		PullRequest int
		Part        string
		IsDatabase  bool
		Domains     string
		Source      string
		PreviewDomains
	}
	Before, After json.RawMessage
	Result        json.RawMessage
	Error         string
	Skipped       string
	Warnings      []string
}

// recordedValues returns the random values that PHP generated in the call.
type recordedValues struct {
	secrets map[string]string
	ids     map[string]string
}

func (r recordedValues) Secret(variable, _ string) string { return r.secrets[variable] }

// PublicID gets the name of a part, or the domain that a preview domain is made from.
func (r recordedValues) PublicID(name string) string {
	if id, ok := r.ids[name]; ok {
		return id
	}
	return r.ids[hostOf(name)]
}

func hostOf(domain string) string {
	url, _, _ := readableURL(domain)
	if url == nil {
		return ""
	}
	return url.Host
}

// TestReplay repeats each recorded PHP call in Go and compares every column.
func TestReplay(t *testing.T) {
	directory := os.Getenv("COOLIFY_COMPOSE_TRACE")
	if directory == "" {
		t.Skip("COOLIFY_COMPOSE_TRACE is not set; run scripts/compare-laravel-go-compose")
	}
	files, err := filepath.Glob(filepath.Join(directory, "*.jsonl.gz"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no records in %s: %v", directory, err)
	}
	calls := map[string]int{}
	different := map[string]bool{}
	cases := map[string]bool{}
	skipped := 0
	for _, name := range files {
		readRecords(t, name, func(r record) {
			if r.Skipped != "" {
				skipped++
				return
			}
			calls[r.Kind]++
			cases[r.Test] = true
			for _, line := range replay(t, r) {
				different[r.Test] = true
				t.Errorf("%s | %s %d | %s", r.Test, r.Kind, r.Options.PullRequest, line)
			}
		})
	}
	kinds := slices.Sorted(maps.Keys(calls))
	var counts []string
	for _, kind := range kinds {
		counts = append(counts, fmt.Sprintf("%d %s", calls[kind], kind))
	}
	fmt.Printf("Replayed calls: %s. Skipped: %d without saved rows. Equal cases: %d of %d.\n", strings.Join(counts, ", "), skipped, len(cases)-len(different), len(cases))
}

func readRecords(t *testing.T, name string, visit func(record)) {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(unzipped)
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		var r record
		decodeStrict(t, line, &r)
		visit(r)
	}
}

func decodeStrict(t *testing.T, data []byte, target any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		t.Fatalf("%T: %v", target, err)
	}
}

func replay(t *testing.T, r record) (differences []string) {
	defer func() {
		if failure := recover(); failure != nil {
			differences = append(differences, fmt.Sprintf("panic: %v", failure))
		}
	}()
	var document *php.Array
	var err error
	var got, want any
	var warnings []string
	if r.Kind == "validate" {
		if failure := errorText(Validate(r.Options.Source)); failure != r.Error {
			return []string{fmt.Sprintf("Go %q, PHP %q for %q", failure, r.Error, r.Options.Source)}
		}
		return nil
	}
	if r.Kind != "application" && r.Kind != "preview" {
		before, after := new(Service), new(Service)
		decodeStrict(t, r.Before, before)
		decodeStrict(t, r.After, after)
		before.Generator = valuesOf(&after.Resource, after.Parts, nil)
		part := before.part(r.Options.Part, r.Options.IsDatabase)
		switch r.Kind {
		case "service":
			document, err = ParseService(before)
		case "domains":
			err = SetDomain(before, part, &r.Options.Domains)
		default:
			err = UpdateCompose(before, part)
		}
		warnings, before.Warnings, before.MovedDomains = before.Warnings, nil, nil
		before.Parts = before.allParts()
		got, want = before, after
	} else {
		before, after := new(Application), new(Application)
		decodeStrict(t, r.Before, before)
		decodeStrict(t, r.After, after)
		before.Generator = valuesOf(&after.Resource, nil, after.Previews)
		if r.Kind == "application" {
			r.Options.ApplicationParse.PullRequest = r.Options.PullRequest
			document, err = ParseApplication(before, r.Options.ApplicationParse)
		} else {
			err = GeneratePreviewDomains(before, before.preview(0, r.Options.PullRequest), r.Options.PreviewDomains)
		}
		warnings, before.Warnings = before.Warnings, nil
		for _, database := range before.Databases {
			database.DisableBackups = false
		}
		got, want = before, after
	}
	// PHP adds its own file and line to a TypeError.
	r.Error, _, _ = strings.Cut(r.Error, ", called in ")
	if failure := errorText(err); failure != r.Error {
		differences = append(differences, fmt.Sprintf("error: Go %q, PHP %q", failure, r.Error))
	}
	if !slices.Equal(warnings, r.Warnings) {
		differences = append(differences, fmt.Sprintf("warnings: Go %q, PHP %q", warnings, r.Warnings))
	}
	if r.Error == "" && (r.Kind == "service" || r.Kind == "application") {
		differences = append(differences, compareValues("result", document, php.DecodeJSON(string(r.Result)))...)
	}
	return append(differences, compareValues("", plain(t, got), plain(t, want))...)
}

func valuesOf(r *Resource, parts []*Part, previews []*Preview) recordedValues {
	values := recordedValues{map[string]string{}, map[string]string{}}
	for _, variable := range r.Variables {
		if variable.Value != nil {
			values.secrets[variable.Key] = *variable.Value
		}
	}
	for _, part := range parts {
		values.ids[part.Name] = part.UUID
	}
	for _, preview := range previews {
		for domain := range strings.SplitSeq(textOf(preview.FQDN), ",") {
			if id, host, ok := strings.Cut(hostOf(domain), "."); ok {
				values.ids[host] = id
			}
		}
	}
	return values
}

func errorText(err error) string {
	var failure *Error
	if errors.As(err, &failure) {
		return failure.Class + ": " + failure.Message
	}
	return ""
}

func plain(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return php.DecodeJSON(string(data))
}

var rowLists = []string{"Variables", "Volumes", "Files", "Parts", "Previews", "Databases"}

// compareValues returns one line per difference. New rows have no ID in Go.
func compareValues(path string, got, want any) []string {
	a, isArray := got.(*php.Array)
	b, wantsArray := want.(*php.Array)
	if isArray && wantsArray && a != nil && b != nil {
		var lines []string
		if !slices.Equal(a.Keys(), b.Keys()) {
			lines = append(lines, fmt.Sprintf("%s keys: Go %v, PHP %v", path, a.Keys(), b.Keys()))
		}
		for _, key := range b.Keys() {
			if a.Has(key) && !(key == "ID" && fmt.Sprint(a.Get(key)) == "0") {
				lines = append(lines, compareValues(fmt.Sprintf("%s.%v", path, key), a.Get(key), b.Get(key))...)
			}
		}
		return lines
	}
	if a == nil && slices.Contains(rowLists, path[strings.LastIndex(path, ".")+1:]) && b.Len() == 0 {
		return nil
	}
	if x, y := php.EncodeJSON(got), php.EncodeJSON(want); x != y || php.IsInt(got) != php.IsInt(want) {
		if s, ok := got.(string); ok && strings.Contains(s, "\n") {
			if w, ok := want.(string); ok {
				return []string{path + " " + firstLineDifference(s, w)}
			}
		}
		return []string{fmt.Sprintf("%s: Go %s, PHP %s", path, x, y)}
	}
	return nil
}

func firstLineDifference(got, want string) string {
	a, b := strings.Split(got, "\n"), strings.Split(want, "\n")
	i := sort.Search(min(len(a), len(b)), func(i int) bool { return !slices.Equal(a[:i+1], b[:i+1]) })
	line := func(lines []string) string {
		if i < len(lines) {
			return lines[i]
		}
		return "<end>"
	}
	return fmt.Sprintf("line %d: Go %q, PHP %q", i+1, line(a), line(b))
}
