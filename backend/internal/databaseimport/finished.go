package databaseimport

import (
	"context"
	_ "embed"
	"errors"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"

	"github.com/redis/go-redis/v9"
)

// The script stops a restore that still runs in the database container. CleanupDatabaseImport explains it.
//
//go:embed scripts/stop_restore.sh
var stopRestore string

const cleanupClaim = 7 * 24 * time.Hour // DatabaseImportCleanup::CLAIM_TTL_SECONDS

// Finished is the listener CleanupDatabaseImport: it deletes the helper container and the temporary files of an import, and
// stops its restore when the import was given up. The normal end and a stop can both ask for it, so only the first one runs.
func Finished(ctx context.Context, d *live.Deps, data *apiwrite.Map) error {
	operation, _ := data.Get("operationUuid").(string)
	known := uuidPattern.MatchString(operation)
	locks, _ := d.Queue.Redis.(*redis.Client)
	cache := remote.RedisCache{Values: d.Redis, Locks: locks, Prefix: d.CachePrefix}
	key := "database-import-cleanup:" + operation
	if known {
		if first, err := cache.Add(ctx, key, "1", cleanupClaim); err != nil || !first {
			return err
		}
	}
	err := cleanUp(ctx, d, data, operation, known)
	if err != nil && known {
		return errors.Join(err, cache.Forget(context.WithoutCancel(ctx), key))
	}
	return err
}

func cleanUp(ctx context.Context, d *live.Deps, data *apiwrite.Map, operation string, known bool) error {
	stop := known && data.Get("stopRestore") == true
	if commands := cleanupCommands(data, stop, operation); len(commands) > 0 && data.Get("serverId") != nil {
		server, err := remote.LoadServer(ctx, d.DB, apiwrite.Int(data.Get("serverId")))
		if err == nil {
			_, err = d.Remote.Run(ctx, server, commands, remote.Opts{})
		}
		if err != nil && !errors.Is(err, remote.ErrServerNotFound) {
			return err
		}
	}
	// The restore helper does not read the uploaded file any more.
	if team, ok := data.Get("uploadTeamId").(int64); ok {
		upload, err := findUpload(team, apiwrite.String(data.Get("uploadId")))
		if err != nil {
			return err
		}
		if upload != nil {
			root, err := os.OpenRoot(storage())
			if err != nil {
				return err
			}
			defer root.Close()
			upload.Discard(ctx, d, root)
		}
	}
	if !stop {
		return nil
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error { return databaseops.FinishStop(u, operation) })
}

func cleanupCommands(data *apiwrite.Map, stop bool, operation string) (commands []string) {
	text := func(key string) string { return apiwrite.String(data.Get(key)) }
	container := text("container")
	if !apiwrite.Blank(data.Get("container")) && stop {
		commands = append(commands, "docker exec "+remote.Quote(container)+" sh -c "+remote.Quote(stopRestoreScript(operation))+" 2>/dev/null || true")
	}
	if !apiwrite.Blank(data.Get("containerName")) {
		commands = append(commands, "docker rm -f "+remote.Quote(text("containerName"))+" 2>/dev/null || true")
	}
	for _, key := range []string{"serverTmpPath", "credentialTmpPath"} {
		if isTemporary(text(key)) {
			commands = append(commands, "rm -f "+remote.Quote(text(key))+" 2>/dev/null || true")
		}
	}
	if apiwrite.Blank(data.Get("container")) {
		return commands
	}
	for _, key := range []string{"containerTmpPath", "scriptPath"} {
		if isTemporary(text(key)) {
			commands = append(commands, "docker exec "+remote.Quote(container)+" rm -f "+remote.Quote(text(key))+" 2>/dev/null || true")
		}
	}
	return commands
}

func stopRestoreScript(operation string) string {
	const rounds, termRounds = 30, 10
	all := make([]string, rounds)
	for i := range all {
		all[i] = strconv.Itoa(i + 1)
	}
	return strings.NewReplacer("__OPERATION_PATH__", remote.Quote("/tmp/restore_"+operation), "__ROUNDS__", strings.Join(all, " "),
		"__TERM_ROUNDS__", strconv.Itoa(termRounds)).Replace(strings.TrimSuffix(stopRestore, "\n"))
}

// isTemporary is isSafeTmpPath(): a path below /tmp, also after URL decoding.
func isTemporary(file string) bool {
	decoded, err := url.QueryUnescape(file)
	return err == nil && phpvalue.Trim(file) != "" && strings.HasPrefix(decoded, "/tmp/") && !strings.Contains(decoded, "..") &&
		!strings.Contains(decoded, "\x00") && strings.HasPrefix(path.Clean(decoded), "/tmp/")
}
