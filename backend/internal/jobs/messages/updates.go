package messages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/instanceupdate"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/remote"
)

func init() {
	live.Register("CheckForUpdatesJob", func(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
		args := struct{ CdnTries int }{3}
		if err := json.Unmarshal(raw, &args); err != nil {
			return live.Fail(err)
		}
		return instanceupdate.Check(ctx, d, args.CdnTries)
	})
	live.Register("CheckHelperImageJob", func(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
		versions, err := instanceupdate.Load(ctx, d)
		if err != nil {
			return err
		}
		return instanceupdate.UpdateHelper(ctx, d, versions)
	})
	live.Register("UpdateCoolifyJob", func(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
		return instanceupdate.Run(ctx, d)
	}, live.Options{Timeout: 10 * time.Minute})
	live.Register("PullChangelog", func(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
		if err := pullChangelog(ctx, d); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("messages: cannot load the changelog: %v", err)
		}
		return nil
	}, live.Options{Timeout: 30 * time.Second})
	live.Register("PullTemplatesFromCDN", func(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
		if err := pullTemplates(ctx, d); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("messages: cannot load the service templates: %v", err)
		}
		return nil
	}, live.Options{Timeout: time.Minute})
}

func pullTemplates(ctx context.Context, d *live.Deps) error {
	url := composestore.TemplatesURL(d.Instance.Version)
	if url == "" {
		return nil
	}
	response, err := d.HTTP.Do(ctx, outbound.Request{Method: http.MethodGet, URL: url, Timeout: time.Minute, ConnectTimeout: 10 * time.Second,
		Retry: outbound.Retry{Times: 3, Delay: func(int, error) time.Duration { return time.Second }}})
	if err != nil {
		return err
	}
	if response.Status < 200 || response.Status >= 300 {
		return fmt.Errorf("status %d", response.Status)
	}
	stored, err := composestore.StoreTemplates(ctx, remote.RedisCache{Values: d.Redis, Prefix: d.CachePrefix}, d.Instance.Root, d.Instance.Version, response.Body, d.Now())
	if err == nil && !stored {
		err = errors.New("the bundle is not valid")
	}
	return err
}

const isoMicroseconds = "2006-01-02T15:04:05.000000Z"

// pullChangelog stores the last ten releases by month.
func pullChangelog(ctx context.Context, d *live.Deps) error {
	url, found := os.LookupEnv("RELEASES_URL")
	if !found {
		url = "https://cdn.coollabs.io/coolify/releases.json"
	}
	response, err := d.HTTP.Do(ctx, outbound.Request{Method: http.MethodGet, URL: url, Timeout: 30 * time.Second,
		Retry: outbound.Retry{Times: 3, Delay: func(int, error) time.Duration { return time.Second }}})
	if err != nil {
		return err
	}
	if response.Status < 200 || response.Status >= 300 {
		return fmt.Errorf("status %d", response.Status)
	}
	var releases []struct {
		Draft     *bool  `json:"draft"`
		Tag       string `json:"tag_name"`
		Name      string `json:"name"`
		Body      string `json:"body"`
		Published string `json:"published_at"`
	}
	if err := json.Unmarshal(response.Body, &releases); err != nil {
		return errors.New("the list of releases is not valid")
	}
	type entry struct {
		at   time.Time
		data *apiwrite.Map
	}
	months := map[string][]entry{}
	for _, release := range releases[:min(10, len(releases))] {
		if release.Draft == nil {
			return errors.New("a release has no draft field")
		}
		if *release.Draft {
			continue
		}
		at, err := time.Parse(time.RFC3339, release.Published)
		if err != nil {
			return errors.New("a release has no valid date")
		}
		at = at.UTC()
		month := at.Format("2006-01")
		months[month] = append(months[month], entry{at, apiwrite.M("tag_name", release.Tag, "title", filled(release.Name, release.Tag),
			"content", filled(release.Body, "No release notes available."), "published_at", at.Format(isoMicroseconds))})
	}
	directory := filepath.Join(d.Instance.Root, "changelogs")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	for month, entries := range months {
		slices.SortStableFunc(entries, func(a, b entry) int { return int(b.at.Unix() - a.at.Unix()) })
		list := []any{}
		for _, e := range entries {
			list = append(list, e.data)
		}
		raw, err := apiwrite.Encode(apiwrite.M("entries", list, "last_updated", d.Now().UTC().Format(isoMicroseconds)))
		if err != nil {
			return err
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, raw, "", "    "); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(directory, month+".json"), bytes.ReplaceAll(pretty.Bytes(), []byte(`\/`), []byte("/")), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// filled is the ?: operator.
func filled(text, fallback string) string {
	if text == "" || text == "0" {
		return fallback
	}
	return text
}
