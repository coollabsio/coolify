package webresource

import (
	"errors"

	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/loadcompose"
	"app/internal/remote"
	"app/internal/webservers"
)

func init() { headingActions["application.load-compose"] = loadCompose }

// loadCompose reads the Compose file from the repository. The page asks for it when it opens an application without one.
func loadCompose(p *Page) (outcome, error) {
	if err := p.Authorize("update"); err != nil {
		return outcome{}, err
	}
	onPageOpen := p.Form().Boolean("on_page_open", false)
	if onPageOpen {
		managed, err := p.ManagedReason()
		if err != nil {
			return outcome{}, err
		}
		if p.Record.Text("build_pack") != "dockercompose" || p.Record.Raw("docker_compose_raw") != nil || managed != "" {
			return outcome{}, nil
		}
	}
	service := p.Acting()
	cache, err := service.Cache()
	if err != nil {
		return outcome{}, err
	}
	redis, _ := cache.(remote.RedisCache)
	// The clone can take minutes, and the load has its own transactions.
	if err := p.Unit.Commit(); err != nil {
		return outcome{}, err
	}
	services, err := loadcompose.LoadInto(p.Unit.Ctx, &loadcompose.Deps{DB: p.App.DB, Remote: service.Remote, HTTP: service.HTTP, Write: service, Cache: redis},
		p.Record, loadcompose.Options{PageOpen: onPageOpen})
	switch {
	case errors.Is(err, composestore.ErrOldParser):
		return outcome{}, Unported(err.Error())
	case p.Unit.Ctx.Err() != nil || err != nil && isDatabaseError(err):
		return outcome{}, errors.Join(err, p.Unit.Ctx.Err())
	}
	if err := p.Unit.Refresh(p.Record); err != nil {
		return outcome{}, err
	}
	if err != nil {
		text, ok := webservers.Message(err)
		if !ok {
			text = err.Error()
		}
		return say("error", "Error", E(text))
	}
	if services == nil {
		return say("error", "Error", "Failed to parse your docker-compose file. Please check the syntax and try again.")
	}
	return outcome{toasts: []Toast{{"success", "Success", "Docker compose file loaded."}}, data: inertia.P("reload", true)}, nil
}
