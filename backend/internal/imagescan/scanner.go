// Package imagescan builds the commands that run Syft, Grype and regctl on a server, and reads their output.
package imagescan

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/serverstate"
)

const (
	baseDir      = "/data/coolify/image-scans"
	sbomDir      = baseDir + "/sboms"
	dbVolume     = "coolify-grype-db"
	scannerUser  = "65534:65534"
	caDir        = "/etc/coolify-ca"
	hostSBOM     = "host"
	outputLimit  = 10 << 20
	marker       = "coolify-scan-exit"
	oomMarker    = "coolify-scan-oom"
	tlsMarker    = "coolify-scan-tls"
	payloadStart = "coolify-scan-payload"

	// The limits of ulimit -f, in blocks of 512 bytes.
	outputBlocks = 40960
	sbomBlocks   = 2097152
)

// The pins of image_scan.images in config/constants.php.
var images = map[string]string{
	"syft":   "anchore/syft@sha256:1be4f32a53fdf0e20751603b88a26853044648089a017cc5cad7f5778a9fda03",
	"grype":  "anchore/grype@sha256:4a04a5aa499cf7b31034a7a64adc098d642ab35b76535db878503dfacf8e9a77",
	"regctl": "regclient/regctl@sha256:9e642a78893563b4c1d067b7bd2b633a49159811558028ac96218519eb211a24",
}

// ApplicationDeploymentJob::HOST_CA_BUNDLE_PATHS
const caBundles = "/etc/ssl/certs/ca-certificates.crt /etc/pki/tls/certs/ca-bundle.crt /etc/ssl/ca-bundle.pem " +
	"/etc/pki/tls/cacert.pem /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem /etc/ssl/cert.pem"

var (
	hostDatabases = []string{"/var/lib/dpkg/status", "/var/lib/dpkg/status.d", "/lib/apk/db/installed", "/var/lib/rpm", "/usr/lib/sysimage/rpm", "/var/lib/pacman/local"}
	hostPaths     = append([]string{"/etc/os-release", "/usr/lib/os-release"}, hostDatabases...)
)

// Scanner is one scan run on a server.
type Scanner struct {
	Server *serverstate.Server
	Run    *remote.Runner
	// Cache is shared with PHP, also its locks.
	Cache remote.Cache
	Now   func() time.Time

	id, registry, root  string
	syft, grype, memory int
	cpus                string
}

// Enabled reads is_image_scan_enabled.
func Enabled(ctx context.Context, db remote.Querier, server int64) (enabled bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT coalesce(bool_or(is_image_scan_enabled), false) FROM server_settings WHERE server_id=$1`, server).Scan(&enabled)
	return enabled, err
}

// New reads the scanner settings of a server. The root is the directory of the Coolify installation.
func New(ctx context.Context, db remote.Querier, server *serverstate.Server, root string) (*Scanner, error) {
	s := &Scanner{Server: server, Now: time.Now, id: strings.ToLower(rand.Text())[:24], root: root}
	var syft, grype, memory sql.NullInt64
	var cpus sql.NullFloat64
	err := db.QueryRowContext(ctx, `SELECT image_scan_syft_timeout, image_scan_grype_timeout, image_scan_memory_mb, image_scan_cpus,
 (SELECT coalesce(max(docker_registry_url), '') FROM instance_settings WHERE id=0) FROM server_settings WHERE id=$1`, server.Settings.ID).
		Scan(&syft, &grype, &memory, &cpus, &s.registry)
	if err != nil {
		return nil, err
	}
	seconds := func(value sql.NullInt64) int {
		if !value.Valid {
			return 600
		}
		return int(min(3600, max(300, value.Int64)))
	}
	s.syft, s.grype, s.memory = seconds(syft), seconds(grype), 1024
	if memory.Valid {
		s.memory = int(memory.Int64)
	}
	limit := 1.0
	if cpus.Valid {
		limit = min(4, max(.5, cpus.Float64))
	}
	// Docker refuses more CPUs than the server has.
	if server.Metadata != nil {
		if count := float64(apiwrite.Int(server.Metadata.Get("cpus"))); count > 0 {
			available := .5
			for _, option := range []float64{1, 2, 4} {
				if option <= count {
					available = option
				}
			}
			limit = min(limit, available)
		}
	}
	s.cpus = strings.TrimSuffix(strings.TrimRight(strconv.FormatFloat(limit, 'f', 2, 64), "0"), ".")
	return s, nil
}

const (
	stepMargin   = time.Minute
	shortStep    = 2 * time.Minute
	updateStep   = 960 * time.Second
	packagesStep = 6 * time.Minute
	pullStep     = 11 * time.Minute

	otherSteps = updateStep + 2*shortStep + pullStep + shortStep + packagesStep + shortStep

	// MaxLock is the lifetime of the server lock with the highest time limits of Syft and Grype.
	MaxLock = otherSteps + 2*time.Hour + stepMargin + 4*(time.Hour+stepMargin)
)

func (s *Scanner) grypeStep() time.Duration { return time.Duration(s.grype)*time.Second + stepMargin }

func (s *Scanner) sbomStep() time.Duration {
	return time.Duration(max(600, s.syft)+s.syft)*time.Second + stepMargin
}

// Lock allows one scan at a time on a server. A deployment that waits for the lock goes first.
func (s *Scanner) Lock(ctx context.Context) (release func(), ok bool, err error) {
	id := strconv.FormatInt(s.Server.ID, 10)
	if _, waiting, err := s.Cache.Get(ctx, "image-scan:gate-waiting:"+id); err != nil || waiting {
		return nil, false, err
	}
	return s.Cache.Lock(ctx, "image-scan:"+id, otherSteps+s.sbomStep()+4*s.grypeStep())
}

func (s *Scanner) image(tool string) string {
	if s.registry == "ghcr.io" {
		return remote.Quote("ghcr.io/" + images[tool])
	}
	return remote.Quote(images[tool])
}

func (s *Scanner) container() string       { return "coolify-scan-" + s.id }
func (s *Scanner) work(path string) string { return baseDir + "/tmp-" + s.id + path }

func (s *Scanner) removeContainer() string {
	return "docker rm -f " + s.container() + " >/dev/null 2>&1 || true"
}
func (s *Scanner) removeWork() string { return "rm -rf " + remote.Quote(s.work("")) + " || true" }

// step prints the exit code of a command. A failure does not stop the script.
func step(name, command string) string {
	return "if " + command + "; then echo '" + marker + " " + name + " 0'; else echo \"" + marker + " " + name + " $?\"; fi"
}

// shell is one line for the sudo parser, which leaves the script as it is.
func shell(script string) string { return "sh -c " + remote.Quote(script) }

func sbomDirectory() []string {
	dir := remote.Quote(sbomDir)
	return []string{"mkdir -p -m 0700 " + dir, "chown " + scannerUser + " " + dir, "chmod 700 " + dir}
}

func (s *Scanner) start(directories ...string) []string {
	for i, name := range directories {
		directories[i] = remote.Quote(s.work("/" + name))
	}
	return []string{s.removeContainer(), s.removeWork(), "mkdir -p -m 0700 " + strings.Join(directories, " ")}
}

func (s *Scanner) finish(before ...string) []string {
	return slices.Concat([]string{s.removeContainer()}, before, []string{s.removeWork()})
}

// ownWork runs before a container can write to the directory. It copies the CA bundle of the server for the containers with network.
func (s *Scanner) ownWork() []string {
	ca := remote.Quote(s.work("/ca"))
	return []string{
		shell("mkdir -p -m 0700 " + ca + " && for f in " + caBundles + "; do if [ -f \"$f\" ]; then cp \"$f\" " + remote.Quote(s.work("/ca/host.pem")) + " || true; break; fi; done"),
		"chown -R " + scannerUser + " " + remote.Quote(s.work("")),
		"chmod 700 " + remote.Quote(s.work("")),
	}
}

// databaseVolume gives the volume to the scanner user from inside a container, so the host never follows a link in it.
func (s *Scanner) databaseVolume() string {
	run := "timeout -k 10 120 docker run --rm --name " + s.container() +
		" --network none --cap-drop ALL --cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add FOWNER" +
		" --security-opt no-new-privileges --read-only --pids-limit 64" +
		" --user 0:0 --cpus 0.5 --memory 64m --memory-swap 64m --log-driver none" +
		" --mount type=volume,src=" + dbVolume + ",dst=/db " + s.image("regctl") + " sh -c " +
		remote.Quote("mkdir -p /db/tmp && chown 65534:65534 /db && chown -h 65534:65534 /db/tmp && chmod 700 /db/tmp")
	return shell(step("db-volume", "docker volume create "+dbVolume+" >/dev/null && "+run+" >/dev/null 2>&1"))
}

type container struct {
	tool    string
	timeout int
	network bool
	env     [][2]string
	mounts  []string
	args    []string
}

// docker runs a tool without --rm, so that oomCheck can read why the container stopped.
func (s *Scanner) docker(c container) string {
	env := [][2]string{
		{"SYFT_CHECK_FOR_APP_UPDATE", "false"},
		{"SYFT_PARALLELISM", "1"},
		{"SYFT_FILE_METADATA_SELECTION", "none"},
		{"GRYPE_CHECK_FOR_APP_UPDATE", "false"},
		{"GOMEMLIMIT", strconv.Itoa(s.memory*85/100) + "MiB"},
		{"TMPDIR", "/scratch"},
		{"XDG_CACHE_HOME", "/scratch/cache"},
	}
	mounts := append([]string{"type=bind,src=" + s.work("/scratch") + ",dst=/scratch"}, c.mounts...)
	if c.network {
		c.env = append(c.env, [2]string{"SSL_CERT_DIR", caDir})
		mounts = append(mounts, "type=bind,src="+s.work("/ca")+",dst="+caDir+",readonly")
	}
	for _, pair := range c.env {
		if i := slices.IndexFunc(env, func(known [2]string) bool { return known[0] == pair[0] }); i >= 0 {
			env[i] = pair
		} else {
			env = append(env, pair)
		}
	}
	memory := strconv.Itoa(s.memory)
	parts := []string{
		"timeout -k 10 " + strconv.Itoa(c.timeout) + " docker run", "--name " + s.container(),
		"--cap-drop ALL --security-opt no-new-privileges --read-only --pids-limit 256",
		"--user " + scannerUser + " --cpus " + s.cpus + " --memory " + memory + "m --memory-swap " + memory + "m --log-driver none",
	}
	if !c.network {
		parts = append(parts, "--network none")
	}
	for _, pair := range env {
		parts = append(parts, "-e "+remote.Quote(pair[0]+"="+pair[1]))
	}
	for _, mount := range mounts {
		parts = append(parts, "--mount "+remote.Quote(mount))
	}
	parts = append(parts, s.image(c.tool))
	for _, arg := range c.args {
		parts = append(parts, remote.Quote(arg))
	}
	return strings.Join(parts, " ")
}

func (s *Scanner) oomCheck(name string) string {
	return "if [ \"$(docker inspect -f '{{.State.OOMKilled}}' " + s.container() + " 2>/dev/null)\" = true ]; then echo '" + oomMarker + " " + name +
		"'; fi; docker rm -f " + s.container() + " >/dev/null 2>&1"
}

// hostFilter keeps one line for each problem of a package. All packages of one kernel count as one, and its image is the one
// that stays. Problems that the distribution does not fix are dropped before the file limit.
const hostFilter = `{ if (!match($0, /"id":"[^"]*"/)) { line[++n] = $0; next } ` +
	`k = substr($0, RSTART, RLENGTH); image = 0; ` +
	`if (match($0, /"pkg":"[^"]*"/)) { p = substr($0, RSTART, RLENGTH); ` +
	`if (p ~ /^"pkg":"(linux|kernel)[-"]/) { image = (p ~ /^"pkg":"(linux-(image|modules)-[^"]*|kernel(-core)?)"$/); p = "kernel" } k = k p } ` +
	`if (match($0, /"ver":"[^"]*"/)) k = k substr($0, RSTART, RLENGTH); ` +
	`if (match($0, /"fix":"[^"]*"/)) k = k substr($0, RSTART, RLENGTH); ` +
	`if (match($0, /"fixv":\[[^]]*\]/)) k = k substr($0, RSTART, RLENGTH); ` +
	`if (k in at) { if (image && !isImage[k]) { line[at[k]] = $0; isImage[k] = 1 } next } ` +
	`at[k] = ++n; isImage[k] = image; line[n] = $0 } ` +
	`END { for (i = 1; i <= n; i++) print line[i] }`

// capture prints the output of a tool as payload. A template is a file of resources/image-scan.
func (s *Scanner) capture(name string, c container, template string, host bool) ([]string, error) {
	out, stderr := remote.Quote(s.work("/out")), remote.Quote(s.work("/out.err"))
	run := s.docker(c) + " > " + out + " 2> " + stderr + "; rc=$?"
	if host {
		run = "( " + s.docker(c) + " 2>/dev/null; echo $? > " + out + ".rc ) | grep -v -F '\"fix\":\"wont-fix\"' | awk '" + hostFilter + "' > " + out +
			"; frc=$?; rc=$(cat " + out + ".rc 2>/dev/null || echo 1); if [ \"$rc\" -eq 0 ]; then rc=$frc; fi"
	}
	commands := s.start("scratch")
	if template != "" {
		content, err := os.ReadFile(filepath.Join(s.root, "resources/image-scan", template))
		if err != nil {
			return nil, err
		}
		commands = append(s.start("scratch", "tpl"), "echo "+remote.Quote(base64.StdEncoding.EncodeToString(content))+" | base64 -d | tee "+remote.Quote(s.work("/tpl/"+template))+" >/dev/null")
	}
	script := "ulimit -f " + strconv.Itoa(outputBlocks) + "; " + run + "; " + s.oomCheck(name) +
		"; if grep -q -e 'x509: ' -e 'tls: ' " + stderr + " 2>/dev/null; then echo '" + tlsMarker + " " + name + "'; fi" +
		"; size=$(wc -c < " + out + " 2>/dev/null | tr -cd 0-9); size=${size:-0}; if [ \"$size\" -ge " + strconv.Itoa(outputBlocks*512) +
		" ]; then rc=0; fi; echo \"" + marker + " " + name + " $rc $size\""
	return slices.Concat(commands, s.ownWork(), []string{shell(script)},
		s.finish("echo "+payloadStart, "head -c "+strconv.Itoa(outputLimit+1)+" "+out+" 2>/dev/null || true")), nil
}

func (s *Scanner) prepare() []string {
	commands := append([]string{s.removeContainer()}, sbomDirectory()...)
	for _, tool := range []string{"syft", "grype", "regctl"} {
		commands = append(commands, step("pull-"+tool, "timeout -k 10 600 docker pull "+s.image(tool)+" >/dev/null 2>&1"))
	}
	return append(commands, s.databaseVolume())
}

func (s *Scanner) dbUpdate() []string {
	return slices.Concat(s.start("scratch"), s.ownWork(), []string{s.databaseVolume(), step("db-update", s.docker(container{
		tool: "grype", timeout: 900, network: true, env: [][2]string{{"GRYPE_DB_CACHE_DIR", "/db"}, {"TMPDIR", "/db/tmp"}},
		mounts: []string{"type=volume,src=" + dbVolume + ",dst=/db"}, args: []string{"db", "update"},
	})+" >/dev/null 2>&1")}, s.finish())
}

func (s *Scanner) grypeContainer(mounts []string, args ...string) container {
	return container{tool: "grype", timeout: s.grype, env: [][2]string{{"GRYPE_DB_CACHE_DIR", "/db"}, {"GRYPE_DB_AUTO_UPDATE", "false"}},
		mounts: append([]string{"type=volume,src=" + dbVolume + ",dst=/db,readonly"}, mounts...), args: args}
}

func (s *Scanner) dbStatus() ([]string, error) {
	return s.capture("db-status", s.grypeContainer(nil, "db", "status", "-o", "json"), "", false)
}

func (s *Scanner) grypeHost() ([]string, error) {
	return s.capture("grype", s.grypeContainer([]string{
		"type=bind,src=" + sbomDir + "/" + hostSBOM + ".json,dst=/sbom/sbom.json,readonly", "type=bind,src=" + s.work("/tpl") + ",dst=/tpl,readonly",
	}, "sbom:/sbom/sbom.json", "-o", "template", "-t", "/tpl/grype.tmpl", "-q"), "grype.tmpl", true)
}

func (s *Scanner) diskFree() []string {
	base := remote.Quote(baseDir)
	return []string{
		s.removeContainer(), "mkdir -p -m 0755 " + base,
		`df -P -B1 "$(docker info -f '{{.DockerRootDir}}')" | awk 'NR==2 {printf "%s ", $4}'`,
		"df -P -B1 " + base + " | awk 'NR==2 {print $4}'",
	}
}

func (s *Scanner) diskUsage() []string {
	usage := func(name, path string) string {
		return shell(`echo "` + marker + " " + name + " 0 $(du -sb " + path + ` 2>/dev/null | cut -f1 | grep -E '^[0-9]+$' || echo 0)"`)
	}
	return []string{
		s.removeContainer(), usage("disk-db", `"$(docker volume inspect -f '{{.Mountpoint}}' `+dbVolume+` 2>/dev/null)"`),
		usage("disk-sboms", remote.Quote(baseDir)),
	}
}

func quoteAll(prefix string, paths []string) string {
	quoted := make([]string, len(paths))
	for i, path := range paths {
		quoted[i] = remote.Quote(prefix + path)
	}
	return strings.Join(quoted, " ")
}

func (s *Scanner) hostPackagesSize() []string {
	return []string{shell("total=0; failed=0; for p in " + quoteAll("", hostPaths) + `; do if [ -e "$p" ]; then if out=$(du -skL "$p" 2>/dev/null); then total=$((total + ${out%%[[:space:]]*})); else failed=1; fi; fi; done; echo "` + marker + ` packages-size $failed $total"`)}
}

// sbomFromHost copies the package databases of the server and reads the copy without network.
func (s *Scanner) sbomFromHost() []string {
	host := s.work("/in/host")
	script := "failed=0; "
	for _, path := range hostPaths {
		source, target, skipLink := remote.Quote(path), remote.Quote(host+path), ""
		if path == "/var/lib/rpm" {
			skipLink = " && [ ! -L " + source + " ]"
		}
		script += "if [ -e " + source + " ]" + skipLink + "; then mkdir -p \"$(dirname " + target + ")\" && cp -RL " + source + " " + target + " 2>/dev/null || failed=1; fi; "
	}
	script += "found=0; for p in " + quoteAll(host, hostDatabases) + "; do if [ -e \"$p\" ]; then found=1; fi; done; if [ $failed -eq 1 ]; then echo '" + marker +
		" copy 2'; elif [ $found -eq 1 ]; then echo '" + marker + " copy 0'; else echo '" + marker + " copy 1'; fi"

	final := sbomDir + "/" + hostSBOM + ".json"
	tmp := remote.Quote(final + ".tmp-" + s.id)
	syft := s.docker(container{tool: "syft", timeout: s.syft, mounts: []string{"type=bind,src=" + s.work("/in") + ",dst=/in,readonly"}, args: []string{
		"scan", "dir:/in/host", "--override-default-catalogers", "dpkg-db-cataloger,rpm-db-cataloger,apk-db-cataloger,alpm-db-cataloger", "-o", "syft-json", "-q",
	}})
	write := shell("ulimit -f " + strconv.Itoa(sbomBlocks) + "; " + syft + " > " + tmp + " 2>/dev/null; rc=$?; " + s.oomCheck("sbom") +
		"; if [ $rc -eq 0 ]; then chown " + scannerUser + " " + tmp + " && chmod 600 " + tmp + " && mv -f " + tmp + " " + remote.Quote(final) +
		"; rc=$?; fi; echo \"" + marker + " sbom $rc\"")
	return slices.Concat(
		[]string{s.removeContainer(), s.removeWork()}, sbomDirectory(),
		[]string{"rm -f " + tmp + " || true", "mkdir -p -m 0700 " + remote.Quote(host) + " " + remote.Quote(s.work("/scratch")), shell(script)},
		s.ownWork(), []string{write}, s.finish("rm -f "+tmp+" || true"),
	)
}

func (s *Scanner) cleanup() []string {
	return []string{
		s.removeContainer(), s.removeWork(),
		"find " + remote.Quote(baseDir) + " -maxdepth 1 -name 'tmp-*' -mmin +60 -exec rm -rf {} + 2>/dev/null || true",
		"find " + remote.Quote(sbomDir) + " -maxdepth 1 -name '*.json.tmp-*' -mmin +60 -delete 2>/dev/null || true",
	}
}

// result is the output of a script: the markers before the payload, so that the payload cannot fake one.
type result struct {
	codes, sizes *apiwrite.Map
	oom          []string
	payload      string
}

var markerLine = regexp.MustCompile(`^` + marker + ` ([a-z-]+) ([0-9]+)(?: +([0-9]+))?$`)

func parse(output string) result {
	r := result{codes: apiwrite.M(), sizes: apiwrite.M()}
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, "\r")
	}
	if i := slices.Index(lines, payloadStart); i >= 0 {
		r.payload = strings.Join(lines[i+1:], "\n")
		lines = lines[:i]
	}
	for _, line := range lines {
		if name, ok := strings.CutPrefix(line, oomMarker+" "); ok {
			r.oom = append(r.oom, name)
		} else if m := markerLine.FindStringSubmatch(line); m != nil {
			code, _ := strconv.ParseInt(m[2], 10, 64)
			r.codes.Set(m[1], code)
			if m[3] != "" {
				size, _ := strconv.ParseInt(m[3], 10, 64)
				r.sizes.Set(m[1], size)
			}
		}
	}
	return r
}

func (r result) succeeded(name string) bool { return r.codes.Get(name) == int64(0) }

func (r result) size(name string) int64 {
	size, _ := r.sizes.Get(name).(int64)
	return size
}

// execute runs a script and ignores its failure.
func (s *Scanner) execute(ctx context.Context, commands []string, timeout time.Duration) (string, error) {
	out, err := s.Run.Run(ctx, s.Server.Server, commands, remote.Opts{IgnoreErrors: true, Timeout: timeout})
	return out.Text, cmp.Or(err, ctx.Err())
}
