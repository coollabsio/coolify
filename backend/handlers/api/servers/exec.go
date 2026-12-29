package servers

import (
	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/terminalapi"
	"app/models"
)

// Exec runs one shell command. The route needs a token with the terminal ability.
func Exec(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("command", "required", "string", "max:20000", `not_regex:/\x00/`),
		apiwrite.F("timeout", "integer|nullable|min:1|max:10"),
	).Extra(in, "command", "timeout")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	server, err := c.Find("server", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	settings, err := models.SettingsOf(c.Ctx, server.ID())
	if err != nil {
		return nil, err
	}
	if terminalapi.Disabled(settings, apiwrite.TransferredAway(server.Record)) {
		return nil, apiwrite.FailMessage(403, "Terminal access is disabled on this server.")
	}
	if reply, err := terminalapi.RateLimit(c, server.UUID()); reply != nil || err != nil {
		return reply, err
	}
	timeout := apiwrite.Int(in.Get("timeout"))
	if timeout == 0 {
		timeout = terminalapi.DefaultTimeout
	}
	target, err := remote.LoadServer(c.Ctx, c.Tx, server.ID())
	if err != nil {
		return nil, err
	}
	// Bash runs the command, or sh on a server without bash.
	command := terminalapi.WithRemoteTimeout(in.Text("command"), timeout, "$(command -v bash || echo sh)")
	result, busy, err := terminalapi.Run(c, target, command, timeout)
	if busy != nil {
		return busy, nil
	}
	reply, code, err := terminalapi.Reply(result, err, timeout)
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.server.command.executed", apiwrite.M("team_id", c.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name"), "exit_code", code)); err != nil {
		return nil, err
	}
	return reply, nil
}
