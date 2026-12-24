// Package sentineltraffic reads the traffic analytics of an application or a service from Sentinel over SSH. It ports
// App\Services\SentinelTrafficClient and the collection of TrafficAnalyticsAggregator::collectResource().
package sentineltraffic

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apimetrics"
	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/serverstate"
)

const (
	base         = "http://localhost:8888/api"
	rowLimit     = 50
	cacheFor     = time.Minute
	absentFor    = 5 * time.Minute
	fetchTimeout = 20 * time.Second
	curl         = "curl -%s --connect-timeout 3 --max-time 10 -H @- \"%s\" <<'COOLIFY_SENTINEL_AUTH'\nAuthorization: Bearer %s\nCOOLIFY_SENTINEL_AUTH"
)

var dimensions = []string{"country", "city", "referer", "browser", "os", "device", "protocol", "cache", "status", "agent", "ip", "useragent"}

// Client reads one resource.
type Client struct {
	Env       *serverstate.Env
	Server    *serverstate.Server
	UUID      string
	Range     string // 24h, 7d or 30d.
	Sensitive bool   // Whether to read the addresses and user agents of visitors.
	IPMode    string // traffic_ip_mode of the server.

	from, to string
}

// Problem is an error of Sentinel with a text for the user.
type Problem string

func (p Problem) Error() string { return string(p) }

// Collect gives one capture for the resource, or one for each of its keys when Sentinel is too old to merge them.
func (c *Client) Collect(ctx context.Context) ([]apimetrics.Capture, error) {
	c.setWindow()
	if !safeKey.MatchString(c.UUID) {
		return nil, Problem("Invalid traffic analytics app key.")
	}

	absent := "traffic:resource-scope-absent:" + c.Server.UUID
	unsupported, err := c.flag(ctx, absent)
	if err != nil {
		return nil, err
	}
	if !unsupported {
		if bundle, err := c.bundle(ctx, "resource", c.UUID); err == nil {
			return c.captures(bundle)
		} else if ctx.Err() != nil {
			return nil, err
		}
		if err = c.Env.Cache.PutValue(ctx, absent, true, absentFor); err != nil {
			return nil, err
		}
	}
	return c.collectKeys(ctx)
}

// setWindow is rangeWindow(): the window ends at the next full minute.
func (c *Client) setWindow() {
	end := c.Env.Now().UTC()
	if minute := end.Truncate(time.Minute); !minute.Equal(end) {
		end = minute.Add(time.Minute)
	}
	days := map[string]int{"7d": 7, "30d": 30}[c.Range]
	if days == 0 {
		days = 1
	}
	c.from, c.to = zulu(end.AddDate(0, 0, -days)), zulu(end)
}

func zulu(t time.Time) string { return t.Format("2006-01-02T15:04:05Z") }

var safeKey = regexp.MustCompile(`\A[A-Za-z0-9._:-]+\z`)

func (c *Client) flag(ctx context.Context, key string) (bool, error) {
	value, err := c.Env.Cache.GetValue(ctx, key)
	return err == nil && value != nil && value.Truthy(), err
}

func (c *Client) dashboardAbsent() string { return "traffic:dashboard-absent:" + c.Server.UUID }

// collectKeys is prefetchResource() with a capture of each key.
func (c *Client) collectKeys(ctx context.Context) ([]apimetrics.Capture, error) {
	absent, err := c.flag(ctx, c.dashboardAbsent())
	if err != nil {
		return nil, err
	}
	urls := []string{appsURL}
	if !absent {
		urls = append(urls, c.dashboardURL("app", c.UUID))
	}
	if err = c.warm(ctx, urls); err != nil {
		return nil, err
	}
	keys := c.keys(ctx)
	if len(keys) > 1 && !absent {
		dashboards := make([]string, len(keys))
		for i, key := range keys {
			dashboards[i] = c.dashboardURL("app", key)
		}
		if err = c.warm(ctx, dashboards); err != nil {
			return nil, err
		}
		if first, err := c.Env.Cache.GetValue(ctx, c.cacheKey(dashboards[0])); err != nil {
			return nil, err
		} else if first == nil {
			absent = true
			if err = c.Env.Cache.PutValue(ctx, c.dashboardAbsent(), true, cacheFor); err != nil {
				return nil, err
			}
		}
	}
	bundles := make([]*apiwrite.Map, len(keys))
	for i, key := range keys {
		if absent {
			break
		}
		if bundles[i], err = c.bundle(ctx, "app", key); err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			absent = true
			if err = c.Env.Cache.PutValue(ctx, c.dashboardAbsent(), true, cacheFor); err != nil {
				return nil, err
			}
		}
	}
	attributed := false
	for i, key := range keys {
		if bundles[i] == nil {
			if bundles[i], err = c.single(ctx, key, !attributed); err != nil {
				return nil, err
			}
		}
		attributed = attributed || bundles[i].Get("attribution") != nil
	}
	return c.captures(bundles...)
}

const appsURL = base + "/traffic/apps"

// keys is resourceKeys(): the compose services and previews of the resource have their own keys.
func (c *Client) keys(ctx context.Context) []string {
	var keys []string
	if recorded, err := c.read(ctx, appsURL); err == nil {
		list, _ := recorded.([]any)
		for _, item := range list {
			key, ok := item.(string)
			if ok && safeKey.MatchString(key) && (key == c.UUID || strings.HasPrefix(key, c.UUID+"-")) && !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	slices.Sort(keys)
	if keys == nil {
		return []string{c.UUID}
	}
	return keys
}

func (c *Client) dashboardURL(scope, key string) string {
	return fmt.Sprintf("%s/%s/%s/traffic/dashboard?from=%s&to=%s&range=%s&paths_limit=%d&breakdown_limit=%d", base, scope, key, c.from, c.to, c.Range, rowLimit, rowLimit)
}

func (c *Client) bundle(ctx context.Context, scope, key string) (*apiwrite.Map, error) {
	body, err := c.read(ctx, c.dashboardURL(scope, key))
	if err != nil {
		return nil, err
	}
	bundle, ok := body.(*apiwrite.Map)
	if !ok || !bundle.Has("overview") {
		return nil, errors.New("sentineltraffic: no dashboard")
	}
	return bundle, nil
}

// single reads each part of a dashboard on its own, for a Sentinel without this route.
func (c *Client) single(ctx context.Context, key string, attribution bool) (*apiwrite.Map, error) {
	bundle, err := c.parts(ctx, fmt.Sprintf("%s/app/%s/traffic/", base, key), attribution)
	if err != nil {
		return nil, err
	}
	return bundle, nil
}

// parts gives what it read before an error too, because a page still shows it.
func (c *Client) parts(ctx context.Context, prefix string, attribution bool) (*apiwrite.Map, error) {
	window := "from=" + c.from + "&to=" + c.to
	bundle, breakdowns := apiwrite.M(), apiwrite.M()
	bundle.Set("breakdowns", breakdowns)
	read := func(into *apiwrite.Map, name, url string) (err error) {
		var body any
		if body, err = c.read(ctx, url); err == nil {
			into.Set(name, body)
		}
		return err
	}
	if err := read(bundle, "overview", prefix+"overview?"+window); err != nil {
		return bundle, err
	}
	if err := read(bundle, "paths", fmt.Sprintf("%spaths?%s&limit=%d", prefix, window, rowLimit)); err != nil {
		return bundle, err
	}
	for _, dimension := range dimensions {
		if !c.reads(dimension) {
			continue
		}
		if err := read(breakdowns, dimension, fmt.Sprintf("%sbreakdown/%s?%s&limit=%d", prefix, dimension, window, rowLimit)); err != nil {
			return bundle, err
		}
	}
	if attribution {
		body, err := c.read(ctx, base+"/traffic/attribution")
		if err != nil {
			return bundle, err
		}
		object, _ := body.(*apiwrite.Map)
		bundle.Set("attribution", object.Get("attribution"))
	}
	return bundle, read(bundle, "series", prefix+"series?range="+c.Range)
}

func (c *Client) reads(dimension string) bool {
	if !c.Sensitive && (dimension == "ip" || dimension == "useragent") {
		return false
	}
	return c.IPMode != "off" || dimension != "ip" && dimension != "city"
}

func (c *Client) captures(bundles ...*apiwrite.Map) ([]apimetrics.Capture, error) {
	out := make([]apimetrics.Capture, len(bundles))
	for i, bundle := range bundles {
		clean := apiwrite.M()
		for _, name := range []string{"overview", "series", "paths", "breakdowns", "attribution"} {
			// An empty PHP array is a list, also where Sentinel sends an object.
			value := bundle.Get(name)
			if list, ok := value.([]any); ok && len(list) == 0 {
				value = nil
			}
			if object, ok := value.(*apiwrite.Map); ok && object.Len() == 0 {
				value = nil
			}
			clean.Set(name, value)
		}
		raw, err := apiwrite.Encode(clean)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &out[i]); err != nil {
			return nil, errors.New("sentineltraffic: an answer has other fields")
		}
		out[i].IPMode = c.IPMode
	}
	return out, nil
}

func (c *Client) cacheKey(url string) string {
	return fmt.Sprintf("traffic:%s:%x", c.Server.UUID, md5.Sum([]byte(url)))
}

func (c *Client) read(ctx context.Context, url string) (any, error) {
	cached, err := c.Env.Cache.GetValue(ctx, c.cacheKey(url))
	if err != nil {
		return nil, err
	}
	if cached != nil {
		text, _ := cached.Str()
		return apiwrite.Decode([]byte(text))
	}
	text, err := c.fetch(ctx, "docker exec -i coolify-sentinel ", "", url)
	if err != nil {
		return nil, err
	}
	body, err := guard(text)
	if err != nil {
		return nil, err
	}
	return body, c.Env.Cache.PutValue(ctx, c.cacheKey(url), text, cacheFor)
}

func guard(text string) (any, error) {
	body, err := apiwrite.Decode([]byte(text))
	if err == nil {
		switch v := body.(type) {
		case []any:
			return v, nil
		case *apiwrite.Map:
			if !v.Has("error") {
				return v, nil
			}
			if text, ok := v.Get("error").(string); ok {
				return nil, Problem(text)
			}
			return nil, Problem("Traffic analytics request failed.")
		}
	}
	return nil, Problem("Traffic analytics returned an invalid response.")
}

// warm reads several addresses with one connection. An answer that fails is read again on its own.
func (c *Client) warm(ctx context.Context, urls []string) error {
	var missing []string
	for _, url := range urls {
		if cached, err := c.Env.Cache.GetValue(ctx, c.cacheKey(url)); err != nil {
			return err
		} else if cached == nil {
			missing = append(missing, url)
		}
	}
	if missing == nil {
		return nil
	}
	text, err := c.fetch(ctx, "docker exec -i coolify-sentinel sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n", "\nCOOLIFY_SENTINEL_SCRIPT", missing...)
	if err != nil {
		return ctx.Err()
	}
	bodies := strings.Split(text, "\x1e")
	for i, url := range missing[:min(len(missing), len(bodies))] {
		if _, err := guard(bodies[i]); err == nil {
			if err = c.Env.Cache.PutValue(ctx, c.cacheKey(url), bodies[i], cacheFor); err != nil {
				return err
			}
		}
	}
	return nil
}

// fetch runs one command on the server. A server that failed is not asked again for a minute.
func (c *Client) fetch(ctx context.Context, before, after string, urls ...string) (string, error) {
	unavailable := "traffic:unavailable:" + c.Server.UUID
	down, err := c.flag(ctx, unavailable)
	if err != nil {
		return "", err
	}
	if down {
		return "", Problem("Traffic analytics is temporarily unavailable on this server.")
	}
	if !c.Env.Functional(c.Server) {
		return "", Problem("Server is not reachable.")
	}
	token, err := c.Env.SentinelToken(ctx, c.Server)
	if err != nil {
		return "", err
	}
	// The token goes to curl on stdin, so it is not a process argument.
	var command string
	if after == "" {
		command = before + fmt.Sprintf(curl, "sS", urls[0], token)
	} else {
		requests := make([]string, len(urls))
		for i, url := range urls {
			requests[i] = fmt.Sprintf(curl, "s", url, token) + "\nprintf '\\036'"
		}
		command = before + strings.Join(requests, "\n") + after
	}
	out, err := c.Env.Remote.Run(ctx, c.Server.Server, []string{command}, remote.Opts{Timeout: fetchTimeout, MaxAttempts: 1})
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.Join(err, c.Env.Cache.PutValue(ctx, unavailable, true, cacheFor))
	}
	return strings.ToValidUTF8(out.Text, "?"), nil
}
