package gitsource

import (
	"context"

	"app/internal/outbound"
)

// GithubPublic is GithubDo without credentials, for a public source.
func (c *Client) GithubPublic(ctx context.Context, g *Github, endpoint string, req GithubRequest) (*outbound.Response, error) {
	req.anonymous = true
	return c.GithubDo(ctx, g, endpoint, req)
}
