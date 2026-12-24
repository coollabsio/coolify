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
	commands, err := p.prepare(force, restarting)
	if err != nil || commands == nil {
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

// StartNow is StartProxy without async: it waits for the commands.
func (p *Proxy) StartNow(force, restarting bool) error {
	kind := p.get("type")
	commands, err := p.prepare(force, restarting)
	if err != nil || commands == nil {
		return err
	}
	if _, err := p.run(false, commands...); err != nil {
		return err
	}
	if err := p.save("type", kind); err != nil {
		return err
	}
	p.changed()
	return p.U.Commit()
}

// prepare gives no commands for a server that must not run a proxy.
func (p *Proxy) prepare(force, restarting bool) ([]string, error) {
	kind := p.kind()
	if !force && (kind == "" || kind == "NONE" || apiwrite.Bool(p.get("force_stop")) || p.State.IsBuild()) {
		return nil, nil
	}
	if err := p.CheckStart(); err != nil {
		return nil, err
	}
	configuration, err := p.checkedConfiguration()
	if err != nil {
		return nil, err
	}
	if err := p.save("status", "starting"); err != nil {
		return nil, err
	}
	if !restarting {
		p.updated(nil)
	}
	if err := p.U.Commit(); err != nil {
		return nil, err
	}
	return p.apply(configuration)
}

func (p *Proxy) checkedConfiguration() (string, error) {
	if p.kind() == "" && !empty(p.text("last_saved_proxy_configuration")) {
		return "", errors.New("the server has a proxy file and no proxy type") // A TypeError in PHP.
	}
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
		EventData: p.eventData(),
		Queue:     queue,
	})
	p.Activity = id
	return id, err
}
