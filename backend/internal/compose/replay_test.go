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
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// record is one parser call of PHP, written by
// scripts/laravel-go-compose-support/trace.php.
type record struct {
	Kind    string
	Test    string
	Version string // compose_parsing_version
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
	FilesRead     []string // names of the parts, "" for the application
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
	return r.ids[phpvalue.ASCIILower(hostOf(name))]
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
	var counts sync.Mutex
	t.Run("files", func(t *testing.T) {
		for _, name := range files {
			t.Run(filepath.Base(name), func(t *testing.T) {
				t.Parallel()
				readRecords(t, name, func(r record) {
					var differences []string
					if r.Skipped == "" {
						differences = replay(t, r)
					}
					counts.Lock()
					defer counts.Unlock()
					if r.Skipped != "" {
						skipped++
						return
					}
					calls[r.Kind+" "+r.Version]++
					cases[r.Test+r.Version] = true
					for _, line := range differences {
						different[r.Test+r.Version] = true
						t.Errorf("%s | version %s %s %d | %s", r.Test, r.Version, r.Kind, r.Options.PullRequest, line)
					}
				})
			})
		}
	})
	kinds := slices.Sorted(maps.Keys(calls))
	var list []string
	for _, kind := range kinds {
		list = append(list, fmt.Sprintf("%d %s", calls[kind], kind))
	}
	fmt.Printf("Replayed calls: %s. Skipped: %d without saved rows. Equal cases: %d of %d.\n", strings.Join(list, ", "), skipped, len(cases)-len(different), len(cases))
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
	var warnings, filesRead []string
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
		before.Generator = valuesOf(&after.Resource, after.Parts, nil, nil)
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
		filesRead = partsRead(&before.Resource)
		before.Parts = before.allParts()
		got, want = before, after
	} else {
		before, after := new(Application), new(Application)
		decodeStrict(t, r.Before, before)
		decodeStrict(t, r.After, after)
		before.Generator = valuesOf(&after.Resource, nil, after.Previews, r.Result)
		if r.Kind == "application" {
			r.Options.ApplicationParse.PullRequest = r.Options.PullRequest
			document, err = ParseApplication(before, r.Options.ApplicationParse)
		} else {
			err = GeneratePreviewDomains(before, before.preview(0, r.Options.PullRequest), r.Options.PreviewDomains)
		}
		if r.Kind == "preview" && before.IsLegacy() {
			before.Compose = after.Compose // The record of the parse has it. Its random domains are not the saved ones.
		}
		warnings, before.Warnings = before.Warnings, nil
		filesRead = partsRead(&before.Resource)
		for _, database := range before.Databases {
			database.DisableBackups = false
		}
		got, want = before, after
	}
	// PHP adds its own file and line to a TypeError.
	r.Error, _, _ = strings.Cut(r.Error, ", called in ")
	if class, _, _ := strings.Cut(r.Error, ":"); class == "UniqueConstraintViolationException" {
		r.Error = "" // The message comes from the database driver.
		if failure := errorText(err); !strings.HasPrefix(failure, class) {
			differences = append(differences, fmt.Sprintf("error: Go %q, PHP %q", failure, class))
		}
	} else if failure := errorText(err); failure != r.Error {
		differences = append(differences, fmt.Sprintf("error: Go %q, PHP %q", failure, r.Error))
	}
	if !slices.Equal(warnings, r.Warnings) {
		differences = append(differences, fmt.Sprintf("warnings: Go %q, PHP %q", warnings, r.Warnings))
	}
	if r.Kind != "preview" && !slices.Equal(filesRead, r.FilesRead) { // PHP counts the parse in the preview call separately.
		differences = append(differences, fmt.Sprintf("files read: Go %q, PHP %q", filesRead, r.FilesRead))
	}
	if err == nil && r.Error == "" && (r.Kind == "service" || r.Kind == "application") {
		var result any
		if document != nil {
			result = document
		}
		differences = append(differences, compareValues("result", result, php.DecodeJSON(string(r.Result)))...)
	}
	return append(differences, compareValues("", plain(t, got), plain(t, want))...)
}

func partsRead(r *Resource) (names []string) {
	for _, change := range r.Changes {
		if part, ok := change.Row.(*Part); ok && change.Kind == FilesRead {
			names = append(names, part.Name)
		} else if change.Kind == FilesRead {
			names = append(names, "")
		}
	}
	return names
}

// generatedHost finds the {{random}} part of a preview domain, also the one of a domain without a host.
var generatedHost = regexp.MustCompile("`(?:://)?([a-z0-9]{24})\\.([^`]*)`")

var routerLabel = regexp.MustCompile(`^traefik\.http\.routers\.https?-(\d+)-([a-z0-9]+)\.rule=`)

func valuesOf(r *Resource, parts []*Part, previews []*Preview, result json.RawMessage) recordedValues {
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
		for domain := range strings.SplitSeq(phpvalue.OrEmpty(preview.FQDN), ",") {
			if id, host, ok := strings.Cut(hostOf(domain), "."); ok {
				values.ids[phpvalue.ASCIILower(host)] = id
			}
		}
	}
	var compose any
	if r.IsLegacy() && r.Compose != nil {
		compose, _ = ParseDocument(*r.Compose)
	}
	document := php.DecodeJSON(string(result))
	if document != nil {
		compose = document
	}
	services := collect(get(compose, "services"))
	for _, service := range services.Keys() {
		for _, label := range collect(get(services.Get(service), "labels")).Values() {
			if router := routerLabel.FindStringSubmatch(php.String(label)); router != nil {
				values.ids["router:"+pullRequestSuffix.ReplaceAllString(php.String(service), "")+":"+router[1]] = router[2]
			}
			for _, generated := range generatedHost.FindAllStringSubmatch(php.String(label), -1) {
				if host := phpvalue.ASCIILower(generated[2]); values.ids[host] == "" || document != nil {
					values.ids[host] = generated[1]
				}
			}
		}
	}
	return values
}

var pullRequestSuffix = regexp.MustCompile(`-pr-\d+$`)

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
