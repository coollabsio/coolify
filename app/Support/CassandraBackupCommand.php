<?php

namespace App\Support;

final class CassandraBackupCommand
{
    /**
     * Selects every keyspace that is not a system keyspace. It is not a valid keyspace name,
     * so a keyspace named `all` can still be backed up alone.
     */
    public const ALL_KEYSPACES = '*';

    private const CONTAINER_BACKUP_ROOT = '/tmp/coolify-cassandra-backup';

    /** Cassandra keyspace names: letters, digits, and underscores, at most 48 characters. */
    private const KEYSPACE_PATTERN = '/^[A-Za-z0-9_]{1,48}$/';

    /**
     * Writes the schema with cqlsh, takes a `nodetool snapshot`, and links the snapshot directory of each
     * table as `data/<keyspace>/<table>`. tar then follows the links, so the SSTables are not copied
     * twice. The system keyspaces are left out by their exact names, so a user keyspace such as
     * `system_orders` stays in the backup. The schema is written again after the snapshot, and the
     * backup fails when it changed, because the snapshot can then have tables that schema.cql does not
     * create. The credentials come from the container environment, so they do not show in the process
     * list of the host. For non-root SSH users, the sudo parser splits commands by line and adds sudo
     * after `|`, `||`, and `$(`, also inside quotes, so the script is one line without these operators.
     */
    private const SNAPSHOT_SCRIPT = 'set -eu; work="$1"; tag="$2"; shift 2; '
        .'mkdir -p "$work/data"; '
        .'cq() { cqlsh -u "$CASSANDRA_USER" -p "$CASSANDRA_PASSWORD" "$@"; }; '
        .'dump() { if [ "$#" -eq 0 ]; then cq -e "DESC SCHEMA"; else for ks in "$@"; do cq -e "DESC KEYSPACE \\"$ks\\""; done; fi; }; '
        .'dump "$@" > "$work/schema.cql"; '
        .'if [ "$#" -eq 0 ]; then nodetool snapshot -t "$tag"; else nodetool snapshot -t "$tag" -- "$@"; fi; '
        .'dump "$@" > "$work/schema.after.cql"; '
        .'if ! cmp -s "$work/schema.cql" "$work/schema.after.cql"; then echo "The schema changed while the snapshot was taken. Nothing was backed up. The next backup takes a new snapshot." >&2; exit 1; fi; '
        .'rm -f "$work/schema.after.cql"; '
        .'for snap in /var/lib/cassandra/data/*/*/snapshots/"$tag"; do if [ -d "$snap" ]; then '
        .'table_dir="${snap%/snapshots/*}"; table="${table_dir##*/}"; ks_dir="${table_dir%/*}"; ks="${ks_dir##*/}"; '
        .'case "$ks" in system|system_schema|system_auth|system_distributed|system_traces|system_views|system_virtual_schema|system_cluster_metadata|system_accord|system_accord_debug) ;; *) mkdir -p "$work/data/$ks"; ln -s "$snap" "$work/data/$ks/${table%-*}";; esac; '
        .'fi; done';

    /**
     * @param  string  $keyspace  One keyspace, or {@see self::ALL_KEYSPACES}.
     * @return array<int, string>
     */
    public static function make(
        string $containerName,
        string $keyspace,
        string $archiveName,
        string $backupDirectory,
    ): array {
        validateFilenameSafe($archiveName, 'Cassandra backup archive');
        $keyspaces = $keyspace === self::ALL_KEYSPACES ? [] : [self::validKeyspace($keyspace)];

        $backupDirectory = rtrim($backupDirectory, '/');
        $workDir = self::workDir($archiveName);
        $containerArchivePath = self::containerArchivePath($archiveName);
        $exec = 'docker exec '.escapeshellarg($containerName);
        $scriptArguments = implode(' ', array_map('escapeshellarg', [$workDir, self::tag($archiveName), ...$keyspaces]));

        return [
            'mkdir -p '.escapeshellarg($backupDirectory),
            self::cleanup($containerName, $archiveName),
            $exec.' bash -c '.escapeshellarg(self::SNAPSHOT_SCRIPT).' bash '.$scriptArguments,
            $exec.' tar -czhf '.escapeshellarg($containerArchivePath).' -C '.escapeshellarg(self::CONTAINER_BACKUP_ROOT).' '.escapeshellarg(basename($workDir)),
            'docker cp '.escapeshellarg($containerName.':'.$containerArchivePath).' '.escapeshellarg($backupDirectory.'/'.$archiveName),
        ];
    }

    /**
     * Removes the work directory, the archive, and the snapshot inside the container.
     */
    public static function cleanup(string $containerName, string $archiveName): string
    {
        validateFilenameSafe($archiveName, 'Cassandra backup archive');
        $script = 'rm -rf "$1" "$2"; nodetool clearsnapshot -t "$3" > /dev/null 2>&1; true';

        return 'docker exec '.escapeshellarg($containerName).' sh -c '.escapeshellarg($script).' sh '
            .implode(' ', array_map('escapeshellarg', [self::workDir($archiveName), self::containerArchivePath($archiveName), self::tag($archiveName)]));
    }

    private static function validKeyspace(string $keyspace): string
    {
        if (! preg_match(self::KEYSPACE_PATTERN, $keyspace)) {
            throw new \InvalidArgumentException("Invalid Cassandra keyspace name: {$keyspace}");
        }

        return $keyspace;
    }

    private static function tag(string $archiveName): string
    {
        return preg_replace('/\.tar\.gz$/', '', $archiveName);
    }

    private static function workDir(string $archiveName): string
    {
        return self::CONTAINER_BACKUP_ROOT.'/'.self::tag($archiveName);
    }

    private static function containerArchivePath(string $archiveName): string
    {
        return self::CONTAINER_BACKUP_ROOT.'/'.$archiveName;
    }
}
