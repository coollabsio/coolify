package servers

import (
	"context"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/gitsource"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/serverstate"
	"app/models"
)

// StepProblem is an exception of TransferFinishChecklist with a text for the user.
type StepProblem string

func (p StepProblem) Error() string { return string(p) }

const (
	noTransfer = StepProblem("This server has no transfer to finish.")
	noStep     = StepProblem("This step is not in the list.")
)

func checklistOf(d *live.Deps, env *serverstate.Env, server *serverstate.Server) (*checklist, error) {
	finish := finishOf(server.Metadata)
	if finish.Len() == 0 {
		return nil, noTransfer
	}
	c := &checklist{Deps: d, env: env, server: server, started: d.Now(), git: gitsource.ForJob(d.Write, d.HTTP, d.Remote.Cache)}
	if text, ok := finish.Get("started_at").(string); ok {
		started, err := time.Parse(isoTime, text)
		if err != nil {
			return nil, err
		}
		c.started = started
	}
	return c, nil
}

// ChangeStep does an action (check, fix or done) of the user for one step of the list, and gives the new status and message
// of the step. The web page of the server uses it.
func ChangeStep(ctx context.Context, d *live.Deps, env *serverstate.Env, server *serverstate.Server, key, action, user string) (status, message string, err error) {
	c, err := checklistOf(d, env, server)
	if err != nil {
		return "", "", err
	}
	items, _ := finishOf(server.Metadata).Get("items").([]any)
	at := slices.IndexFunc(items, func(value any) bool {
		item, ok := value.(*apiwrite.Map)
		return ok && item.Get("key") == key
	})
	if at < 0 {
		return "", "", noStep
	}
	item := items[at].(*apiwrite.Map)
	kind, subject := apiwrite.String(item.Get("type")), apiwrite.String(item.Get("subject"))
	var result step
	switch action {
	case "done":
		result = step{"done", "Marked as done by " + user + ".", ""}
	case "fix":
		if err = c.fix(ctx, kind, subject); err != nil {
			break
		}
		if kind == "sentinel" {
			// Sentinel restarts in the background, so a check now would always fail.
			result = step{"pending", "Sentinel restarts. The step turns OK when Sentinel sends data.", ""}
			break
		}
		result, err = c.check(ctx, kind, subject)
	default:
		result, err = c.check(ctx, kind, subject)
	}
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	if err != nil {
		result = todo("Coolify could not do this step.", err.Error())
	}
	return result.status, result.message, c.save(ctx, func(finish *apiwrite.Map) { c.record(finish, key, result) })
}

// FinishTransfer closes the list. The open steps are kept as skipped.
func FinishTransfer(ctx context.Context, d *live.Deps, env *serverstate.Env, server *serverstate.Server, user int64) error {
	c, err := checklistOf(d, env, server)
	if err != nil {
		return err
	}
	return c.save(ctx, func(finish *apiwrite.Map) {
		skipped := []any{}
		items, _ := finish.Get("items").([]any)
		for _, value := range items {
			if item, ok := value.(*apiwrite.Map); ok && slices.Contains([]any{"pending", "action", "unchecked"}, item.Get("status")) {
				skipped = append(skipped, item.Get("key"))
			}
		}
		finish.Set("finished_at", d.Now().Format(isoTime))
		finish.Set("finished_by", user)
		finish.Set("skipped", skipped)
	})
}

// fix is runFix().
func (c *checklist) fix(ctx context.Context, kind, subject string) error {
	switch kind {
	case "github_app_webhook":
		return c.setWebhookURL(ctx, subject)
	case "sentinel":
		return c.Write.InTx(ctx, func(u *apiwrite.Unit) error { u.RestartSentinel(c.server.ID); return nil })
	case "dns_record":
		return c.reclaim(ctx, subject)
	}
	return StepProblem("Coolify cannot fix this step. Do it by hand, then mark it as done.")
}

func (c *checklist) setWebhookURL(ctx context.Context, uuid string) error {
	id, err := c.find(ctx, "github_apps", uuid)
	if err != nil {
		return err
	}
	if id == 0 {
		return StepProblem(`No query results for model [App\Models\GithubApp].`)
	}
	app, err := c.git.Github(ctx, id)
	if err != nil {
		return err
	}
	instance, err := c.instance(ctx)
	if err != nil {
		return err
	}
	_, err = c.webhookConfig(ctx, app, outbound.Request{Method: "PATCH", JSON: apiwrite.M("url", instance+"/webhooks/source/github/events")})
	return err
}

// instance is the URL of this Coolify instance.
func (c *checklist) instance(ctx context.Context) (string, error) {
	settings, err := models.Find[models.InstanceSettings](c.Write.Context(ctx), 0)
	address := notify.AppURL()
	if settings != nil && phpvalue.OrEmpty(settings.FQDN) != "" {
		address = *settings.FQDN
	}
	return strings.TrimRight(address, "/"), err
}

func (c *checklist) reclaim(ctx context.Context, uuid string) error {
	return c.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		record, err := models.Load[models.ManagedDnsRecord](u.Ctx, "uuid=$1", uuid)
		if err != nil {
			return err
		}
		if record == nil {
			return StepProblem(`No query results for model [App\Models\ManagedDnsRecord].`)
		}
		provider, err := c.dnsProvider(u, record)
		if err != nil {
			return err
		}
		reclaimed, err := dns.New(u).Reclaim(record)
		if err != nil {
			return err
		}
		if !reclaimed {
			return StepProblem("Coolify could not take ownership: the record changed at " + provider + ", or " + provider + " cannot be reached.")
		}
		_, err = u.Tx.ExecContext(ctx, `UPDATE managed_dns_records SET owned = true, updated_at = $2 WHERE uuid = $1`, uuid, u.Now())
		return err
	})
}
