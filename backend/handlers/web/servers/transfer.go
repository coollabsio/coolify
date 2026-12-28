package servers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/servertransfer"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// section gives a nested object of the metadata, or an empty one.
func section(metadata *apiwrite.Map, name string) *apiwrite.Map {
	if m, _ := metadata.Get(name).(*apiwrite.Map); m != nil {
		return m
	}
	return apiwrite.M()
}

// Transfer is ServerTransferController::show().
func Transfer(c *webauth.Context) (*webauth.Response, error) { return transferPage(c, nil, nil) }

func transferPage(c *webauth.Context, form inertia.Props, warnings []string) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if !s.Admin(c) {
		return c.Redirect(c.Path("server.index")), nil
	}
	local := s.ID == 0
	var state any
	if !local {
		props := s.transferState()
		if warnings == nil {
			warnings = []string{}
		}
		state = props.With("lastWarnings", warnings)
	}
	if form == nil {
		instance, err := instanceURL(c)
		if err != nil {
			return nil, err
		}
		manager, err := s.defaultManager(c)
		if err != nil {
			return nil, err
		}
		form = inertia.P("targetUrl", "", "managerUrl", manager, "thisInstanceUrl", instance)
	}
	owner := c.User.TeamByID(s.TeamID)
	link := func(route string) string { return c.Path(route, "server_uuid", s.UUID) }
	return Render(c, s, "server.transfer", "Server/Transfer", inertia.P("title", phpvalue.Limit(s.Name, 10)+" > Transfer | Coolify", "isLocalhost", local,
		"transfer", state, "form", form, "canUpdate", true, "canTransfer", owner != nil && owner.Role == "owner",
		"urls", inertia.P("migrate", link("server.transfer.migrate"), "transferBack", link("server.transfer.back"), "status", c.Path("server.transfer.status", "uuid", s.UUID))))
}

// instanceURL is the public URL of this instance.
func instanceURL(c *webauth.Context) (string, error) {
	var address string
	err := c.App.DB.QueryRowContext(c, `SELECT COALESCE((SELECT fqdn FROM instance_settings WHERE id=0),'')`).Scan(&address)
	if address == "" || address == "0" {
		address = notify.AppURL()
	}
	return strings.TrimRight(address, "/"), err
}

// defaultManager is the instance that manages the server now. The owner marker on the server is no proof, so its URL is not
// filled in: the form sends a token to it.
func (s *Server) defaultManager(c *webauth.Context) (string, error) {
	transfer := section(s.Metadata, "transfer")
	address, _ := transfer.Get("target_instance_url").(string)
	if address == "" || apiwrite.Bool(transfer.Get("claimed_by_marker")) {
		return "", nil
	}
	err := c.Write(func(u *apiwrite.Unit) error {
		_, err := servertransfer.ValidateInstanceURL(&apiwrite.Call{Unit: u, R: c.R}, address)
		return err
	})
	var problem servertransfer.Problem
	if errors.As(err, &problem) {
		return "", nil
	}
	return address, err
}

// transferState is ServerTransferController::state().
func (s *Server) transferState() inertia.Props {
	transfer, away := section(s.Metadata, "transfer"), s.IsTransferredAway()
	var conflict, back, migration any
	if !away && apiwrite.Bool(transfer.Get("owner_marker_conflict")) {
		conflict = inertia.P("instanceUrl", textOf(section(transfer, "owner_marker_conflict").Get("instance_url")))
	}
	if requested := section(transfer, "transfer_back"); apiwrite.Bool(requested.Get("requested_at")) {
		back = inertia.P("from", textOf(requested.Get("from")), "at", isoClock(requested.Get("requested_at"), "15:04"))
	}
	if saved, _ := s.Metadata.Get("migration").(*apiwrite.Map); saved != nil {
		migration = migrationState(saved)
	}
	return inertia.P("exportId", transfer.Get("export_id"), "transferredAway", away, "markerConflict", conflict, "transferBack", back, "migration", migration)
}

func textOf(value any) string {
	if !apiwrite.Bool(value) {
		return ""
	}
	return apiwrite.String(value)
}

func onlyTexts(value any) []string {
	out := []string{}
	for _, item := range phpvalue.ArrayItems(value) {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func migrationState(saved *apiwrite.Map) inertia.Props {
	var status, target, warnings any
	if text, ok := saved.Get("status").(string); ok {
		status = text
	}
	if servertransfer.Linkable(saved.Get("target_server_url")) {
		target = saved.Get("target_server_url")
	}
	if saved.Has("warnings") {
		warnings = onlyTexts(saved.Get("warnings"))
	}
	lines := []inertia.Props{}
	for i, value := range phpvalue.ArrayItems(saved.Get("log")) {
		entry, _ := value.(*apiwrite.Map)
		lines = append(lines, inertia.P("key", strconv.Itoa(i)+"-"+apiwrite.String(entry.Get("at")), "level", apiwrite.String(entry.Get("level")),
			"time", isoClock(entry.Get("at"), "15:04:05"), "message", apiwrite.String(entry.Get("message"))))
	}
	checklist := []string{}
	if status == "succeeded" {
		checklist = onlyTexts(saved.Get("checklist"))
	}
	return inertia.P("status", status, "phase", saved.Get("phase"), "targetUrl", apiwrite.String(saved.Get("target_url")), "error", apiwrite.String(saved.Get("error")),
		"log", lines, "checklist", checklist, "hasTargetServerUrl", apiwrite.Bool(saved.Get("target_server_url")), "targetServerUrl", target, "warnings", warnings)
}

// TransferStatus is ServerTransferController::status().
func TransferStatus(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, s.transferState())
}

// TransferMigrate is ServerTransferController::migrate(). It sends every secret of the server, so only an owner of the team
// may start it.
func TransferMigrate(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	form, warnings := transferInput(c)
	if err := s.migrate(c, transferField(c, "targetUrl"), transferField(c, "targetToken")); err != nil {
		// A failed check is saved in the transfer log, so the page shows it.
		if !flashFailure(c, err) {
			return nil, err
		}
	} else {
		warnings = nil
		webshell.FlashToast(c, webshell.HtmlToast("success", "All checks passed. The transfer started."))
	}
	RenderAs(c, s, "server.transfer")
	return transferPage(c, form, warnings)
}

func transferField(c *webauth.Context, name string) string {
	return apiwrite.String(scalar(c.Form(), name))
}

// transferInput keeps the typed values without the tokens.
func transferInput(c *webauth.Context) (form inertia.Props, warnings []string) {
	for _, name := range []string{"targetUrl", "managerUrl", "thisInstanceUrl"} {
		form = form.With(name, transferField(c, name))
	}
	return form, onlyTexts(c.Form().Get("lastWarnings"))
}

// TransferBack is ServerTransferController::transferBack().
func TransferBack(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	form, warnings := transferInput(c)
	manager := transferField(c, "managerUrl")
	err = s.Change(c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		if err := s.Authorize(c); err != nil {
			return err
		}
		if err := servertransfer.RequestBack(&apiwrite.Call{Unit: u, R: c.R, P: *u.Principal()}, server, c.User.ID, manager, transferField(c, "managerToken"),
			transferField(c, "thisInstanceUrl")); err != nil {
			return err
		}
		return u.Audit("ui.server.transfer_back", apiwrite.M("team_id", s.TeamID, "server_uuid", s.UUID, "from", servertransfer.AuditURL(manager)))
	})
	if err == nil {
		webshell.FlashToast(c, webshell.HtmlToast("success", "The other instance started the transfer back."))
	} else if !flashFailure(c, err) {
		return nil, err
	}
	RenderAs(c, s, "server.transfer")
	return transferPage(c, form, warnings)
}

func (s *Server) migrate(c *webauth.Context, target, token string) error {
	if owner := c.User.TeamByID(s.TeamID); owner == nil || owner.Role != "owner" {
		return webauth.Forbidden
	}
	if s.ID == 0 {
		return webauth.Refusal("The Coolify host (localhost) cannot be transferred.")
	}
	return s.Change(c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		reply, err := servertransfer.Start(&apiwrite.Call{Unit: u, R: c.R, P: *u.Principal()}, server, target, token)
		if err != nil {
			return err
		}
		if reply != nil {
			body, _ := reply.Body.(*apiwrite.Map)
			return webauth.Refusal(apiwrite.String(body.Get("message")))
		}
		return u.Audit("ui.server.migrate", apiwrite.M("team_id", s.TeamID, "server_uuid", s.UUID, "target_url", servertransfer.AuditURL(target)))
	})
}
