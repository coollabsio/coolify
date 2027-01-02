package sentineltraffic

import (
	"context"
	"fmt"
	"sync"

	"app/internal/apiwrite"
	"app/internal/contain"
)

const (
	leaderLimit = 200
	serverWide  = base + "/traffic/"
)

// Leader is what one key of Sentinel served.
type Leader struct {
	Key             string
	Requests, Bytes int64
}

func (c *Client) serverURL() string {
	return fmt.Sprintf("%sdashboard?from=%s&to=%s&range=%s&paths_limit=%d&breakdown_limit=%d&apps_limit=%d", serverWide, c.from, c.to, c.Range, rowLimit, rowLimit, leaderLimit)
}

func (c *Client) overviewURL(prefix string) string {
	return prefix + "overview?from=" + c.from + "&to=" + c.to
}

func (c *Client) seriesURL() string { return serverWide + "series?range=" + c.Range }

// Prefetch is prefetchServerWideConcurrently(): it reads the dashboards of several servers at the same time.
func Prefetch(ctx context.Context, clients []*Client) error {
	errs := make([]error, len(clients))
	var wait sync.WaitGroup
	for i, c := range clients {
		wait.Go(func() {
			errs[i] = contain.Panic(func() error {
				c.setWindow()
				_, err := c.serverBundle(ctx)
				return err
			})
		})
	}
	wait.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// serverBundle is fetchDashboard() for the whole server. It is nil when Sentinel gives no dashboard.
func (c *Client) serverBundle(ctx context.Context) (*apiwrite.Map, error) {
	absent, err := c.flag(ctx, c.dashboardAbsent())
	if err != nil || absent {
		return nil, err
	}
	body, err := c.read(ctx, c.serverURL())
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if bundle, ok := body.(*apiwrite.Map); err == nil && ok && bundle.Has("overview") {
		return bundle, nil
	}
	return nil, c.Env.Cache.PutValue(ctx, c.dashboardAbsent(), true, cacheFor)
}

// ServerWide reads the traffic of the whole server and of its keys. The capture is nil when the server gave no
// overview. A server that fails later keeps what it gave before.
func (c *Client) ServerWide(ctx context.Context, attribution bool) (*Capture, []Leader, error) {
	c.setWindow()
	bundle, err := c.serverBundle(ctx)
	if err != nil {
		return nil, nil, err
	}
	var apps []any
	var failed error
	if bundle != nil {
		apps, _ = bundle.Get("apps").([]any)
		// The dashboard page reads these two addresses.
		for url, name := range map[string]string{c.overviewURL(serverWide): "overview", c.seriesURL(): "series"} {
			raw, err := apiwrite.Encode(bundle.Get(name))
			if err != nil {
				return nil, nil, err
			}
			if err = c.Env.Cache.PutValue(ctx, c.cacheKey(url), string(raw), cacheFor); err != nil {
				return nil, nil, err
			}
		}
	} else if bundle, failed = c.parts(ctx, serverWide, attribution); ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if !bundle.Has("overview") {
		return nil, nil, nil
	}
	captures, err := c.captures(bundle)
	if err != nil {
		return nil, nil, nil
	}
	if failed != nil {
		return &captures[0], nil, nil
	}
	leaders, err := c.leaders(ctx, apps)
	return &captures[0], leaders, err
}

func (c *Client) leaders(ctx context.Context, apps []any) (out []Leader, err error) {
	overviews, keys := map[string]any{}, []string{}
	for _, item := range apps {
		app, _ := item.(*apiwrite.Map)
		key, _ := app.Get("uuid").(string)
		if !safeKey.MatchString(key) {
			continue
		}
		keys = append(keys, key)
		if overview := app.Get("overview"); overview != nil {
			overviews[key] = overview
		}
	}
	for _, key := range keys[:min(leaderLimit, len(keys))] {
		body, known := overviews[key]
		if !known {
			if body, err = c.read(ctx, c.overviewURL(base+"/app/"+key+"/traffic/")); err != nil {
				return out, ctx.Err()
			}
		}
		overview, _ := body.(*apiwrite.Map)
		out = append(out, Leader{key, apiwrite.Int(overview.Get("requests")), apiwrite.Int(overview.Get("bytes_in")) + apiwrite.Int(overview.Get("bytes_out"))})
	}
	return out, nil
}

// Summary reads the overview and the series of the whole server. It is nil when the server does not answer.
func (c *Client) Summary(ctx context.Context) (*Capture, error) {
	c.setWindow()
	bundle := apiwrite.M()
	for _, part := range [][2]string{{"overview", c.overviewURL(serverWide)}, {"series", c.seriesURL()}} {
		body, err := c.read(ctx, part[1])
		if err != nil {
			return nil, ctx.Err()
		}
		bundle.Set(part[0], body)
	}
	captures, err := c.captures(bundle)
	if err != nil {
		return nil, nil
	}
	return &captures[0], nil
}
