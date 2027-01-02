package imagescan

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/serverupdates"
	"app/internal/sqltext"
)

const (
	maxParsedFindings = 20000
	maxStoredFindings = 500
	diskReserve       = 1 << 30
	updateAgeDays     = 3
	maxAgeDays        = 5
)

// failure stops a scan. PHP names it ScanFailed.
type failure struct {
	code    string // ImageScanErrorCode
	context *apiwrite.Map
	detail  string
}

func (f *failure) Error() string { return f.code + ": " + f.detail }

func fail(code, detail string, context ...any) error {
	return &failure{code: code, context: apiwrite.M(context...), detail: detail}
}

// details is ScanFailed::errorContext().
func (f *failure) details(before ...any) *apiwrite.Map {
	all := apiwrite.M(before...)
	if f.context != nil {
		for _, key := range f.context.Keys() {
			all.Set(key, f.context.Get(key))
		}
	}
	if f.detail != "" {
		runes := []rune(f.detail)
		all.Set("detail", string(runes[:min(len(runes), 1000)]))
	}
	return all
}

// failureOf also covers an error that no step expects.
func failureOf(err error) (known *failure, expected bool) {
	if errors.As(err, &known) {
		return known, true
	}
	return &failure{code: "unknown", detail: "RuntimeException: " + err.Error()}, false
}

// tail is the last part of an output.
func tail(output string) string {
	output = phpvalue.Trim(output)
	if output == "" {
		return "(no output)"
	}
	runes := []rune(output)
	return string(runes[max(0, len(runes)-500):])
}

func (s *Scanner) step(ctx context.Context, commands []string, name string, timeout time.Duration) (result, error) {
	output, err := s.execute(ctx, commands, timeout)
	if err != nil {
		return result{}, err
	}
	r := parse(output)
	if !r.codes.Has(name) {
		return r, fail("unknown", "step "+name+" did not report an exit code (the command did not run or the SSH connection failed), output: "+tail(output))
	}
	return r, nil
}

func (r result) check(name string) error {
	code, reported := r.codes.Get(name).(int64)
	exited := "none"
	if reported {
		exited = strconv.FormatInt(code, 10)
	}
	switch {
	case reported && code == 0:
		return nil
	case name != "save" && slices.Contains(r.oom, name): // docker save has no memory limit.
		return fail("out_of_memory", "step "+name+" was killed because it ran out of memory", "step", name)
	case stopped(code):
		return fail("timeout", "step "+name+" exited with code "+exited+" (timeout)", "step", name)
	}
	codes, err := apiwrite.Encode(r.codes)
	if err != nil {
		return err
	}
	return fail("unknown", "step "+name+" exited with code "+exited+", all exit codes: "+string(codes))
}

var builtDate = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})$`)

// builtAt reads the output of grype db status. It is zero without a valid database.
func (r result) builtAt() time.Time {
	value, err := apiwrite.Decode([]byte(r.payload))
	status, ok := value.(*apiwrite.Map)
	if err != nil || !ok || !r.succeeded("db-status") || status.Get("valid") != true {
		return time.Time{}
	}
	built, _ := status.Get("built").(string)
	if !builtDate.MatchString(built) {
		return time.Time{}
	}
	at, _ := time.Parse(time.RFC3339, built)
	return at
}

func (s *Scanner) databaseStatus(ctx context.Context) (time.Time, error) {
	commands, err := s.dbStatus()
	if err != nil {
		return time.Time{}, err
	}
	r, err := s.step(ctx, commands, "db-status", s.grypeStep())
	if err != nil {
		return time.Time{}, err
	}
	if code := r.code("db-status"); stopped(code) {
		return time.Time{}, fail("timeout", fmt.Sprintf("step db-status exited with code %d (timeout)", code), "step", "db-status")
	}
	return r.builtAt(), nil
}

func (s *Scanner) updateDatabase(ctx context.Context) (time.Time, error) {
	if _, err := s.execute(ctx, s.dbUpdate(), updateStep); err != nil {
		return time.Time{}, err
	}
	return s.databaseStatus(ctx)
}

// databaseBuiltAt updates a missing database, and an old one at most once per hour.
func (s *Scanner) databaseBuiltAt(ctx context.Context) (time.Time, error) {
	id := strconv.FormatInt(s.Server.ID, 10)
	built, err := s.databaseStatus(ctx)
	if err != nil {
		return built, err
	}
	if built.IsZero() {
		if built, err = s.updateDatabase(ctx); err != nil {
			return built, err
		}
		if built.IsZero() {
			return built, fail("db_missing", "no valid vulnerability database after the update")
		}
	} else if built.Before(s.Now().AddDate(0, 0, -updateAgeDays)) {
		first, err := s.Cache.Add(ctx, "image-scan:db-update-tried:"+id, "1", time.Hour)
		if err != nil {
			return built, err
		}
		if first {
			updated, err := s.updateDatabase(ctx)
			if err != nil {
				return built, err
			}
			// A failed update keeps the old database.
			if !updated.IsZero() {
				built = updated
			}
			if err := s.Cache.Put(ctx, PrepareKey(s.Server.ID)+":built-at", zulu(built), week); err != nil {
				return built, err
			}
		}
	}
	if built.Before(s.Now().AddDate(0, 0, -maxAgeDays)) {
		return built, &failure{code: "db_too_old", context: apiwrite.M("n", int64(s.Now().Sub(built)/(24*time.Hour)))}
	}
	return built, nil
}

var freeSpace = regexp.MustCompile(`([0-9]+) +([0-9]+)\s*$`)

func (s *Scanner) checkDiskSpace(ctx context.Context, size int64) error {
	output, err := s.execute(ctx, s.diskFree(), shortStep)
	if err != nil {
		return err
	}
	free := freeSpace.FindStringSubmatch(output)
	if free == nil {
		return fail("unknown", "could not read the free disk space: "+tail(output))
	}
	needed := size*2 + diskReserve
	for _, text := range free[1:] {
		if bytes, _ := strconv.ParseInt(text, 10, 64); bytes < needed {
			return fail("disk_space", fmt.Sprintf("needed %d bytes, free %s and %s bytes", needed, free[1], free[2]), "n", int64(math.Ceil(float64(needed)/diskReserve)))
		}
	}
	return nil
}

// ScanHost scans the packages of the operating system and stores the result. The caller holds the lock of the server.
// A failed scan keeps the findings of the last completed one.
func (s *Scanner) ScanHost(ctx context.Context, db *sqltext.DB) error {
	err := s.scanHost(ctx, db)
	if ctx.Err() == nil && err != nil {
		failed, _ := failureOf(err)
		err = s.RecordFailure(ctx, db, failed.code, failed.details())
	}
	// The containers of a stopped worker must not stay on the server.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), shortStep)
	defer cancel()
	_, cleanupErr := s.execute(cleanup, s.cleanup(), shortStep)
	return cmp.Or(ctx.Err(), err, cleanupErr)
}

func (s *Scanner) scanHost(ctx context.Context, db *sqltext.DB) error {
	built, err := s.databaseBuiltAt(ctx)
	if err != nil {
		return err
	}
	packages, err := s.step(ctx, s.hostPackagesSize(), "packages-size", shortStep)
	if err != nil {
		return err
	}
	if !packages.succeeded("packages-size") || !packages.sizes.Has("packages-size") {
		return fail("unknown", fmt.Sprintf("step packages-size exited with code %d", packages.codes.Get("packages-size")))
	}
	if err := s.checkDiskSpace(ctx, packages.size("packages-size")*1024); err != nil {
		return err
	}
	sbom, err := s.step(ctx, s.sbomFromHost(), "sbom", s.sbomStep())
	if err != nil {
		return err
	}
	if !sbom.succeeded("copy") {
		code, reported := sbom.codes.Get("copy").(int64)
		if !reported {
			code = 2
		}
		if code == 1 {
			return fail("no_package_database", "step copy exited with code 1")
		}
		return fail("unknown", fmt.Sprintf("step copy exited with code %d", code))
	}
	if err := sbom.check("sbom"); err != nil {
		return err
	}
	commands, err := s.grypeSBOM(hostSBOM)
	if err != nil {
		return err
	}
	grype, err := s.step(ctx, commands, "grype", s.grypeStep())
	if err != nil {
		return err
	}
	if err := grype.check("grype"); err != nil {
		return err
	}
	kernel, err := s.execute(ctx, []string{"uname -r"}, shortStep)
	if err != nil {
		return err
	}
	return s.storeHost(ctx, db, grype, built, phpvalue.Trim(kernel))
}

// storeHost stores the relevant findings. The ones of an installed kernel that does not run come last and are only counted.
func (s *Scanner) storeHost(ctx context.Context, db *sqltext.DB, grype result, built time.Time, kernel string) error {
	payload, cut := grype.lines("grype")
	report := parseReport(payload, maxParsedFindings)
	flag := func(on bool) int64 {
		if on {
			return 1
		}
		return 0
	}
	other := func(f Finding) int64 {
		return flag(serverupdates.IsOtherKernelPackage(f.Package, f.Version, kernel))
	}
	relevant := slices.DeleteFunc(slices.Clone(report.Findings), func(f Finding) bool { return !f.Relevant })
	slices.SortStableFunc(relevant, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(other(a), other(b)), cmp.Compare(a.signalRank(), b.signalRank()),
			cmp.Compare(flag(a.FixedIn == ""), flag(b.FixedIn == "")), cmp.Compare(b.risk(), a.risk()))
	})

	counts := map[string]int64{}
	for _, f := range relevant {
		if other(f) == 1 {
			counts["other_kernels"]++
			continue
		}
		counts[f.Severity]++
		counts["fixable"] += flag(f.FixedIn != "")
		counts["exploited"] += flag(f.Signal == "exploited")
		counts["likely"] += flag(f.Signal == "likely")
	}
	summary := apiwrite.M()
	for _, name := range []string{"critical", "high", "medium", "low", "unknown", "fixable", "exploited", "likely", "other_kernels"} {
		summary.Set(name, counts[name])
	}
	summary.Set("total", int64(len(report.Findings)))
	summary.Set("running_kernel", nil)
	if kernel != "" {
		summary.Set("running_kernel", kernel)
	}
	findings := make([]any, min(len(relevant), maxStoredFindings))
	for i := range findings {
		findings[i] = relevant[i].stored()
	}

	encodedSummary, err := apiwrite.Encode(summary)
	if err != nil {
		return err
	}
	encodedFindings, err := apiwrite.Encode(findings)
	if err != nil {
		return err
	}
	var eol any
	if report.EOL != nil {
		encoded, err := apiwrite.Encode(report.EOL)
		if err != nil {
			return err
		}
		eol = string(encoded)
	}
	// Eloquent stores the clock time of the date without its offset.
	_, err = db.ExecContext(ctx, `INSERT INTO server_host_scans(server_id, eol, summary, findings, findings_truncated, grype_db_built_at, scanned_at, created_at, updated_at)
 VALUES($1, $2, $3, $4, $5, $6, $7, $7, $7) ON CONFLICT(server_id) DO UPDATE SET error_code=NULL, error_context=NULL, eol=excluded.eol, summary=excluded.summary,
 findings=excluded.findings, findings_truncated=excluded.findings_truncated, grype_db_built_at=excluded.grype_db_built_at, scanned_at=excluded.scanned_at, updated_at=excluded.updated_at`,
		s.Server.ID, eol, string(encodedSummary), string(encodedFindings), cut || report.Truncated || len(relevant) > maxStoredFindings,
		built.Format(time.DateTime), s.Now().UTC().Format(time.DateTime))
	return err
}

// RecordFailure keeps the findings of the last completed scan.
func (s *Scanner) RecordFailure(ctx context.Context, db *sqltext.DB, code string, details *apiwrite.Map) error {
	var encoded any
	if details.Len() > 0 {
		text, err := apiwrite.Encode(details)
		if err != nil {
			return err
		}
		encoded = string(text)
	}
	_, err := db.ExecContext(ctx, `INSERT INTO server_host_scans AS h(server_id, error_code, error_context, created_at, updated_at) VALUES($1, $2, $3, $4, $4)
 ON CONFLICT(server_id) DO UPDATE SET error_code=excluded.error_code, error_context=excluded.error_context, updated_at=excluded.updated_at
 WHERE (h.error_code, h.error_context) IS DISTINCT FROM (excluded.error_code, excluded.error_context)`,
		s.Server.ID, code, encoded, s.Now().UTC().Format(time.DateTime))
	return err
}
