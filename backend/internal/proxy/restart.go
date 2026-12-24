package proxy

import (
	"errors"

	"app/internal/activity"
	"app/internal/apiwrite"
)

// Restart is RestartProxyJob. It starts one activity that replaces the container.
func (p *Proxy) Restart() error {
	if err := p.CheckStart(); err != nil {
		return err
	}
	cache, err := p.U.Cache()
	if err != nil {
		return err
	}
	failure := p.restart()
	if failure == nil {
		return nil
	}
	if err := cache.Forget(p.U.Ctx, transitionKey(p.State.UUID)); err != nil {
		return errors.Join(failure, err)
	}
	var invalid *ConfigurationError
	if errors.As(failure, &invalid) {
		return errors.Join(failure, p.U.Commit())
	}
	if err := p.save("status", "error"); err != nil {
		return errors.Join(failure, err)
	}
	p.updated(nil)
	if err := cache.Forget(p.U.Ctx, dashboardKey(p.Server.ID())); err != nil {
		return errors.Join(failure, err)
	}
	return errors.Join(failure, p.U.Commit())
}

func (p *Proxy) restart() error {
	configuration, err := p.checkedConfiguration()
	if err != nil {
		return err
	}
	if err := p.markTransition(); err != nil {
		return err
	}
	if err := p.save("status", "restarting", "force_stop", false); err != nil {
		return err
	}
	commands, err := p.apply(configuration)
	if err != nil {
		return err
	}
	id, err := p.launch(commands)
	if err != nil {
		return err
	}
	p.updated(id)
	return p.U.Commit()
}

// Start is StartProxy as a queued action. It does nothing for a server that must not run a proxy.
func (p *Proxy) Start(force, restarting bool) error {
	kind := p.kind()
	if !force && (kind == "" || kind == "NONE" || apiwrite.Bool(p.get("force_stop")) || p.State.IsBuild()) {
		return nil
	}
	if err := p.CheckStart(); err != nil {
		return err
	}
	configuration, err := p.checkedConfiguration()
	if err != nil {
		return err
	}
	if err := p.save("status", "starting"); err != nil {
		return err
	}
	if !restarting {
		p.updated(nil)
	}
	if err := p.U.Commit(); err != nil {
		return err
	}
	commands, err := p.apply(configuration)
	if err != nil {
		return err
	}
	if err := p.markTransition(); err != nil {
		return err
	}
	if _, err := p.launch(commands); err != nil {
		return err
	}
	return p.U.Commit()
}

func (p *Proxy) checkedConfiguration() (string, error) {
	configuration, err := p.Configuration()
	if err == nil {
		err = CheckPorts(configuration)
	}
	return configuration, err
}

func (p *Proxy) markTransition() error {
	cache, err := p.U.Cache()
	if err != nil {
		return err
	}
	return cache.Put(p.U.Ctx, transitionKey(p.State.UUID), "1", transition)
}

// apply writes the file to the server and gives the commands that start the proxy with it.
func (p *Proxy) apply(configuration string) ([]string, error) {
	if err := p.Save(configuration, "system"); err != nil {
		return nil, err
	}
	if err := p.MarkApplied(configuration); err != nil {
		return nil, err
	}
	return p.StartCommands()
}

func (p *Proxy) launch(commands []string) (int64, error) {
	queue := "high"
	if p.U.Cloud {
		queue = "deployments"
	}
	id, err := activity.Start(p.U, p.State.Server, commands, activity.Options{
		Event:     "ProxyStatusChanged",
		EventData: apiwrite.M("server_id", p.Server.ID(), "team_id", p.Server.Raw("team_id")),
		Queue:     queue,
	})
	p.Activity = id
	return id, err
}
