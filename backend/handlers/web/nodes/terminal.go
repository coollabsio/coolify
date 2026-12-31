package nodes

import (
	"app/handlers/web/terminal"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// TerminalPage is NodeTerminalPage::props() for Node/Terminal.
func TerminalPage(c *webauth.Context) (*webauth.Response, error) {
	enabled, err := clusternode.Enabled(c)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, webauth.NotFound
	}
	node, err := pageNode(c)
	if err != nil {
		return nil, err
	}
	props := inertia.P("terminal", inertia.P(
		"config", terminal.Config(),
		"serverName", node.Name,
		"available", node.IsReachable && node.IsUsable,
		"urls", inertia.P(
			"connect", c.Path("node.terminal.connect", "node_uuid", node.UUID),
			"keepAlive", c.Path("terminal.auth"),
		),
	))
	return renderPage(c, node, "Node/Terminal", phpvalue.Shorten(node.Name, 10)+" > Terminal | Coolify", props)
}

// TerminalConnect is NodeTerminalPage::connect().
func TerminalConnect(c *webauth.Context) (*webauth.Response, error) {
	enabled, err := clusternode.Enabled(c)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, webauth.NotFound
	}
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	return terminal.NodeConnect(c, node)
}
