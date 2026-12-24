package ops

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sentinelreport"
)

func init() {
	live.Register("CheckTraefikVersionJob", checkTraefikVersions, live.Options{Tries: 3})
	live.Register("CheckTraefikVersionForServerJob", checkTraefikVersion, live.Options{Tries: 3, Timeout: time.Minute})
}

// checkTraefikVersions starts one check for each server with a Traefik proxy.
func checkTraefikVersions(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := u.Tx.ExecContext(ctx, `UPDATE servers SET detected_traefik_version=NULL, traefik_outdated_info=NULL, updated_at=$1
 WHERE (proxy IS NULL OR proxy->>'type'<>'TRAEFIK') AND (detected_traefik_version IS NOT NULL OR traefik_outdated_info IS NOT NULL) AND deleted_at IS NULL`, u.Now().Format(time.DateTime))
		if err != nil {
			return err
		}
		versions, err := sentinelreport.TraefikVersions(ctx, envOf(d))
		if err != nil || versions.Len() == 0 {
			return err
		}
		rows, err := u.Tx.QueryContext(ctx, `SELECT id FROM servers s WHERE proxy->>'type'='TRAEFIK' AND deleted_at IS NULL
 AND EXISTS (SELECT 1 FROM server_settings WHERE server_id=s.id AND is_reachable) AND EXISTS (SELECT 1 FROM server_settings WHERE server_id=s.id AND is_usable) ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			u.Dispatch(handoff.Job{Class: `App\Jobs\CheckTraefikVersionForServerJob`, Args: handoff.Args{"server": handoff.Model("Server", id), "traefikVersions": versions}})
		}
		return rows.Err()
	})
}

var (
	labelVersion   = regexp.MustCompile(`\d+\.\d+\.\d+`)
	imageVersion   = regexp.MustCompile(`(?i)traefik:(v?\d+\.\d+(?:\.\d+)?|latest)`)
	traefikRelease = regexp.MustCompile(`^(\d+\.\d+)\.\d+$`)
)

// checkTraefikVersion reads the version of the running proxy and tells the team once about each newer one.
func checkTraefikVersion(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ TraefikVersions json.RawMessage }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	decoded, err := apiwrite.Decode(args.TraefikVersions)
	if err != nil {
		return err
	}
	versions, _ := decoded.(*apiwrite.Map)
	_, state, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		records, err := u.ListTrashed("server", "id", "id=$1", state.ID)
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return live.ErrMissingModel
		}
		server := records[0]
		previous, _ := server.Get("traefik_outdated_info").(*apiwrite.Map)
		save := func(pairs ...any) error {
			if err := server.Fill(apiwrite.M(pairs...)); err != nil {
				return err
			}
			if err := u.Save(server); err != nil {
				return err
			}
			return u.Commit()
		}
		if err := save("detected_traefik_version", nil, "traefik_outdated_info", nil); err != nil {
			return err
		}
		proxy := apiwrite.ServerProxy(server)
		if proxy.Get("type") != "TRAEFIK" || proxy.Get("status") != "running" {
			return nil
		}
		run := func(command string, timeout time.Duration) (string, error) {
			output, err := d.Remote.Run(ctx, state.Server, []string{command}, remote.Opts{IgnoreErrors: true, Timeout: timeout})
			return phpvalue.Trim(output.Text), err
		}
		current, err := runningTraefikVersion(run)
		if err != nil {
			return err
		}
		var detected any
		if current != "" {
			detected = current
		}
		if err := save("detected_traefik_version", detected); err != nil {
			return err
		}
		done := func() error {
			u.Dispatch(handoff.Job{Class: `App\Events\ProxyStatusChangedUI`, Args: handoff.Args{"teamId": server.Raw("team_id")}})
			return nil
		}
		if current == "" {
			return done()
		}
		image, err := run("timeout -k 5s 20s docker inspect coolify-proxy --format '{{.Config.Image}}' 2>/dev/null", 30*time.Second)
		if err != nil {
			return err
		}
		current = strings.TrimLeft(current, "v")
		release := traefikRelease.FindStringSubmatch(current)
		if image == "" || image == "0" || strings.Contains(strings.ToLower(image), ":latest") || release == nil {
			return done()
		}
		info := outdatedTraefik(versions, current, release[1])
		if info == nil {
			return done()
		}
		info.Set("checked_at", u.Now().Format("2006-01-02T15:04:05+00:00"))
		if err := server.Set("traefik_outdated_info", info); err != nil {
			return err
		}
		if err := u.Save(server); err != nil {
			return err
		}
		key := "latest"
		if info.Has("upgrade_target") {
			key = "upgrade_target"
		}
		if previous.Get("type") == info.Get("type") && previous.Get(key) == info.Get(key) {
			return done()
		}
		found, err := u.Exists("teams WHERE id=$1", server.Raw("team_id"))
		if err != nil {
			return err
		}
		if !found {
			return done()
		}
		u.Dispatch(handoff.Job{Class: handoff.Notifications + `Server\TraefikVersionOutdated`, Args: handoff.Args{
			"notifiable": handoff.Model("Team", state.TeamID),
			"servers":    []any{map[string]any{"model": "Server", "id": state.ID, "outdatedInfo": info}},
		}})
		return done()
	})
}

// runningTraefikVersion is getTraefikVersionFromDockerCompose(): the version of the program, of the image label or of
// the image tag.
func runningTraefikVersion(run func(string, time.Duration) (string, error)) (string, error) {
	filled := func(text string) bool { return text != "" && text != "0" }
	version, err := run(`timeout -k 5s 20s docker exec coolify-proxy traefik version 2>/dev/null | grep -oP 'Version:\s+\K\d+\.\d+\.\d+'`, 30*time.Second)
	if err != nil || filled(version) {
		return version, err
	}
	label, err := run(`docker inspect coolify-proxy --format '{{index .Config.Labels "org.opencontainers.image.version"}}' 2>/dev/null`, 0)
	if err != nil {
		return "", err
	}
	if version := labelVersion.FindString(label); version != "" {
		return version, nil
	}
	image, err := run("docker inspect coolify-proxy --format '{{.Config.Image}}' 2>/dev/null", 0)
	if match := imageVersion.FindStringSubmatch(image); err == nil && match != nil {
		return match[1], nil
	}
	return "", err
}

// outdatedTraefik describes the newest version of a newer release line, or else a newer version of the same line.
func outdatedTraefik(versions *apiwrite.Map, current, line string) *apiwrite.Map {
	target, newest := "", ""
	for _, name := range versions.Keys() {
		version := apiwrite.String(versions.Get(name))
		if branch := strings.TrimLeft(name, "v"); phpvalue.CompareVersions(branch, line) > 0 && (newest == "" || phpvalue.CompareVersions(version, newest) > 0) {
			target, newest = branch, version
		}
	}
	if newest != "" {
		return apiwrite.M("current", current, "latest", strings.TrimLeft(newest, "v"), "type", "minor_upgrade", "upgrade_target", "v"+target)
	}
	latest := strings.TrimLeft(apiwrite.String(versions.Get("v"+line)), "v")
	if latest != "" && phpvalue.CompareVersions(current, latest) < 0 {
		return apiwrite.M("current", current, "latest", latest, "type", "patch_update")
	}
	return nil
}
