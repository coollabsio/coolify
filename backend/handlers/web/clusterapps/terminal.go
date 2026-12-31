package clusterapps

import (
	"app/handlers/web/terminal"
	"app/internal/inertia"
)

func (p *page) terminal() (inertia.Props, error) {
	return terminal.ClusterProps(p.Context, kind, p.workload.UUID)
}

func (p *stackPage) terminal() (inertia.Props, error) {
	return terminal.ClusterProps(p.Context, stackKind, p.stack.UUID)
}
