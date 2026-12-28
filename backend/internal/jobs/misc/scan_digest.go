package misc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/vulnerabilities"
	"app/models"
)

const (
	endingIgnoreDays = 7
	failedDaysToTell = 2
	digestTime       = time.Hour
	iso8601          = "2006-01-02T15:04:05-07:00"
)

func init() {
	live.Register("ImageScanAlertCheckJob", imageScanAlertCheckJob, live.Options{
		Tries: 3, Backoff: []time.Duration{time.Minute, 5 * time.Minute},
		Unique: &live.Unique{For: 2 * time.Hour, ID: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
			var args alertCheck
			err := json.Unmarshal(raw, &args)
			return itoa(args.Scan) + ":" + args.ScannedAt, err
		}},
	})
	live.Register("ImageScanDigestJob", imageScanDigestJob, live.Options{
		Tries: 1, Timeout: digestTime,
		Unique: &live.Unique{For: digestTime, ID: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
			team, err := digestTeam(raw)
			return itoa(team), err
		}},
	})
}

type alertCheck struct {
	Scan      int64  `json:"scanId"`
	ScannedAt string `json:"scannedAt"`
}

// imageScanAlertCheckJob sends an alert that waited too long for the version check of its scan.
func imageScanAlertCheckJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args alertCheck
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		return vulnerabilities.AfterScan(u, args.Scan, vulnerabilities.ScanEvent{CandidateCheck: true})
	})
}

func digestTeam(raw json.RawMessage) (int64, error) {
	var args struct {
		Team handoff.ModelRef `json:"team"`
	}
	err := json.Unmarshal(raw, &args)
	return args.Team.ID, err
}

func imageScanDigestJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	team, err := digestTeam(raw)
	if err != nil {
		return err
	}
	var base string
	var found []vulnerabilities.DigestResource
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		known, err := models.Load[models.Team](u.Ctx, "id=$1", team)
		if err != nil {
			return err
		}
		settings, err := models.Load[models.InstanceSettings](u.Ctx, "id=0")
		if err != nil {
			return err
		}
		if known == nil || settings == nil {
			return live.ErrMissingModel
		}
		base = notify.BaseURL(settings)
		found, err = vulnerabilities.DigestResources(u, team)
		return err
	}); err != nil {
		return err
	}
	var entries []*vulnerabilities.DigestEntry
	var marks []vulnerabilities.DigestMark
	for _, r := range found {
		// One resource with a problem does not stop the digest.
		if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			entry, covered, err := r.Entry(u, base)
			if err != nil {
				return err
			}
			marks = append(marks, covered...)
			if entry != nil {
				entries = append(entries, entry)
			}
			return nil
		}); ctx.Err() != nil {
			return ctx.Err()
		} else if err != nil {
			warn("a resource is not in the image scan digest of team %d: %v", team, err)
		}
	}
	ignores, err := endingIgnores(ctx, d, team)
	if err != nil {
		return err
	}
	servers, err := failingServers(ctx, d, team)
	if err != nil {
		return err
	}
	if len(entries)+len(ignores)+len(servers) > 0 {
		ignoreRows, serverRows := []any{}, []any{}
		for _, i := range ignores {
			ignoreRows = append(ignoreRows, i.row)
		}
		for _, s := range servers {
			serverRows = append(serverRows, apiwrite.M("name", s.name, "url", strings.TrimRight(base, "/")+"/server/"+s.uuid))
		}
		if err := d.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\ImageScan\VulnerabilityDigest`, Args: handoff.Args{"notifiable": handoff.Model("Team", team),
			"digest": apiwrite.M("resources", vulnerabilities.SortDigest(entries), "ignores", ignoreRows, "servers", serverRows)}}); err != nil {
			return err
		}
		cache := environment(d).Cache
		for _, i := range ignores {
			if err := cache.Put(ctx, i.key(), i.ends.Format(iso8601), i.ends.AddDate(0, 0, 1).Sub(d.Now())); err != nil {
				return err
			}
		}
		for _, s := range servers {
			if err := imagescan.MarkFailureTold(ctx, cache, s.id); err != nil {
				return err
			}
		}
	}
	for _, mark := range marks {
		if err := d.Write.InTx(ctx, mark.Apply); ctx.Err() != nil {
			return ctx.Err()
		} else if err != nil {
			warn("cannot store what the image scan digest of team %d covered: %v", team, err)
		}
	}
	return nil
}

type endingIgnore struct {
	id   int64
	ends time.Time
	row  *apiwrite.Map
}

func (i endingIgnore) key() string { return "image-scan-digest:ignore:" + itoa(i.id) }

// endingIgnores are the ignores that end soon and that no digest named with this date.
func endingIgnores(ctx context.Context, d *live.Deps, team int64) (list []endingIgnore, err error) {
	cache, now := environment(d).Cache, d.Now().UTC()
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := u.Tx.QueryContext(ctx, `SELECT id,resource_type,resource_id,vulnerability_id,package,expires_at FROM image_scan_ignores
 WHERE team_id=$1 AND expires_at>$2 AND expires_at<=$3 ORDER BY expires_at,id`, team, now.Format(time.DateTime), now.AddDate(0, 0, endingIgnoreDays).Format(time.DateTime))
		if err != nil {
			return err
		}
		type owner struct {
			model sql.NullString
			id    sql.NullInt64
		}
		var owners []owner
		for rows.Next() {
			var i endingIgnore
			var o owner
			var vulnerability, name sql.NullString
			if err := rows.Scan(&i.id, &o.model, &o.id, &vulnerability, &name, &i.ends); err != nil {
				rows.Close()
				return err
			}
			i.ends = i.ends.UTC()
			i.row = apiwrite.M("resource", nil, "id", orNil(vulnerability), "package", orNil(name), "expires_at", i.ends.Format(time.DateOnly))
			list, owners = append(list, i), append(owners, o)
		}
		if err := cmp.Or(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for n, o := range owners {
			if !o.id.Valid {
				continue
			}
			name, err := vulnerabilities.PageName(u, o.model.String, o.id.Int64)
			if err != nil {
				return err
			}
			list[n].row.Set("resource", name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var fresh []endingIgnore
	for _, i := range list {
		told, _, err := cache.Get(ctx, i.key())
		if err != nil {
			return nil, err
		}
		if told != i.ends.Format(iso8601) {
			fresh = append(fresh, i)
		}
	}
	return fresh, nil
}

func orNil(text sql.NullString) any {
	if !text.Valid {
		return nil
	}
	return text.String
}

type failingServer struct {
	id         int64
	uuid, name string
}

// failingServers are the servers whose daily scan failed for some days, once until it works again.
func failingServers(ctx context.Context, d *live.Deps, team int64) (list []failingServer, err error) {
	rows, err := d.DB.QueryContext(ctx, `SELECT s.id,s.uuid,s.name FROM servers s JOIN server_settings t ON t.server_id=s.id WHERE s.team_id=$1 AND s.deleted_at IS NULL
 AND t.is_image_scan_enabled AND s.server_metadata::jsonb #>> '{transfer,status}' IS DISTINCT FROM 'transferred' ORDER BY s.id`, team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cache := environment(d).Cache
	for rows.Next() {
		var s failingServer
		if err := rows.Scan(&s.id, &s.uuid, &s.name); err != nil {
			return nil, err
		}
		days, told, err := imagescan.FailedDays(ctx, cache, s.id)
		if err != nil {
			return nil, err
		}
		if days >= failedDaysToTell && !told {
			list = append(list, s)
		}
	}
	return list, rows.Err()
}
