package loadcompose

import (
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
)

// Detection is RepositoryDetectionResult: what Smart Scan found in a repository.
type Detection struct {
	Dockerfiles, ComposeFiles []string
	Ports                     *apiwrite.Map // The port of each Dockerfile, or nil.
	EnvFiles                  *apiwrite.Map // The variables of each example file.
	ConfigFile                any           // The path of coolify.json, or nil.
}

var (
	safeDirectory  = regexp.MustCompile(`^[a-zA-Z0-9_./-]*$`)
	parentSegment  = regexp.MustCompile(`(^|/)\.\.?(/|$)`)
	mainDockerfile = regexp.MustCompile(`(?i)^dockerfile$`)
	mainCompose    = regexp.MustCompile(`(?i)^docker-compose\.ya?ml$`)
	onlyDigits     = regexp.MustCompile(`^\d+$`)
)

const (
	maxEnvBytes = "65536"

	classifyFiles = `{ split($1, meta, " "); if (meta[1] != "100644" && meta[1] != "100755") next; path = $2; lower = tolower(path); name = lower; sub(/.*\//, "", name); if (name ~ /^dockerfile(\.[a-z0-9_-]+)?$/) kind = "dockerfile"; else if (name ~ /^(docker-)?compose\.ya?ml$/) kind = "compose"; else if (lower ~ /^\.env\.(example|sample|template|dist|local\.example)$/) kind = "env"; else if (lower == "coolify.json") kind = "config"; else next; print kind "\t" meta[3] "\t" path }`
	exposedPort   = `{ sub(/\r$/, "") } toupper($1) == "EXPOSE" { split($2, p, "/"); if (p[1] ~ /^[0-9]+$/ && p[1] + 0 > 0 && p[1] + 0 <= 65535) print p[1] + 0; exit }`
	scanSummary   = `{dockerfiles: map(select(.kind == "dockerfile") | .file), dockerComposeFiles: map(select(.kind == "compose") | .file), envFiles: (map(select(.kind == "env") | {(.file): .content}) | add // {}), dockerfilePorts: (map(select(.kind == "dockerfile") | {(.file): .port}) | add // {}), configFile: (map(select(.kind == "config") | .file) | first // null)}`
)

// Scan is RepositoryDetector::detect(): it clones the repository without the file contents on the server and lists the
// files that tell how to build it. app does not have to be saved.
func Scan(ctx context.Context, d *Deps, server *serverstate.Server, app *apiwrite.Record, baseDirectory string) (Detection, error) {
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return Detection{}, err
	}
	directory := strings.Trim(baseDirectory, "/")
	if parentSegment.MatchString(directory) || !safeDirectory.MatchString(directory) {
		return Detection{}, errors.New("Invalid repository base directory.")
	}
	r, err := newRepository(ctx, d, app, id)
	if err != nil {
		return Detection{}, err
	}
	command := r.scan(directory)
	out, err := d.Remote.Run(ctx, server.Server, []string{"mkdir -m 700 /tmp/" + id, command}, remote.Opts{Timeout: time.Minute})
	if _, cleanErr := d.Remote.Run(context.WithoutCancel(ctx), server.Server, []string{"rm -rf /tmp/" + id}, remote.Opts{IgnoreErrors: true}); err == nil {
		err = cleanErr
	}
	if err != nil {
		return Detection{}, err
	}
	text := phpvalue.Trim(out.Text)
	return readDetection(text[strings.LastIndexByte(text, '\n')+1:]), nil
}

// scan is scanCommands(). The script runs as root in a folder that nobody else can plant.
func (r *repository) scan(directory string) string {
	checkout := "/tmp/" + r.id + "/checkout"
	tree := "HEAD"
	if directory != "" {
		tree += ":" + directory
	}
	readBlob := r.gitCommand() + ` cat-file blob "$object" </dev/null >../blob || exit 1; `
	script := `tab=$(printf "\t"); git -c core.quotePath=false ls-tree -r ` + remote.Quote(tree) + ` | awk -F '\t' ` + remote.Quote(classifyFiles) +
		` | while IFS="$tab" read -r kind object file; do case "$kind" in ` +
		"dockerfile) " + readBlob + "port=$(awk " + remote.Quote(exposedPort) + " ../blob); " +
		`jq -nc --arg file "$file" --argjson port "${port:-null}" '{kind: "dockerfile", file: $file, port: $port}' ;; ` +
		`compose) jq -nc --arg file "$file" '{kind: "compose", file: $file}' ;; ` +
		`config) jq -nc --arg file "$file" '{kind: "config", file: $file}' ;; ` +
		"env) " + readBlob + "head -c " + maxEnvBytes + ` ../blob | jq -Rsc --arg file "$file" '{kind: "env", file: $file, content: .}' ;; ` +
		"esac || exit 1; done >../files && jq -sc " + remote.Quote(scanSummary) + " ../files"
	return "sh -c " + remote.Quote("cd /tmp/"+r.id+" || exit 1; exec 3>&1; "+r.clone(checkout, true, false, false)+" && cd "+checkout+" && exec >&3 3>&- && { "+script+"; }")
}

func none() Detection { return Detection{Ports: apiwrite.M(), EnvFiles: apiwrite.M()} }

// readDetection is parseOutput(). An answer of another form is an empty result.
func readDetection(line string) Detection {
	value, err := apiwrite.Decode([]byte(line))
	data, ok := value.(*apiwrite.Map)
	if err != nil || !ok {
		return none()
	}
	out := none()
	// each reads an array of PHP, which can be a list or an object. ok is false for another value.
	each := func(name string, fn func(key string, value any)) bool {
		switch list := data.Get(name).(type) {
		case nil:
		case []any:
			for i, item := range list {
				fn(apiwrite.String(int64(i)), item)
			}
		case *apiwrite.Map:
			for _, key := range list.Keys() {
				fn(key, list.Get(key))
			}
		default:
			return false
		}
		return true
	}
	files := func(name string, into *[]string) bool {
		return each(name, func(_ string, value any) {
			if file, ok := value.(string); ok {
				*into = append(*into, file)
			}
		})
	}
	valid := files("dockerfiles", &out.Dockerfiles) && files("dockerComposeFiles", &out.ComposeFiles) &&
		each("dockerfilePorts", func(file string, port any) {
			switch number := apiwrite.Int(port); port.(type) {
			case int64, string:
				if onlyDigits.MatchString(apiwrite.String(port)) && number > 0 && number <= 65535 {
					out.Ports.Set(file, number)
					return
				}
			}
			out.Ports.Set(file, nil)
		}) &&
		each("envFiles", func(file string, content any) {
			variables := apiwrite.M()
			switch text := content.(type) {
			case nil:
			case string:
				for _, line := range envvars.ParseLines(text) {
					variables.Set(line.Key, line.Value)
				}
			default:
				return
			}
			out.EnvFiles.Set(file, variables)
		})
	if !valid {
		return none()
	}
	prefer(out.Dockerfiles, mainDockerfile)
	prefer(out.ComposeFiles, mainCompose)
	if file, ok := data.Get("configFile").(string); ok {
		out.ConfigFile = file
	}
	return out
}

// prefer puts the files of the top folders first, and in a folder the file with the usual name.
func prefer(files []string, usual *regexp.Regexp) {
	rank := func(file string) int {
		rank := 2 * strings.Count(file, "/")
		if !usual.MatchString(path.Base(file)) {
			rank++
		}
		return rank
	}
	slices.SortStableFunc(files, func(a, b string) int { return rank(a) - rank(b) })
}
