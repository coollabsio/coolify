package servers

import (
	"context"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/htmlsegments"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/serversetup"
	"app/internal/serverstate"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/models"
)

const (
	validationTTL = 15 * time.Minute
	maxInstalls   = 3 // RunServerValidationStep::MAX_TRIES
	dockerManual  = `Please install Docker manually before continuing: <a target="_blank" class="underline" href="https://docs.docker.com/engine/install/#server">documentation</a>.`
)

var validationSteps = []string{"connection", "os", "prerequisites", "docker", "version"}

// validationResult is the result of one step of RunServerValidationStep.
type validationResult struct {
	passed          bool
	problem         string // HTML; "" is no error.
	docker, compose any
	activity        int64
	tries           int64
	message         string
	proxyProblem    error
}

// validation runs one step.
type validation struct {
	c     *webauth.Context
	s     *Server
	env   *serverstate.Env
	setup serversetup.Setup
	tries int64
}

// ShowValidationStep is ServerShowController::validationStep().
var ShowValidationStep = ownAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("step", "required", "in:"+strings.Join(validationSteps, ",")),
		apiwrite.F("tries", "nullable", "integer", "min:0", "max:"+strconv.Itoa(maxInstalls))); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	step := in.Text("step")
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	if s.IsTransferredAway() {
		const text = "This server was transferred to another Coolify instance and cannot be revalidated here."
		if err := s.saveValidation(c, text, "is_validating", false); err != nil {
			return nil, err
		}
		return toasts(c, inertia.P("error", htmlsegments.Of(text), "next", nil), toast{"error", "Cannot revalidate", text})
	}
	key := "server-validation-connected:" + strconv.FormatInt(c.User.ID, 10) + ":" + strconv.FormatInt(s.ID, 10)
	if step != "connection" {
		_, connected, err := env.Cache.Get(c, key)
		if err != nil {
			return nil, err
		}
		if !connected {
			return c.JSON(http.StatusConflict, inertia.P("message", "Validate the connection first."))
		}
	}
	v := &validation{c: c, s: s, env: env, tries: apiwrite.Int(in.Get("tries"))}
	var activity int64
	v.setup = serversetup.Setup{Env: env, Server: s.Server, Started: func(id int64) { activity = id }}
	result, err := v.run(step)
	if err == nil && result.problem != "" {
		err = s.saveValidation(c, serversetup.CleanLogs(result.problem))
	}
	if err != nil {
		return toastFailure(c, err, inertia.P("error", nil, "next", nil))
	}
	result.activity = activity
	return v.answer(key, step, result)
})

func (v *validation) answer(key, step string, r validationResult) (*webauth.Response, error) {
	var shown []toast
	switch {
	case step == "connection" && r.passed:
		if err := v.env.Cache.PutValue(v.c, key, true, validationTTL); err != nil {
			return nil, err
		}
	case step == "connection" || step == "version":
		if err := v.env.Cache.Forget(v.c, key); err != nil {
			return nil, err
		}
	}
	if step == "version" {
		if r.message != "" {
			shown = append(shown, toast{kind: "success", html: r.message})
		}
		if r.proxyProblem != nil {
			text, ok := webaction.Escaped(r.proxyProblem)
			if !ok {
				return nil, r.proxyProblem
			}
			shown = append(shown, toast{kind: "error", html: "Server validated, but the proxy cannot start. " + text})
		}
	}
	var problem, next, installation any
	switch {
	case r.problem != "":
		problem = htmlsegments.Of(r.problem)
	case r.activity != 0:
		name := "Docker"
		if step == "prerequisites" {
			name = "Prerequisites"
		}
		installation = inertia.P("step", name, "activityId", r.activity)
	case step != "version":
		next = validationSteps[slices.Index(validationSteps, step)+1]
	}
	tries := v.tries
	if r.tries > 0 {
		tries = r.tries
	}
	return toasts(v.c, inertia.P("step", step, "passed", r.passed, "dockerInstalled", r.docker, "composeInstalled", r.compose, "error", problem, "next", next,
		"tries", tries, "installation", installation, "swarm", step == "version" && v.s.IsSwarm()), shown...)
}

func (v *validation) run(step string) (validationResult, error) {
	switch step {
	case "connection":
		return v.connection()
	case "os":
		system, err := v.setup.System(v.c)
		if system == "" {
			return validationResult{problem: serversetup.UnsupportedSystem}, err
		}
		return validationResult{passed: true}, err
	case "prerequisites":
		return v.prerequisites()
	case "docker":
		return v.docker()
	}
	return v.version()
}

// notRunning has the states in which a provider server cannot be validated.
var notRunning = map[string][]string{
	"hetzner":      {"initializing", "starting", "stopping", "off", "deleting", "rebuilding", "migrating"},
	"vultr":        {"stopped", "suspended", "deleted"},
	"digitalocean": {"off", "archive", "deleted"},
	"hostinger":    {"stopping", "stopped", "suspending", "suspended", "destroying", "destroyed", "error"},
}

func providerProblem(provider, status string) string {
	const powerOn = ". Power it on before validating."
	switch {
	case !slices.Contains(notRunning[provider], status):
		return ""
	case provider == "hetzner" && status == "off":
		return "Hetzner server is off" + powerOn
	case provider == "hetzner":
		return "Hetzner server is " + status + ". Wait until it is running, then validate."
	case provider == "vultr" && status == "deleted":
		return vultrGone
	case provider == "digitalocean" && status == "deleted":
		return "DigitalOcean droplet is deleted or no longer accessible. Relink this server before validating."
	}
	return map[string]string{"vultr": "Vultr instance", "digitalocean": "DigitalOcean droplet", "hostinger": "Hostinger VPS"}[provider] + " is " + status + powerOn
}

func (v *validation) connection() (validationResult, error) {
	if err := v.s.throttleValidation(v.c); err != nil {
		return validationResult{}, err
	}
	for _, key := range []string{"hetzner", "vultr", "digitalocean", "hostinger"} {
		p := providerByKey(key)
		if !apiwrite.Bool(v.s.Row.Get(p.column)) {
			continue
		}
		status, err := v.s.refreshProvider(v.c, p)
		if err != nil {
			if key != "hetzner" || v.c.Err() != nil {
				return validationResult{}, err
			}
			// The provider API can be down or the token revoked; the SSH checks below still decide.
			log.Printf("cannot refresh the state of the Hetzner server %d before the validation: %v", v.s.ID, err)
			continue
		}
		if problem := providerProblem(key, status); problem != "" {
			return validationResult{problem: problem}, nil
		}
	}
	v.setup.Server = v.s.Server
	problem, err := v.env.ValidateConnection(v.c, v.s.Server)
	if err != nil || problem == "" {
		return validationResult{passed: err == nil}, err
	}
	return validationResult{problem: `Server is not reachable. Please validate your configuration and connection.<br>Check this <a target="_blank" class="text-black underline dark:text-white" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help. <br><br><div class="text-error">Error: ` +
		phpvalue.EscapeHTML(problem) + `</div>`}, nil
}

func (v *validation) prerequisites() (validationResult, error) {
	missing, err := v.setup.MissingCommands(v.c)
	if err != nil || len(missing) == 0 {
		return validationResult{passed: true}, err
	}
	if v.tries >= maxInstalls {
		return validationResult{problem: "Prerequisites (" + strings.Join(missing, ", ") + ") could not be installed. Please install them manually before continuing."}, nil
	}
	return validationResult{tries: v.tries + 1}, v.setup.InstallCommands(v.c)
}

func (v *validation) docker() (validationResult, error) {
	docker, err := v.setup.HasDocker(v.c)
	if err != nil {
		return validationResult{}, err
	}
	compose, err := v.setup.HasCompose(v.c)
	if err != nil {
		return validationResult{}, err
	}
	result := validationResult{passed: docker && compose, docker: docker, compose: compose}
	switch {
	case result.passed:
		return result, nil
	case v.tries >= maxInstalls:
		result.problem = "Docker Engine could not be installed. " + dockerManual
		return result, nil
	}
	result.tries = v.tries + 1
	return result, v.setup.InstallDocker(v.c)
}

// version is the last step. A proxy failure changes the toast, but the server stays valid.
func (v *validation) version() (validationResult, error) {
	if v.s.IsSwarm() {
		for _, command := range []string{"docker info|grep -i swarm", "docker network create --attachable --driver overlay coolify-overlay >/dev/null 2>&1 || true"} {
			if _, err := v.env.Remote.Run(v.c, v.s.Server.Server, []string{command}, remote.Opts{IgnoreErrors: true}); err != nil {
				return validationResult{}, err
			}
			if err := v.env.UpdateSettings(v.c, v.s.Server, apiwrite.M("is_usable", true)); err != nil {
				return validationResult{}, err
			}
		}
		return validationResult{message: "Docker Swarm is initiated."}, nil
	}
	problem, err := v.setup.CheckVersion(v.c)
	if err != nil || problem != "" {
		return validationResult{problem: problem}, err
	}
	err = v.s.Change(v.c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		return models.Update(u.Ctx, server, apiwrite.M("is_validating", false))
	})
	if err != nil {
		return validationResult{}, err
	}
	v.s.saveDetails(v.c, v.setup)
	if err := v.env.Push(v.c, `App\Events\ServerValidated`, handoff.Args{"teamId": v.s.TeamID, "serverUuid": v.s.UUID}); err != nil {
		return validationResult{}, err
	}
	if v.s.SentinelEnabled() {
		if err := v.env.Push(v.c, `App\Jobs\CheckAndStartSentinelJob`, modelArgs(v.s.ID)); err != nil {
			return validationResult{}, err
		}
	}
	result := validationResult{passed: true, message: "Server validated."}
	if !v.s.ProxyShouldRun() {
		return result, nil
	}
	start, err := v.startProxy(v.c)
	switch {
	case v.c.Err() != nil:
		return result, v.c.Err()
	case err != nil:
		return validationResult{passed: true, proxyProblem: err}, nil
	case start:
		result.message = "Server validated, proxy is starting in a moment."
	}
	return result, nil
}

func (v *validation) startProxy(ctx context.Context) (start bool, err error) {
	err = v.s.Change(v.c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		p, err := proxy.Open(u, server)
		if err != nil {
			return err
		}
		if start, err = p.ShouldStart(true); err != nil || !start {
			return err
		}
		// The networks exist before the proxy starts in the background.
		return p.EnsureNetworks()
	})
	if err != nil || !start {
		return false, err
	}
	return true, v.env.Push(ctx, `App\Actions\Proxy\StartProxy`, modelArgs(v.s.ID))
}
