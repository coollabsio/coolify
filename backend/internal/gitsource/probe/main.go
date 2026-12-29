// Command probe lets tests/Feature/LaravelGoGitSourceTest.php call the gitsource package. It reads a JSON list of
// operations from stdin and writes one result for each. It is not part of a release.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"time"

	"app/internal/gitsource"
	"app/internal/live"
)

type operation struct {
	Op, Kind, Repository, Endpoint, Method string
	ID                                     int64
	Data                                   any
	Quiet                                  bool
	Timeout                                int
}

type result struct {
	Value any    `json:"value"`
	Error string `json:"error,omitempty"`
	Code  int    `json:"code,omitempty"`
}

func main() {
	var operations []operation
	if err := json.NewDecoder(os.Stdin).Decode(&operations); err != nil {
		log.Fatal(err)
	}
	deps, err := live.FromEnv()
	if err != nil {
		log.Fatal(err)
	}
	defer deps.Close()
	client := gitsource.ForJob(deps.Write, deps.HTTP, deps.Remote.Cache)
	client.HTTP.Sleep = func(context.Context, time.Duration) error { return nil }
	results := make([]result, len(operations))
	for i, o := range operations {
		value, err := do(context.Background(), client, o)
		if err != nil {
			results[i].Error = err.Error()
			if known, ok := errors.AsType[*gitsource.Error](err); ok {
				results[i].Code = known.Code
			}
			continue
		}
		results[i].Value = value
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		log.Fatal(err)
	}
}

func do(ctx context.Context, c *gitsource.Client, o operation) (any, error) {
	if o.Op == "slug" {
		return gitsource.Slug(o.Repository), nil
	}
	timeout := time.Duration(o.Timeout) * time.Second
	if o.Kind == "github" {
		source, err := c.Github(ctx, o.ID)
		if err != nil {
			return nil, err
		}
		switch o.Op {
		case "token":
			if _, err := c.InstallationToken(ctx, source, timeout); err != nil {
				return nil, err
			}
			return c.InstallationToken(ctx, source, timeout)
		case "api":
			body, response, err := c.GithubAPI(ctx, source, o.Endpoint, o.Method, o.Data, !o.Quiet, timeout)
			if err != nil {
				return nil, err
			}
			return map[string]any{"data": body, "remaining": response.Header.Get("X-RateLimit-Remaining")}, nil
		case "lookup":
			return lookup(c.LookupGithub(ctx, source, o.Repository))
		}
		found, err := c.ResolveGithub(ctx, source, o.Repository)
		return []any{found.Path, found.ID}, err
	}
	load, find, name := c.Gitlab, c.LookupGitlab, "gitlab"
	if o.Kind == "gitea" {
		load, find, name = c.Gitea, c.LookupGitea, "gitea"
	}
	source, err := load(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	if source.Kind != name {
		return nil, errors.New("wrong kind")
	}
	switch o.Op {
	case "token":
		return c.AccessToken(ctx, source)
	case "api":
		return c.OAuthAPI(ctx, source, o.Endpoint, o.Method, o.Data)
	case "lookup":
		return lookup(find(ctx, source, o.Repository))
	}
	found, err := c.ResolveOAuth(ctx, source, o.Repository)
	return []any{found.Path, found.ID}, err
}

func lookup(found gitsource.Repository, err error) (any, error) {
	return []any{found.Path, found.ID}, err
}
