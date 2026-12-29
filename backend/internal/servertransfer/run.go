package servertransfer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/database"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

const (
	// importTimeout is the time for one import. The nginx of the target can stop waiting earlier.
	importTimeout = 300 * time.Second
	// After a failed import request, the target can still finish the import.
	statusAttempts = 20
	statusInterval = 15 * time.Second
	statusTimeout  = 15 * time.Second
	// JobTimeout is longer than the import request and all status requests together, so the worker does not
	// stop the job after the target took the server.
	JobTimeout = 1500 * time.Second
)

// Transfer is one run of MigrateServerToInstanceJob.
type Transfer struct {
	*apiwrite.Service
	Server             int64
	TargetURL, Token   string
	Version            string
	Sleep              func(context.Context, time.Duration) error
	target, serverUUID string
}

// unconfirmed is the reason of a transfer whose result the target did not tell. Both instances could manage the server.
type unconfirmed string

func (u unconfirmed) Error() string { return string(u) }

func (t *Transfer) unconfirmed(reason string) unconfirmed {
	return unconfirmed(reason + " This instance could not ask " + t.target + " whether it imported the server. Check the server on the target. If the target manages it, call POST /api/v1/servers/" +
		t.serverUUID + "/transfer/complete on this instance. If not, transfer again.")
}

func reasonOf(err error) string {
	if problem, ok := errors.AsType[Problem](err); ok {
		return string(problem)
	}
	// Other errors can hold values of the bundle, so neither the user nor the log gets their text.
	if code := database.Code(err); code != "" {
		log.Printf("servertransfer: database error %s in table %q, column %q, constraint %q", code, database.Table(err), database.Column(err), database.Constraint(err))
	} else {
		log.Printf("servertransfer: %T", err)
	}
	return "an internal error occurred"
}

// Run is the handle() of the job: export here, import and claim on the target, and then stop the automations here.
func (t *Transfer) Run(ctx context.Context) error {
	details, err := t.migrate(ctx)
	if ctx.Err() != nil {
		return ctx.Err() // The worker stops the job, and then calls Stopped.
	}
	if reason, ok := errors.AsType[unconfirmed](err); ok {
		return t.record(ctx, "unknown", apiwrite.M("error", string(reason)))
	}
	if err != nil {
		return t.record(ctx, "failed", apiwrite.M("error", reasonOf(err)))
	}
	return t.record(ctx, "succeeded", details)
}

// change edits the transfer state in the current row. The server can be gone.
func (t *Transfer) change(ctx context.Context, edit func(u *apiwrite.Unit, migration *apiwrite.Map)) error {
	return t.InTx(ctx, func(u *apiwrite.Unit) error {
		server, err := models.Load[models.Server](u.Ctx, "id=$1", t.Server)
		if err != nil || server == nil {
			return err
		}
		migration := section(Metadata(server), "migration")
		edit(u, migration)
		return writeMigration(u, server, migration)
	})
}

func appendEntry(migration, line *apiwrite.Map) {
	lines := append(slices.Clone(phpvalue.ArrayItems(migration.Get("log"))), line)
	migration.Set("log", lines[max(0, len(lines)-maxLogEntries):])
}

func (t *Transfer) log(ctx context.Context, level, message string, fields ...any) error {
	return t.change(ctx, func(u *apiwrite.Unit, migration *apiwrite.Map) {
		for i := 0; i < len(fields); i += 2 {
			migration.Set(fields[i].(string), fields[i+1])
		}
		appendEntry(migration, entry(u, level, message))
	})
}

// record is recordMigration(): the final state, which the UI and the API show.
func (t *Transfer) record(ctx context.Context, status string, details *apiwrite.Map) error {
	reason := apiwrite.String(details.Get("error"))
	return t.change(ctx, func(u *apiwrite.Unit, migration *apiwrite.Map) {
		line := entry(u, "error", "Transfer failed: "+reason)
		switch status {
		case "succeeded":
			line = entry(u, "success", "Transfer finished. The target instance manages the server now.")
		case "unknown":
			line = entry(u, "warning", "Transfer result unknown: "+reason)
		}
		for _, key := range details.Keys() {
			migration.Set(key, details.Get(key))
		}
		migration.Set("status", status)
		migration.Set("finished_at", u.Now().Format(isoTime))
		appendEntry(migration, line)
	})
}

func (t *Transfer) migrate(ctx context.Context) (*apiwrite.Map, error) {
	token, err := normalizeToken(t.Token)
	if err != nil {
		return nil, err
	}
	t.Token = token
	if err := t.InTx(ctx, func(u *apiwrite.Unit) error {
		server, err := lock(u, t.Server)
		if err != nil {
			return err
		}
		checks, err := migrationChecks(u, server)
		if err != nil {
			return err
		}
		for _, check := range checks {
			if !*check.ok {
				return Problem(check.message)
			}
		}
		t.target, err = normalizeTarget(u, t.TargetURL, notify.AppURL()+"/settings/advanced")
		return err
	}); err != nil {
		return nil, err
	}

	if err := t.log(ctx, "info", "Exporting the server configuration and its resources."); err != nil {
		return nil, err
	}
	var bundle *apiwrite.Map
	if err := t.InTx(ctx, func(u *apiwrite.Unit) error {
		server, err := models.Find[models.Server](u.Ctx, t.Server)
		if err != nil || server == nil {
			return errors.Join(err, errors.New("the server was deleted"))
		}
		t.serverUUID = server.UUID
		bundle, err = Export(u, server, t.Version)
		return err
	}); err != nil {
		return nil, err
	}
	export := apiwrite.String(bundle.Get("export_id"))
	warnings, checklist := phpvalue.ArrayItems(bundle.Get("warnings")), []any{}
	for _, step := range phpvalue.ArrayItems(bundle.Get("post_transfer_checklist")) {
		if step := strings.ReplaceAll(apiwrite.String(step), "{target_url}", t.target); !slices.Contains(checklist, any(step)) {
			checklist = append(checklist, step)
		}
	}
	// When the worker stops the job after this line, Stopped asks the target for this export.
	if err := t.log(ctx, "info", "Export "+export+" created. Sending it to "+t.target+". The target imports the server and takes over management.", "export_id", export); err != nil {
		return nil, err
	}

	// A failed import changes nothing here, because this instance changes its rows only after the target has the server.
	reply, err := t.send(ctx, bundle, export)
	if err != nil {
		return nil, err
	}
	// The target knows its own public URL. The URL that the user typed can be an internal address.
	targetSteps := []any{}
	for _, step := range phpvalue.ArrayItems(reply.Get("checklist")) {
		if _, ok := step.(string); ok {
			targetSteps = append(targetSteps, step)
		}
	}
	if len(targetSteps) > 0 {
		checklist = targetSteps
	}
	targetWarnings := phpvalue.ArrayItems(reply.Get("warnings"))
	if phpvalue.IsArray(reply.Get("warnings")) {
		all := []any{}
		for _, warning := range slices.Concat(warnings, targetWarnings) {
			if !slices.ContainsFunc(all, func(seen any) bool { return apiwrite.LooseEqual(seen, warning) }) {
				all = append(all, warning)
			}
		}
		warnings = all
	}
	// This instance keeps the server until the target manages it, so the server is never without an instance.
	if reply.Get("claimed") != true {
		reasons := []string{}
		for _, warning := range targetWarnings {
			reasons = append(reasons, apiwrite.String(warning))
		}
		told := strings.Join(reasons, " ")
		if told == "" {
			told = "none"
		}
		return nil, Problem("Server was imported on " + t.target + ", but the target could not take management of it. This instance still manages the server. " +
			"Fix the problem, then transfer again. Target warnings: " + told)
	}
	if err := t.log(ctx, "success", "The target imported the server and manages it now. Disabling management on this instance."); err != nil {
		return nil, err
	}
	if err := t.markTransferred(ctx, export); err != nil {
		reason := reasonOf(err)
		return nil, Problem("Server was imported on " + t.target + ", but this instance could not mark it as transferred: " + remote.Redact(reason, nil, nil) + ". " +
			"Call POST /api/v1/servers/{uuid}/transfer/complete on this instance so automations stay disabled here. Do not re-import on the target.")
	}
	var address any
	if linkable(reply.Get("server_url")) {
		address = reply.Get("server_url")
	}
	return apiwrite.M("export_id", export, "warnings", warnings, "checklist", checklist, "target_server_url", address), nil
}

// linkable is isLinkableUrl(): the UI renders the URL as a link, and the target chooses it.
func linkable(value any) bool {
	address, ok := value.(string)
	if !ok || !outbound.ValidURL(address) {
		return false
	}
	parts, ok := phpvalue.ParseURL(address)
	scheme := strings.ToLower(parts.Scheme)
	return ok && (scheme == "https" || scheme == "http" && config.Get().Local())
}

func (t *Transfer) markTransferred(ctx context.Context, export string) error {
	return t.InTx(ctx, func(u *apiwrite.Unit) error {
		server, err := lock(u, t.Server)
		if err != nil {
			return err
		}
		_, err = MarkTransferred(u, server, nil, export, t.target)
		return err
	})
}

// send is postImportToTarget().
func (t *Transfer) send(ctx context.Context, bundle *apiwrite.Map, export string) (*apiwrite.Map, error) {
	address := t.target + "/api/v1/servers/import"
	request := targetRequest("POST", address, t.Token, importTimeout)
	body, err := apiwrite.Encode(apiwrite.M("bundle", bundle, "dry_run", false, "preserve_uuids", true, "adopt_mode", true))
	if err != nil {
		return nil, err
	}
	request.Body = body
	response, err := t.HTTP.Do(ctx, request)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if lost, ok := errors.AsType[*outbound.ConnectionError](err); ok {
		failure := "Could not reach target instance at " + remote.Redact(address, nil, nil) + ": " + remote.Redact(lost.Message, nil, nil)
		reply, err := t.askForResult(ctx, export, "the request could not reach the target or timed out", failure)
		if reply == nil && err == nil {
			err = Problem(failure)
		}
		return reply, err
	}
	if err != nil {
		return nil, Problem("Transfer to target failed: " + remote.Redact(err.Error(), nil, nil))
	}
	decoded, _ := apiwrite.Decode(response.Body)
	reply, ok := decoded.(*apiwrite.Map)
	if !ok || reply == nil {
		reply = apiwrite.M("raw", remote.Redact(string(response.Body), nil, nil))
	}
	if response.Status == 404 {
		return nil, Problem("The target instance does not support server transfer. Upgrade it to Coolify " + t.Version + " or newer.")
	}
	// A timeout of a proxy or a server error does not mean that the import failed.
	if response.Status >= 500 {
		if result, err := t.askForResult(ctx, export, fmt.Sprintf("the target answered with HTTP %d", response.Status), fmt.Sprintf("Target import failed (HTTP %d).", response.Status)); result != nil || err != nil {
			return result, err
		}
	}
	if !response.Successful() {
		message := reply.Get("message")
		if message == nil {
			message = reply.Get("errors")
		}
		if message == nil {
			message = string(response.Body)
		}
		if phpvalue.IsArray(message) {
			raw, err := apiwrite.Encode(message)
			if err != nil {
				return nil, err
			}
			message = string(raw)
		}
		return nil, Problem(fmt.Sprintf("Target import failed (HTTP %d): %s", response.Status, remote.Redact(apiwrite.String(message), nil, nil)))
	}
	return reply, nil
}

// askForResult is resultFromTargetStatus(). The reply is nil when the target does not know the export. The error is
// unconfirmed, with the failure of the import request, when the target did not tell the result.
func (t *Transfer) askForResult(ctx context.Context, export, reason, failure string) (*apiwrite.Map, error) {
	if err := t.log(ctx, "warning", "The import request did not finish ("+reason+"). The target can still finish the import, so this instance asks the target for the result."); err != nil {
		return nil, err
	}
	status := ""
	for attempt := 1; attempt <= statusAttempts && status != "rejected"; attempt++ { // A rejected token stays rejected.
		if err := t.Sleep(ctx, statusInterval); err != nil {
			return nil, err
		}
		if err := t.log(ctx, "info", fmt.Sprintf("Asking the target for the import result (attempt %d of %d).", attempt, statusAttempts)); err != nil {
			return nil, err
		}
		if status = t.targetStatus(ctx, export); status == "claimed" || status == "imported" {
			return apiwrite.M("server_uuid", t.serverUUID, "export_id", export, "claimed", status == "claimed",
				"warnings", []any{"The import request to the target timed out. The target status confirms the import."}), nil
		}
	}
	if status != "absent" {
		return nil, t.unconfirmed(failure)
	}
	return nil, nil
}

// targetStatus is what the target knows about the export: claimed, imported, absent, rejected (the token) or unknown.
func (t *Transfer) targetStatus(ctx context.Context, export string) string {
	response, err := t.HTTP.Do(ctx, targetRequest("GET", t.target+"/api/v1/servers/"+url.PathEscape(t.serverUUID)+"/transfer", t.Token, statusTimeout))
	switch {
	case err != nil:
		return "unknown"
	case response.Status == 401 || response.Status == 403:
		return "rejected"
	case response.Status == 404:
		return "absent"
	case !response.Successful():
		return "unknown"
	}
	reply, _ := apiwrite.Decode(response.Body)
	if phpvalue.At(reply, "transfer", "export_id") != any(export) {
		return "absent"
	}
	switch status := phpvalue.At(reply, "transfer", "status"); {
	case status == "claimed" || status == "imported":
		return status.(string)
	case status == "transferred" && phpvalue.At(reply, "transfer", "claimed_at") == nil && phpvalue.At(reply, "transfer", "transferred_at") != nil:
		return "imported" // The target could not claim the server and keeps an archive of it.
	}
	return "unknown"
}

// Stopped is recordStoppedMigration(): the worker stopped the job. The target can have the server already, so it is asked first.
func (t *Transfer) Stopped(ctx context.Context, cause error) error {
	reason, _, _ := strings.Cut(cause.Error(), "\n")
	if reason = phpvalue.UCFirst(strings.TrimRight(reason, ".")); reason == "" {
		reason = "The transfer job stopped before it finished"
	}
	reason += "."
	var export any
	if err := t.InTx(ctx, func(u *apiwrite.Unit) error {
		server, err := models.Find[models.Server](u.Ctx, t.Server)
		if err != nil || server == nil {
			return err
		}
		t.serverUUID, export = server.UUID, phpvalue.At(Metadata(server), "migration", "export_id")
		if _, sent := export.(string); !sent {
			return nil
		}
		if t.target, err = normalizeTarget(u, t.TargetURL, notify.AppURL()+"/settings/advanced"); err == nil {
			t.Token, err = normalizeToken(t.Token)
		}
		return err
	}); err != nil {
		return err
	}
	id, sent := export.(string)
	if !sent {
		return t.record(ctx, "failed", apiwrite.M("error", reason))
	}
	switch t.targetStatus(ctx, id) {
	case "claimed":
		if err := t.markTransferred(ctx, id); err != nil {
			return t.record(ctx, "unknown", apiwrite.M("error", reason+" The target manages the server, but this instance could not mark it as transferred. Call POST /api/v1/servers/"+t.serverUUID+"/transfer/complete on this instance."))
		}
		return t.record(ctx, "succeeded", apiwrite.M("warnings", []any{"The transfer job stopped before it finished. The target status confirms that the target manages the server."}))
	case "imported", "absent":
		return t.record(ctx, "failed", apiwrite.M("error", reason))
	}
	return t.record(ctx, "unknown", apiwrite.M("error", string(t.unconfirmed(reason))))
}
