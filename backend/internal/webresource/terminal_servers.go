package webresource

// Servers returns the server of the resource, then the additional servers of an application.
func (p *Page) Servers() ([]*Host, error) {
	own, err := p.Host()
	if err != nil || own == nil {
		return nil, err
	}
	hosts := []*Host{own}
	if p.Type != "application" {
		return hosts, nil
	}
	extra, err := p.extraHosts()
	for _, h := range extra {
		hosts = append(hosts, h.Host)
	}
	return hosts, err
}
