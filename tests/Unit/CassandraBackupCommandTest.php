<?php

use App\Models\Server;
use App\Support\CassandraBackupCommand;
use Illuminate\Filesystem\Filesystem;

const CASSANDRA_TEST_ARCHIVE = 'cassandra-backup-1-uuid.tar.gz';

function cassandraBackupCommands(string $keyspace = CassandraBackupCommand::ALL_KEYSPACES): array
{
    return CassandraBackupCommand::make(
        containerName: 'cassandra-uuid',
        keyspace: $keyspace,
        archiveName: CASSANDRA_TEST_ARCHIVE,
        backupDirectory: '/data/coolify/backups/cassandra/',
    );
}

/**
 * Runs the backup commands against stubs. The `docker` stub runs each container command on this host:
 * it maps the Cassandra data directory and the backup work directory of the container to temporary
 * directories, and copies files out with `cp`. The container has cqlsh and nodetool stubs and a `sudo`
 * that fails, because the Cassandra image has no sudo. With `$schemaChangesDuringSnapshot`, the nodetool
 * stub creates a table, so cqlsh describes a different schema after the snapshot.
 *
 * @return array{exit: int, output: string, calls: list<string>, archive: list<string>, links: array<string, string>}
 */
function runCassandraBackup(array $commands, bool $nonRootUser, bool $withSnapshot = true, bool $schemaChangesDuringSnapshot = false): array
{
    $dir = sys_get_temp_dir().'/coolify-cassandra-test-'.bin2hex(random_bytes(8));
    $data = $dir.'/data';
    $work = $dir.'/work';
    $host = $dir.'/host';
    $container = $dir.'/container';
    $log = $dir.'/calls.log';

    try {
        foreach ([$work, $host, $container, $dir.'/backups'] as $path) {
            mkdir($path, 0777, true);
        }
        if ($withSnapshot) {
            $snapshot = $data.'/shop/orders-5a1b2c3d/snapshots/cassandra-backup-1-uuid';
            mkdir($snapshot, 0777, true);
            file_put_contents($snapshot.'/nb-1-big-Data.db', 'sstable');
            mkdir($data.'/system/local-7d8e9f/snapshots/cassandra-backup-1-uuid', 0777, true);
            file_put_contents($data.'/system/local-7d8e9f/snapshots/cassandra-backup-1-uuid/nb-1-big-Data.db', 'system');
            mkdir($data.'/system_auth/roles-1a2b3c/snapshots/cassandra-backup-1-uuid', 0777, true);
            file_put_contents($data.'/system_auth/roles-1a2b3c/snapshots/cassandra-backup-1-uuid/nb-1-big-Data.db', 'system');
            mkdir($data.'/system_orders/items-4d5e6f/snapshots/cassandra-backup-1-uuid', 0777, true);
            file_put_contents($data.'/system_orders/items-4d5e6f/snapshots/cassandra-backup-1-uuid/nb-1-big-Data.db', 'sstable');
        }
        mkdir($data.'/shop/orders-5a1b2c3d/snapshots/older', 0777, true);

        $systemPath = getenv('PATH') ?: '/usr/bin:/bin';
        $stubs = [
            $host.'/sudo' => "#!/bin/sh\nexec \"\$@\"\n",
            $host.'/docker' => "#!/bin/bash\n"
                .'if [ "$1" = cp ]; then src=${2#*:}; exec cp "${src//\\/tmp\\/coolify-cassandra-backup/'.$work.'}" "${3/\\/data\\/coolify\\/backups\\/cassandra/'.$dir.'/backups}"; fi'."\n"
                ."shift 2\n"
                .'args=(); for a in "$@"; do a=${a//\/var\/lib\/cassandra\/data/'.$data.'}; args+=("${a//\/tmp\/coolify-cassandra-backup/'.$work.'}"); done'."\n"
                .'PATH='.escapeshellarg($container.':'.$systemPath).' exec "${args[@]}"'."\n",
            $host.'/mkdir' => "#!/bin/sh\n[ \"\$2\" = /data/coolify/backups/cassandra ] && exit 0\nexec /bin/mkdir \"\$@\"\n",
            $container.'/sudo' => "#!/bin/sh\necho 'sudo: not found' >&2\nexit 127\n",
            $container.'/cqlsh' => "#!/bin/sh\nprintf 'cqlsh %s\\n' \"\$*\" >> ".escapeshellarg($log)."\nprintf 'CREATE KEYSPACE shop WITH replication = {};\\n'\n"
                .'[ -f '.escapeshellarg($dir.'/new-table').' ] && printf \'CREATE TABLE shop.invoices (id int PRIMARY KEY);\\n\''."\nexit 0\n",
            $container.'/nodetool' => "#!/bin/sh\nprintf 'nodetool %s\\n' \"\$*\" >> ".escapeshellarg($log)."\n"
                .($schemaChangesDuringSnapshot ? 'case "$1" in snapshot) touch '.escapeshellarg($dir.'/new-table').';; esac'."\n" : ''),
        ];
        foreach ($stubs as $path => $contents) {
            file_put_contents($path, $contents);
            chmod($path, 0755);
        }

        if ($nonRootUser) {
            $commands = parseCommandsByLineForSudo(collect($commands), new Server(['user' => 'ubuntu']));
            expect($commands)->each->toStartWith('sudo ');
        }

        $script = implode(' && ', array_map(fn (string $command): string => '{ '.$command.'; }', $commands));
        exec('env PATH='.escapeshellarg($host.':'.$systemPath).' CASSANDRA_USER=admin CASSANDRA_PASSWORD=container-secret sh -c '.escapeshellarg($script).' 2>&1', $output, $exitCode);

        $archivePath = $dir.'/backups/'.CASSANDRA_TEST_ARCHIVE;
        $archive = [];
        $links = [];
        if (is_file($archivePath)) {
            exec('tar -tzf '.escapeshellarg($archivePath), $archive);
            sort($archive);
        }
        foreach (glob($work.'/cassandra-backup-1-uuid/data/*/*') ?: [] as $link) {
            $links[substr($link, strlen($work) + 1)] = is_link($link) ? str_replace($dir, '', readlink($link)) : 'not a link';
        }

        return [
            'exit' => $exitCode,
            'output' => implode("\n", $output),
            'calls' => is_file($log) ? array_values(array_filter(explode("\n", (string) file_get_contents($log)))) : [],
            'archive' => $archive,
            'links' => $links,
        ];
    } finally {
        (new Filesystem)->deleteDirectory($dir);
    }
}

test('builds a cassandra backup that is packed as one archive and copied out of the container', function (string $keyspace, string $keyspaceArgument) {
    $cleanup = "docker exec 'cassandra-uuid' sh -c 'rm -rf \"\$1\" \"\$2\"; nodetool clearsnapshot -t \"\$3\" > /dev/null 2>&1; true' sh '/tmp/coolify-cassandra-backup/cassandra-backup-1-uuid' '/tmp/coolify-cassandra-backup/cassandra-backup-1-uuid.tar.gz' 'cassandra-backup-1-uuid'";
    $commands = cassandraBackupCommands($keyspace);

    expect($commands)->toHaveCount(5)
        ->and($commands[0])->toBe("mkdir -p '/data/coolify/backups/cassandra'")
        ->and($commands[1])->toBe($cleanup)
        ->and($commands[2])->toStartWith("docker exec 'cassandra-uuid' bash -c 'set -eu;")
        ->and($commands[2])->toEndWith(" bash '/tmp/coolify-cassandra-backup/cassandra-backup-1-uuid' 'cassandra-backup-1-uuid'".$keyspaceArgument)
        ->and($commands[3])->toBe("docker exec 'cassandra-uuid' tar -czhf '/tmp/coolify-cassandra-backup/cassandra-backup-1-uuid.tar.gz' -C '/tmp/coolify-cassandra-backup' 'cassandra-backup-1-uuid'")
        ->and($commands[4])->toBe("docker cp 'cassandra-uuid:/tmp/coolify-cassandra-backup/cassandra-backup-1-uuid.tar.gz' '/data/coolify/backups/cassandra/cassandra-backup-1-uuid.tar.gz'")
        ->and(CassandraBackupCommand::cleanup('cassandra-uuid', CASSANDRA_TEST_ARCHIVE))->toBe($cleanup);
})->with([
    'all keyspaces' => [CassandraBackupCommand::ALL_KEYSPACES, ''],
    'one keyspace' => ['shop', " 'shop'"],
    'the keyspace named all' => ['all', " 'all'"],
]);

test('backs up the schema and the snapshot of every keyspace except the system keyspaces', function (bool $nonRootUser) {
    $run = runCassandraBackup(cassandraBackupCommands(), $nonRootUser);

    expect($run['exit'])->toBe(0, $run['output'])
        ->and($run['calls'])->toBe([
            'nodetool clearsnapshot -t cassandra-backup-1-uuid',
            'cqlsh -u admin -p container-secret -e DESC SCHEMA',
            'nodetool snapshot -t cassandra-backup-1-uuid',
            'cqlsh -u admin -p container-secret -e DESC SCHEMA',
        ])
        ->and($run['links'])->toBe([
            'cassandra-backup-1-uuid/data/shop/orders' => '/data/shop/orders-5a1b2c3d/snapshots/cassandra-backup-1-uuid',
            'cassandra-backup-1-uuid/data/system_orders/items' => '/data/system_orders/items-4d5e6f/snapshots/cassandra-backup-1-uuid',
        ])
        ->and($run['archive'])->toBe([
            'cassandra-backup-1-uuid/',
            'cassandra-backup-1-uuid/data/',
            'cassandra-backup-1-uuid/data/shop/',
            'cassandra-backup-1-uuid/data/shop/orders/',
            'cassandra-backup-1-uuid/data/shop/orders/nb-1-big-Data.db',
            'cassandra-backup-1-uuid/data/system_orders/',
            'cassandra-backup-1-uuid/data/system_orders/items/',
            'cassandra-backup-1-uuid/data/system_orders/items/nb-1-big-Data.db',
            'cassandra-backup-1-uuid/schema.cql',
        ]);
})->with(['root user' => false, 'non-root user with sudo' => true]);

test('backs up the schema and the snapshot of the selected keyspace only', function () {
    $run = runCassandraBackup(cassandraBackupCommands('shop'), false);

    expect($run['exit'])->toBe(0, $run['output'])
        ->and(array_slice($run['calls'], 1))->toBe([
            'cqlsh -u admin -p container-secret -e DESC KEYSPACE "shop"',
            'nodetool snapshot -t cassandra-backup-1-uuid -- shop',
            'cqlsh -u admin -p container-secret -e DESC KEYSPACE "shop"',
        ]);
});

test('fails the backup when the schema changes while the snapshot is taken', function (string $keyspace, bool $nonRootUser) {
    $run = runCassandraBackup(cassandraBackupCommands($keyspace), $nonRootUser, schemaChangesDuringSnapshot: true);

    expect($run['exit'])->not->toBe(0)
        ->and($run['output'])->toContain('The schema changed while the snapshot was taken. Nothing was backed up.')
        ->and($run['archive'])->toBe([])
        ->and($run['links'])->toBe([]);
})->with(['all keyspaces' => 'all', 'one keyspace' => 'shop'])->with(['root user' => false, 'non-root user with sudo' => true]);

test('backs up only the schema when the keyspaces have no data yet', function (bool $nonRootUser) {
    $run = runCassandraBackup(cassandraBackupCommands(), $nonRootUser, withSnapshot: false);

    expect($run['exit'])->toBe(0, $run['output'])
        ->and($run['archive'])->toBe([
            'cassandra-backup-1-uuid/',
            'cassandra-backup-1-uuid/data/',
            'cassandra-backup-1-uuid/schema.cql',
        ]);
})->with(['root user' => false, 'non-root user with sudo' => true]);

test('rejects keyspace names that Cassandra does not allow', function (string $keyspace) {
    expect(fn () => cassandraBackupCommands($keyspace))->toThrow(InvalidArgumentException::class, 'Invalid Cassandra keyspace name');
})->with(['bad-name', 'shop;rm', 'shop logs', '', str_repeat('k', 49)]);
