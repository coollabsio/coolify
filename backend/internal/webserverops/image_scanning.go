package webserverops

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/remote"
	"app/internal/serverupdates"
	"app/internal/webauth"
	"app/internal/webimagescan"
	"app/internal/webservers"
)

const diskUsedTime = 7 * 24 * time.Hour

// scanLimit is a select field of the scanner card.
type scanLimit struct {
	field, column string
	// allowed are the values that the server has the capacity for.
	allowed       []float64
	event, saved  string
	valueOnServer float64
}

var (
	scanTimeouts = []float64{300, 600, 1200, 1800, 3600}
	rescanDays   = []float64{1, 3, 7, 14, 30, 0}
)

func numberText(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

func numberTexts(list []float64) []string {
	out := make([]string, len(list))
	for i, n := range list {
		out[i] = numberText(n)
	}
	return out
}

// within is ScannerCommands::optionsUpTo(): the options that fit the capacity, or the smallest one. No capacity is unknown.
func within(options []float64, capacity int64) []float64 {
	if capacity <= 0 {
		return options
	}
	fitting := []float64{}
	for _, option := range options {
		if option <= float64(capacity) {
			fitting = append(fitting, option)
		}
	}
	if len(fitting) == 0 {
		return options[:1]
	}
	return fitting
}

// scanLimits is ServerScannerSettings::limits().
func scanLimits(s *webservers.Server) []scanLimit {
	metadata, _ := s.Row.Get("server_metadata").(*apiwrite.Map)
	list := []scanLimit{
		{field: "scannerMemoryMb", column: "image_scan_memory_mb", allowed: within([]float64{1024, 2048, 4096, 8192}, apiwrite.Int(metadata.Get("memory_bytes"))/(1<<20)),
			event: "image_scanner_memory_changed", saved: "Scanner memory limit saved. It applies to the next scan."},
		{field: "scannerSyftTimeout", column: "image_scan_syft_timeout", allowed: scanTimeouts,
			event: "image_scanner_syft_timeout_changed", saved: "Syft time limit saved. It applies to the next scan."},
		{field: "scannerGrypeTimeout", column: "image_scan_grype_timeout", allowed: scanTimeouts,
			event: "image_scanner_grype_timeout_changed", saved: "Grype time limit saved. It applies to the next scan."},
		{field: "scannerCpus", column: "image_scan_cpus", allowed: within([]float64{.5, 1, 2, 4}, apiwrite.Int(metadata.Get("cpus"))),
			event: "image_scanner_cpus_changed", saved: "Scanner CPU limit saved. It applies to the next scan."},
		{field: "rescanDays", column: "image_rescan_days", allowed: rescanDays, event: "image_rescan_days_changed", saved: "Rescan frequency saved."},
	}
	for i := range list {
		list[i].valueOnServer = apiwrite.Float(s.Settings.Get(list[i].column))
	}
	return list
}

// limitOptions lists the allowed values. A saved value that no longer fits the server stays in the list with a mark.
func limitOptions(l scanLimit, label func(float64) string) []inertia.Props {
	values := slices.Clone(l.allowed)
	if !slices.Contains(values, l.valueOnServer) {
		values = append(values, l.valueOnServer)
	}
	slices.Sort(values)
	out := []inertia.Props{}
	for _, value := range values {
		text := label(value)
		if !slices.Contains(l.allowed, value) {
			text += " (more than this server has)"
		}
		out = append(out, inertia.P("value", numberText(value), "label", text))
	}
	return out
}

func megabytes(mb float64) string { return formatBytes(int64(mb)<<20, 0) }

func cpuLabel(cpus float64) string {
	if cpus > 1 {
		return numberText(cpus) + " CPUS"
	}
	return numberText(cpus) + " CPU"
}

func rescanLabel(days float64) string {
	switch days {
	case 0:
		return "Never (only at deployments)"
	case 1:
		return "Every day"
	case 7:
		return "Every week"
	case 14:
		return "Every 2 weeks"
	}
	return "Every " + numberText(days) + " days"
}

func plainOptions(values []float64, label func(float64) string) []inertia.Props {
	out := []inertia.Props{}
	for _, value := range values {
		out = append(out, inertia.P("value", numberText(value), "label", label(value)))
	}
	return out
}

// scanningState is ServerImageScanningController::scanningState().
func scanningState(c *webauth.Context, s *webservers.Server) (inertia.Props, error) {
	env, err := webservers.Environment(c)
	if err != nil {
		return nil, err
	}
	scanner, err := imagescan.New(c, c.App.DB, s.Server, env.Root)
	if err != nil {
		return nil, err
	}
	key := imagescan.PrepareKey(s.ID)
	cached := func(suffix string) any {
		text, found, failed := env.Cache.Get(c, key+suffix)
		if err = errors.Join(err, failed); !found {
			return nil
		}
		return text
	}
	state, failedStep, built, disk := cached(""), cached(":failed-step"), cached(":built-at"), cached(":disk-used")
	if err != nil {
		return nil, err
	}
	var used, builtAgo any
	empty := false
	if text, _ := disk.(string); text != "" && strings.Trim(text, "0123456789") == "" {
		bytes := apiwrite.Int(text)
		used, empty = formatBytes(bytes, 1), bytes == 0
	}
	if built != nil {
		if at, ok := phptime.Parse(built.(string)); ok {
			builtAgo = phptime.Ago(at, c.App.Now())
		}
	}
	limits := scanLimits(s)
	saved := inertia.Props{}
	for _, limit := range limits {
		saved = saved.With(limit.field, numberText(limit.valueOnServer))
	}
	return inertia.P("enabled", s.Is("is_image_scan_enabled"), "canUpdate", s.Admin(c), "memoryLimit", megabytes(limits[0].valueOnServer),
		"memoryOptions", limitOptions(limits[0], megabytes),
		"timeoutOptions", plainOptions(scanTimeouts, func(seconds float64) string { return numberText(seconds/60) + " minutes" }),
		"cpuOptions", limitOptions(limits[3], cpuLabel), "rescanOptions", plainOptions(rescanDays, rescanLabel),
		"prepareState", state, "failedStep", failedStep, "registries", scanner.Registry(), "diskUsed", used,
		// Without a stored size, data can still be on the server.
		"hasScannerData", state != nil || !empty, "toolVersions", imagescan.Versions, "builtAtHuman", builtAgo, "cpuLimit", scanner.CPUs(), "limits", saved), nil
}

// scanServer finds the server of an endpoint of the page Security > Vulnerabilities.
func scanServer(c *webauth.Context) (*webservers.Server, error) {
	s, err := webservers.Find(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	return s, s.Authorize(c)
}

func imageScanningPage(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	scanning, err := scanningState(c, s)
	if err != nil {
		return nil, err
	}
	host, err := hostState(c, s, false)
	if err != nil {
		return nil, err
	}
	settings, err := webimagescan.Props(c, "server", s.UUID, true)
	if err != nil {
		return nil, err
	}
	return webservers.Render(c, s, "server.security.vulnerabilities", "Server/ImageScanning", inertia.P("title", titled(s, "Vulnerabilities"),
		"scanning", scanning, "host", host, "scanSettings", settings, "urls", inertia.P(
			"scanning", c.Path("server.image-scanning.state", "uuid", s.UUID), "host", c.Path("server.image-scanning.host", "uuid", s.UUID),
			"reboot", serverPath(c, s, "server.security.patches.reboot"), "removeUnused", serverPath(c, s, "server.security.patches.remove-unused"))))
}

func imageScanningState(c *webauth.Context) (*webauth.Response, error) {
	s, err := scanServer(c)
	if err != nil {
		return nil, err
	}
	state, err := scanningState(c, s)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, state)
}

// scanAction answers with the message of an action as a toast and the state of the scanner after it.
func scanAction(prefix string, fn func(*webauth.Context, *webservers.Server) (string, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		s, err := scanServer(c)
		if err != nil {
			return nil, err
		}
		kind := "success"
		message, err := fn(c, s)
		if err != nil {
			text, known := messageOf(err)
			if !known {
				return nil, err
			}
			kind, message = "error", prefix+text
		}
		if s, err = webservers.Load(c, c.App.DB, s.ID); err != nil {
			return nil, err
		}
		state, err := scanningState(c, s)
		if err != nil {
			return nil, err
		}
		return c.JSON(http.StatusOK, inertia.P("toasts", [][]any{{kind, nil, escape(message)}}, "scanning", state))
	}
}

// prepareScanner is SetServerImageScanning::prepareScanner(). The page shows the state before the job starts.
func prepareScanner(c *webauth.Context, u *apiwrite.Unit, cache remote.Cache, server int64) error {
	if err := cache.Put(c, imagescan.PrepareKey(server), "pulling", time.Hour); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\PrepareImageScannerJob`, Args: handoff.Args{"server": handoff.Model("Server", server)}})
	return nil
}

func imageScanningEnable(c *webauth.Context, s *webservers.Server) (string, error) {
	if s.IsTransferredAway() {
		return "", refusal(managedElsewhere)
	}
	env, err := webservers.Environment(c)
	if err != nil {
		return "", err
	}
	return "Image scanning turned on. Coolify is getting the scanner.", s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		if err := settings.Set("is_image_scan_enabled", true); err != nil {
			return err
		}
		if err := u.Save(settings); err != nil {
			return err
		}
		if err := prepareScanner(c, u, env.Cache, s.ID); err != nil {
			return err
		}
		return u.Audit("ui.server.image_scanning_enabled", webservers.AuditContext(server))
	})
}

func imageScanningDisable(c *webauth.Context, s *webservers.Server) (string, error) {
	env, err := webservers.Environment(c)
	if err != nil {
		return "", err
	}
	return "Image scanning turned off.", s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		if err := settings.Set("is_image_scan_enabled", false); err != nil {
			return err
		}
		if err := u.Save(settings); err != nil {
			return err
		}
		if err := imagescan.ForgetState(c, env.Cache, s.ID); err != nil {
			return err
		}
		return u.Audit("ui.server.image_scanning_disabled", webservers.AuditContext(server))
	})
}

func imageScanningPrepare(c *webauth.Context, s *webservers.Server) (string, error) {
	if s.IsTransferredAway() {
		return "", refusal(managedElsewhere)
	}
	if !s.Is("is_image_scan_enabled") {
		return "", refusal("Turn on image scanning first.")
	}
	env, err := webservers.Environment(c)
	if err != nil {
		return "", err
	}
	return "Coolify is getting the scanner.", c.Write(func(u *apiwrite.Unit) error { return prepareScanner(c, u, env.Cache, s.ID) })
}

const deleteFailed = "Could not delete the scanner data. "

// scannerBusy is not a failure: its toast has no prefix.
type scannerBusy struct{}

func (scannerBusy) Error() string { return "" }

func imageScanningDeleteData(c *webauth.Context) (*webauth.Response, error) {
	const busy = "A scan or a scanner update is running on this server. Try again when it is complete."
	response, err := scanAction(deleteFailed, deleteScannerData)(c)
	if errors.Is(err, scannerBusy{}) {
		return scanAction("", func(*webauth.Context, *webservers.Server) (string, error) { return "", refusal(busy) })(c)
	}
	return response, err
}

func deleteScannerData(c *webauth.Context, s *webservers.Server) (string, error) {
	if s.IsTransferredAway() {
		return "", refusal(managedElsewhere)
	}
	env, err := webservers.Environment(c)
	if err != nil {
		return "", err
	}
	scanner, err := imagescan.New(c, c.App.DB, s.Server, env.Root)
	if err != nil {
		return "", err
	}
	scanner.Run, scanner.Cache = c.App.Write.Remote, env.Cache
	release, free, err := scanner.Lock(c)
	if err != nil {
		return "", err
	}
	if !free {
		return "", scannerBusy{}
	}
	defer release()
	if err := scanner.DeleteData(c); err != nil {
		return "", err
	}
	if err := imagescan.ForgetState(c, env.Cache, s.ID); err != nil {
		return "", err
	}
	// The page hides the delete action until the server has data again.
	if err := env.Cache.Put(c, imagescan.PrepareKey(s.ID)+":disk-used", "0", diskUsedTime); err != nil {
		return "", err
	}
	return "Scanner data deleted.", auditPatching(c, s, "image_scanner_data_deleted", false)
}

// imageScanningLimit saves one select field.
func imageScanningLimit(c *webauth.Context) (*webauth.Response, error) {
	s, err := scanServer(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	limits := scanLimits(s)
	i := slices.IndexFunc(limits, func(l scanLimit) bool { return l.field == in.Get("field") })
	if i < 0 {
		return nil, webauth.NotFound
	}
	limit := limits[i]
	form := apiwrite.Input{Map: apiwrite.M(limit.field, in.Get("value"))}
	if errs := form.Validate(apiwrite.Messages{limit.field + ".in": "Choose one of the listed values. Values that are more than this server has are not allowed."},
		apiwrite.F(limit.field, "required", "in:"+strings.Join(numberTexts(limit.allowed), ","))); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	return scanAction("", func(c *webauth.Context, s *webservers.Server) (string, error) {
		if s.IsTransferredAway() {
			return "", refusal(managedElsewhere)
		}
		var value any = apiwrite.Int(form.Text(limit.field))
		if limit.column == "image_scan_cpus" {
			value = apiwrite.Float(form.Text(limit.field))
		}
		return limit.saved, s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
			if err := settings.Set(limit.column, value); err != nil {
				return err
			}
			if err := u.Save(settings); err != nil {
				return err
			}
			return u.Audit("ui.server."+limit.event, webservers.AuditContext(server))
		})
	})(c)
}

// hostScanKey marks a requested scan of the packages of a server.
func hostScanKey(s *webservers.Server) string {
	return "server-host-scan-running:" + strconv.FormatInt(s.ID, 10)
}

func imageScanningHostScan(c *webauth.Context) (*webauth.Response, error) {
	s, err := scanServer(c)
	if err != nil {
		return nil, err
	}
	shown, started := [][]any{}, false
	switch {
	case s.IsTransferredAway():
		shown = append(shown, []any{"error", nil, managedElsewhere})
	case !canScan(s):
		shown = append(shown, []any{"error", nil, "Turn on image scanning for this server first."})
	default:
		if err := requestHostScan(c, s); err != nil {
			return nil, err
		}
		started = true
	}
	host, err := hostState(c, s, started)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toasts", shown, "host", host))
}

// requestHostScan is ScanHostPackagesJob::dispatchManual(). The mark lasts for the longest wait and the longest run.
func requestHostScan(c *webauth.Context, s *webservers.Server) error {
	env, err := webservers.Environment(c)
	if err != nil {
		return err
	}
	scanner, err := imagescan.New(c, c.App.DB, s.Server, env.Root)
	if err != nil {
		return err
	}
	if err := env.Cache.Put(c, hostScanKey(s), databaseops.UUID(), 2*scanner.LockTime()); err != nil {
		return err
	}
	return env.Push(c, `App\Jobs\ScanHostPackagesJob`, handoff.Args{"server": handoff.Model("Server", s.ID)})
}

// canScan is ImageRescanJob::canRunOn().
func canScan(s *webservers.Server) bool {
	return s.Is("is_image_scan_enabled") && !s.IsTransferredAway() && s.Functional()
}

// imageScanningUpdatePackage starts the update of the packages that fix a finding.
func imageScanningUpdatePackage(c *webauth.Context) (*webauth.Response, error) {
	s, err := scanServer(c)
	if err != nil {
		return nil, err
	}
	name, isText := c.Form().Get("package").(string)
	if !isText {
		return nil, &webauth.Abort{Status: http.StatusUnprocessableEntity}
	}
	refused := func(text string) (*webauth.Response, error) {
		return c.JSON(http.StatusOK, inertia.P("toasts", [][]any{{"error", nil, text}}))
	}
	scan, err := loadHostScan(c, s)
	if err != nil {
		return nil, err
	}
	packages := []string{}
	if scan.has(name) {
		for _, update := range serverupdates.FixingUpdates(name, jsonColumn(s, "patch_check_result")) {
			packages = append(packages, apiwrite.String(update.Get("package")))
		}
	}
	if len(packages) == 0 {
		return refused(`This package has no update in the last check. Run "Check for updates" on the Patching page.`)
	}
	started, err := updatePackages(c, s, false, packages)
	if err != nil {
		text, known := messageOf(err)
		if !known {
			return nil, err
		}
		return refused(escape(text))
	}
	return c.JSON(http.StatusOK, inertia.P("activityId", started))
}
