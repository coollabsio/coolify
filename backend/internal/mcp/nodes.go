package mcp

import "app/internal/nodelink"

// nodesInUse tells whether this instance has Nodes or can add them. The routes of clusters and cluster applications
// answer 404 while Nodes are off in Settings > Advanced and no Node exists.
func (c *call) nodesInUse() bool {
	inUse, err := nodelink.InUse(c.s.Write.Context(c.ctx))
	if err != nil {
		c.s.report(err)
	}
	return inUse
}
