<?php

namespace App\Enums;

/**
 * The database engines that run on Nodes, with the v4 standalone database defaults.
 * SQLite is not here: it has no network port, and its read-write volume mounts into
 * one container, so no other workload could reach it (decision 0007).
 */
enum NodeDatabaseType: string
{
    case POSTGRESQL = 'postgresql';
    case MYSQL = 'mysql';
    case MARIADB = 'mariadb';
    case MONGODB = 'mongodb';
    case REDIS = 'redis';
    case KEYDB = 'keydb';
    case DRAGONFLY = 'dragonfly';
    case CLICKHOUSE = 'clickhouse';

    public function label(): string
    {
        return match ($this) {
            self::POSTGRESQL => 'PostgreSQL',
            self::MYSQL => 'MySQL',
            self::MARIADB => 'MariaDB',
            self::MONGODB => 'MongoDB',
            self::REDIS => 'Redis',
            self::KEYDB => 'KeyDB',
            self::DRAGONFLY => 'Dragonfly',
            self::CLICKHOUSE => 'ClickHouse',
        };
    }

    public function defaultImage(): string
    {
        return match ($this) {
            self::POSTGRESQL => 'postgres:16-alpine',
            self::MYSQL => 'mysql:8',
            self::MARIADB => 'mariadb:11',
            self::MONGODB => 'mongo:7',
            self::REDIS => 'redis:7.2',
            self::KEYDB => 'eqalpha/keydb:latest',
            self::DRAGONFLY => 'docker.dragonflydb.io/dragonflydb/dragonfly',
            self::CLICKHOUSE => 'clickhouse/clickhouse-server:25.11',
        };
    }

    public function port(): int
    {
        return match ($this) {
            self::POSTGRESQL => 5432,
            self::MYSQL, self::MARIADB => 3306,
            self::MONGODB => 27017,
            self::REDIS, self::KEYDB, self::DRAGONFLY => 6379,
            self::CLICKHOUSE => 9000,
        };
    }

    /** The directory of the data volume. PostgreSQL 18 and later keep their data one level higher, like in v4. */
    public function dataDirectory(string $image): string
    {
        if ($this === self::POSTGRESQL) {
            $majorVersion = preg_match('/:(?:pg)?(\d+)/i', $image, $matches) === 1 ? (int) $matches[1] : 0;

            return $majorVersion >= 18 ? '/var/lib/postgresql' : '/var/lib/postgresql/data';
        }

        return match ($this) {
            self::MYSQL, self::MARIADB => '/var/lib/mysql',
            self::MONGODB => '/data/db',
            self::REDIS, self::KEYDB, self::DRAGONFLY => '/data',
            self::CLICKHOUSE => '/var/lib/clickhouse',
        };
    }

    /**
     * The environment variables that carry the credentials, with the v4 names and defaults. A null
     * default is a generated password. A `file` variable is a secret file at /run/secrets/<key>,
     * which the image reads through `<key>_FILE` (decision 0008).
     *
     * @return list<array{key: string, label: string, default: ?string, file: bool}>
     */
    public function credentials(): array
    {
        return match ($this) {
            self::POSTGRESQL => [
                ['key' => 'POSTGRES_USER', 'label' => 'Username', 'default' => 'postgres', 'file' => false],
                ['key' => 'POSTGRES_PASSWORD', 'label' => 'Password', 'default' => null, 'file' => true],
                ['key' => 'POSTGRES_DB', 'label' => 'Initial database', 'default' => 'postgres', 'file' => false],
            ],
            self::MYSQL => [
                ['key' => 'MYSQL_ROOT_PASSWORD', 'label' => 'Root password', 'default' => null, 'file' => true],
                ['key' => 'MYSQL_USER', 'label' => 'Normal user', 'default' => 'mysql', 'file' => false],
                ['key' => 'MYSQL_PASSWORD', 'label' => 'Normal user password', 'default' => null, 'file' => true],
                ['key' => 'MYSQL_DATABASE', 'label' => 'Initial database', 'default' => 'default', 'file' => false],
            ],
            self::MARIADB => [
                ['key' => 'MARIADB_ROOT_PASSWORD', 'label' => 'Root password', 'default' => null, 'file' => true],
                ['key' => 'MARIADB_USER', 'label' => 'Normal user', 'default' => 'mariadb', 'file' => false],
                ['key' => 'MARIADB_PASSWORD', 'label' => 'Normal user password', 'default' => null, 'file' => true],
                ['key' => 'MARIADB_DATABASE', 'label' => 'Initial database', 'default' => 'default', 'file' => false],
            ],
            self::MONGODB => [
                ['key' => 'MONGO_INITDB_ROOT_USERNAME', 'label' => 'Initial username', 'default' => 'root', 'file' => false],
                ['key' => 'MONGO_INITDB_ROOT_PASSWORD', 'label' => 'Initial password', 'default' => null, 'file' => true],
                ['key' => 'MONGO_INITDB_DATABASE', 'label' => 'Initial database', 'default' => 'default', 'file' => false],
            ],
            self::REDIS => [
                ['key' => 'REDIS_USERNAME', 'label' => 'Username', 'default' => 'default', 'file' => false],
                ['key' => 'REDIS_PASSWORD', 'label' => 'Password', 'default' => null, 'file' => false],
            ],
            self::KEYDB, self::DRAGONFLY => [
                ['key' => 'REDIS_PASSWORD', 'label' => 'Password', 'default' => null, 'file' => false],
            ],
            self::CLICKHOUSE => [
                ['key' => 'CLICKHOUSE_USER', 'label' => 'Username', 'default' => 'default', 'file' => false],
                ['key' => 'CLICKHOUSE_PASSWORD', 'label' => 'Password', 'default' => null, 'file' => false],
                ['key' => 'CLICKHOUSE_DB', 'label' => 'Database', 'default' => 'default', 'file' => false],
            ],
        };
    }

    /**
     * The start command, or an empty list for the image default. The shell reads the password from
     * the environment of the container, so it is not stored in the revision. Redis allows `DEBUG`
     * from inside the container only: the restore of a dump reloads it with `DEBUG RELOAD`.
     *
     * @return list<string>
     */
    public function startCommand(): array
    {
        return match ($this) {
            self::REDIS => ['sh', '-c', 'exec redis-server --requirepass "$REDIS_PASSWORD" --appendonly yes --enable-debug-command local'],
            self::KEYDB => ['sh', '-c', 'exec keydb-server --requirepass "$REDIS_PASSWORD" --appendonly yes'],
            self::DRAGONFLY => ['sh', '-c', 'exec dragonfly --requirepass "$REDIS_PASSWORD"'],
            default => [],
        };
    }

    /**
     * Whether a container with this start command cannot restore a dump. Redis needs `DEBUG RELOAD`,
     * which the start command allows since dump backups exist.
     *
     * @param  list<string>  $command
     */
    public function startCommandBlocksRestore(array $command): bool
    {
        return $this === self::REDIS && ! str_contains(implode(' ', $command), '--enable-debug-command');
    }

    /**
     * Whether this is a start command that an earlier version of startCommand() returned, so the
     * current one can replace it. A command that the user changed is not one.
     *
     * @param  list<string>  $command
     */
    public function isEarlierStartCommand(array $command): bool
    {
        return $this === self::REDIS && $command === ['sh', '-c', 'exec redis-server --requirepass "$REDIS_PASSWORD" --appendonly yes'];
    }

    /**
     * The health check columns of the workload, with the v4 database intervals. The commands need no
     * credentials, because a health check command cannot read variables.
     *
     * @return array<string, mixed>
     */
    public function healthCheckSettings(): array
    {
        $check = match ($this) {
            self::POSTGRESQL => ['health_check_type' => 'cmd', 'health_check_command' => 'pg_isready -h 127.0.0.1'],
            self::MYSQL => ['health_check_type' => 'cmd', 'health_check_command' => 'mysqladmin ping -h 127.0.0.1'],
            self::MARIADB => ['health_check_type' => 'cmd', 'health_check_command' => 'healthcheck.sh --connect --innodb_initialized'],
            self::MONGODB => ['health_check_type' => 'cmd', 'health_check_command' => 'mongosh --quiet --eval 1'],
            self::REDIS, self::DRAGONFLY => ['health_check_type' => 'cmd', 'health_check_command' => 'redis-cli ping'],
            self::KEYDB => ['health_check_type' => 'cmd', 'health_check_command' => 'keydb-cli ping'],
            self::CLICKHOUSE => ['health_check_type' => 'http', 'health_check_host' => 'localhost', 'health_check_port' => '8123', 'health_check_path' => '/ping'],
        };

        return [
            ...$check,
            'health_check_enabled' => true,
            'health_check_interval' => 15,
            'health_check_timeout' => 5,
            'health_check_retries' => 5,
            'health_check_start_period' => 5,
        ];
    }

    /**
     * The engine of `database.dump.v1` and `database.restore.v1` (decision 0010), or null when
     * Sentinel has no fixed dump for it. ClickHouse has none: its `BACKUP` writes to a backup disk
     * or to S3 with the S3 key, and a Node never gets the S3 key (decision 0009).
     */
    public function dumpEngine(): ?string
    {
        return $this === self::CLICKHOUSE ? null : $this->value;
    }

    /** The credential variable with the database that a new backup schedule dumps; null when a dump holds the whole instance. */
    public function backupDatabaseKey(): ?string
    {
        return match ($this) {
            self::POSTGRESQL => 'POSTGRES_DB',
            self::MYSQL => 'MYSQL_DATABASE',
            self::MARIADB => 'MARIADB_DATABASE',
            self::MONGODB => 'MONGO_INITDB_DATABASE',
            default => null,
        };
    }

    /**
     * The connection URL from the credential variables, like the v4 internal URL.
     *
     * @param  array<string, string>  $values
     */
    public function connectionUrl(array $values, string $host, bool $ssl = false, ?string $sslMode = null): string
    {
        $value = fn (string $key): string => rawurlencode($values[$key] ?? '');
        $address = $host.':'.($ssl ? $this->sslPort() : $this->port());
        $sslMode = $ssl ? ($sslMode ?? $this->defaultSslMode()) : null;

        // The v4 SSL parameters of the internal URL of each engine.
        return match ($this) {
            self::POSTGRESQL => "postgres://{$value('POSTGRES_USER')}:{$value('POSTGRES_PASSWORD')}@{$address}/{$value('POSTGRES_DB')}"
                .($ssl ? "?sslmode={$sslMode}".(in_array($sslMode, ['verify-ca', 'verify-full'], true) ? '&sslrootcert=/etc/ssl/certs/coolify-ca.crt' : '') : ''),
            self::MYSQL => "mysql://{$value('MYSQL_USER')}:{$value('MYSQL_PASSWORD')}@{$address}/{$value('MYSQL_DATABASE')}"
                .($ssl ? "?ssl-mode={$sslMode}".(in_array($sslMode, ['VERIFY_CA', 'VERIFY_IDENTITY'], true) ? '&ssl-ca=/etc/ssl/certs/coolify-ca.crt' : '') : ''),
            self::MARIADB => "mysql://{$value('MARIADB_USER')}:{$value('MARIADB_PASSWORD')}@{$address}/{$value('MARIADB_DATABASE')}",
            self::MONGODB => "mongodb://{$value('MONGO_INITDB_ROOT_USERNAME')}:{$value('MONGO_INITDB_ROOT_PASSWORD')}@{$address}/?directConnection=true"
                .($ssl ? '&tls=true&tlsCAFile=/etc/mongo/certs/ca.pem'.($sslMode === 'verify-full' ? '&tlsCertificateKeyFile=/etc/mongo/certs/server.pem' : '') : ''),
            self::REDIS => ($ssl ? 'rediss' : 'redis')."://{$value('REDIS_USERNAME')}:{$value('REDIS_PASSWORD')}@{$address}/0",
            self::KEYDB, self::DRAGONFLY => ($ssl ? 'rediss' : 'redis')."://:{$value('REDIS_PASSWORD')}@{$address}/0",
            self::CLICKHOUSE => "clickhouse://{$value('CLICKHOUSE_USER')}:{$value('CLICKHOUSE_PASSWORD')}@{$address}/{$value('CLICKHOUSE_DB')}".($ssl ? '?secure=true' : ''),
        };
    }

    /** Redis, KeyDB, and Dragonfly listen for TLS on this port next to the plain port, like v4 Redis and KeyDB. */
    public const REDIS_TLS_PORT = 6380;

    /** ClickHouse listens for TLS on these ports next to its plain ports 9000 and 8123. */
    public const CLICKHOUSE_TLS_PORT = 9440;

    public const CLICKHOUSE_HTTPS_PORT = 8443;

    /** The path of the cluster CA certificate in the applications of the cluster (decision 0034), which the connection URLs name. */
    public const CLUSTER_CA_PATH = '/etc/ssl/certs/coolify-ca.crt';

    /** The file names of the SSL secret files (decision 0034). Sentinel mounts each at /run/secrets/<name>. */
    public const SSL_CA_FILE = 'coolify-ca.crt';

    public const SSL_CERTIFICATE_FILE = 'coolify-ssl-server.crt';

    public const SSL_KEY_FILE = 'coolify-ssl-server.key';

    public const SSL_PEM_FILE = 'coolify-ssl-server.pem';

    /** The port of the connection URL with SSL: a separate TLS port, or the plain port when the engine uses TLS on it. */
    public function sslPort(): int
    {
        return match ($this) {
            self::REDIS, self::KEYDB, self::DRAGONFLY => self::REDIS_TLS_PORT,
            self::CLICKHOUSE => self::CLICKHOUSE_TLS_PORT,
            default => $this->port(),
        };
    }

    /**
     * The v4 SSL modes of the engine, value => title and label. Empty when v4 has no mode (MariaDB, Redis).
     *
     * @return array<string, array{title: string, label: string}>
     */
    public function sslModes(): array
    {
        return match ($this) {
            self::POSTGRESQL => [
                'allow' => ['title' => 'Allow insecure connections', 'label' => 'allow (insecure)'],
                'prefer' => ['title' => 'Prefer secure connections', 'label' => 'prefer (secure)'],
                'require' => ['title' => 'Require secure connections', 'label' => 'require (secure)'],
                'verify-ca' => ['title' => 'Verify CA certificate', 'label' => 'verify-ca (secure)'],
                'verify-full' => ['title' => 'Verify full certificate', 'label' => 'verify-full (secure)'],
            ],
            self::MYSQL => [
                'PREFERRED' => ['title' => 'Prefer secure connections', 'label' => 'Prefer (secure)'],
                'REQUIRED' => ['title' => 'Require secure connections', 'label' => 'Require (secure)'],
                'VERIFY_CA' => ['title' => 'Verify CA certificate', 'label' => 'Verify CA (secure)'],
                'VERIFY_IDENTITY' => ['title' => 'Verify full certificate', 'label' => 'Verify Full (secure)'],
            ],
            self::MONGODB => [
                'allow' => ['title' => 'Allow insecure connections', 'label' => 'allow (insecure)'],
                'prefer' => ['title' => 'Prefer secure connections', 'label' => 'prefer (secure)'],
                'require' => ['title' => 'Require secure connections', 'label' => 'require (secure)'],
                'verify-full' => ['title' => 'Verify full certificate', 'label' => 'verify-full (secure)'],
            ],
            default => [],
        };
    }

    /** The v4 default SSL mode, or null when the engine has no mode. */
    public function defaultSslMode(): ?string
    {
        return match ($this) {
            self::POSTGRESQL, self::MONGODB => 'require',
            self::MYSQL => 'REQUIRED',
            default => null,
        };
    }

    /**
     * The path of the v4 custom configuration file in the container, or null when v4 has none for the engine.
     * MySQL and MariaDB read every file in conf.d, so their start command does not change.
     */
    public function configPath(): ?string
    {
        return match ($this) {
            self::POSTGRESQL => '/etc/postgresql/postgresql.conf',
            self::MYSQL, self::MARIADB => '/etc/mysql/conf.d/custom-config.cnf',
            self::MONGODB => '/etc/mongo/mongod.conf',
            self::REDIS => '/usr/local/etc/redis/redis.conf',
            self::KEYDB => '/etc/keydb/keydb.conf',
            default => null,
        };
    }

    /** Whether the engine runs the v4 init scripts of /docker-entrypoint-initdb.d. Only PostgreSQL has them in v4. */
    public function supportsInitScripts(): bool
    {
        return $this === self::POSTGRESQL;
    }

    /**
     * The start command that reads the custom configuration file, like the v4 start actions. Redis and
     * KeyDB need the file as the first argument of the server and, like v4, no longer force
     * `--appendonly yes`; Coolify keeps `--requirepass`, which overrides the file.
     *
     * @param  list<string>  $command
     * @return list<string>
     */
    public function withConfigFile(array $command): array
    {
        $path = $this->configPath();
        [$program, $options] = match ($this) {
            self::POSTGRESQL => ['postgres', ['-c', 'config_file='.$path]],
            self::MONGODB => ['mongod', ['--config', $path]],
            self::REDIS => ['redis-server', [$path]],
            self::KEYDB => ['keydb-server', [$path]],
            default => [null, []],
        };
        if ($program === null) {
            return $command;
        }
        if ($command === []) {
            return [$program, ...$options];
        }
        if (count($command) === 3 && in_array($command[0], ['sh', 'bash', '/bin/sh', '/bin/bash'], true) && $command[1] === '-c') {
            $quoted = implode(' ', array_map(escapeshellarg(...), $options));
            $script = preg_replace('/(?<![\w\/.-])'.preg_quote($program, '/').'(?=\s|$)/', $program.' '.$quoted, $command[2], 1, $count);
            $script = $count === 1 ? $script : $command[2].' '.$quoted;
            if ($this === self::REDIS || $this === self::KEYDB) {
                $script = str_replace(' --appendonly yes', '', $script);
            }

            return [$command[0], '-c', $script];
        }
        if ($command[0] === $program) {
            return [$program, ...$options, ...array_slice($command, 1)];
        }

        return [...$command, ...$options];
    }

    /**
     * The start command with the v4 SSL options of the engine. An empty command (the image default)
     * becomes the server program of the image. A `sh -c` command gets the options at the end of its script.
     *
     * @param  list<string>  $command
     * @return list<string>
     */
    public function withSslOptions(array $command, ?string $sslMode): array
    {
        $secret = fn (string $file): string => '/run/secrets/'.$file;
        [$program, $options] = match ($this) {
            self::POSTGRESQL => ['postgres', [
                '-c', 'ssl=on',
                '-c', 'ssl_cert_file='.$secret(self::SSL_CERTIFICATE_FILE),
                '-c', 'ssl_key_file='.$secret(self::SSL_KEY_FILE),
            ]],
            self::MYSQL, self::MARIADB => [$this === self::MYSQL ? 'mysqld' : 'mariadbd', [
                '--ssl-cert='.$secret(self::SSL_CERTIFICATE_FILE),
                '--ssl-key='.$secret(self::SSL_KEY_FILE),
                '--ssl-ca='.$secret(self::SSL_CA_FILE),
                '--require-secure-transport=1',
            ]],
            self::MONGODB => ['mongod', [
                ...match ($sslMode ?? $this->defaultSslMode()) {
                    'allow' => ['--tlsMode=allowTLS', '--tlsAllowConnectionsWithoutCertificates', '--tlsAllowInvalidHostnames'],
                    'prefer' => ['--tlsMode=preferTLS', '--tlsAllowConnectionsWithoutCertificates', '--tlsAllowInvalidHostnames'],
                    'verify-full' => ['--tlsMode=requireTLS', '--tlsAllowInvalidHostnames'],
                    default => ['--tlsMode=requireTLS', '--tlsAllowConnectionsWithoutCertificates', '--tlsAllowInvalidHostnames'],
                },
                '--tlsCAFile', $secret(self::SSL_CA_FILE),
                '--tlsCertificateKeyFile', $secret(self::SSL_PEM_FILE),
            ]],
            self::REDIS, self::KEYDB => [$this === self::REDIS ? 'redis-server' : 'keydb-server', [
                '--tls-port', (string) self::REDIS_TLS_PORT,
                '--tls-cert-file', $secret(self::SSL_CERTIFICATE_FILE),
                '--tls-key-file', $secret(self::SSL_KEY_FILE),
                '--tls-ca-cert-file', $secret(self::SSL_CA_FILE),
                '--tls-auth-clients', 'optional',
            ]],
            // Dragonfly has TLS only on its main port, so the main port moves to 6380 and the admin
            // port keeps plain connections on 6379, with the password. The health check, the dumps of
            // Sentinel, and clients without SSL keep using 6379. `--tls_ca_cert_file` would require a
            // client certificate, so it is not set.
            self::DRAGONFLY => ['dragonfly', [
                '--port', (string) self::REDIS_TLS_PORT,
                '--tls',
                '--tls_cert_file', $secret(self::SSL_CERTIFICATE_FILE),
                '--tls_key_file', $secret(self::SSL_KEY_FILE),
                '--admin_port', (string) $this->port(),
                '--admin_bind', '0.0.0.0',
                '--no_tls_on_admin_port',
            ]],
            // The entrypoint of the image passes the arguments after `--` to clickhouse-server as
            // configuration. The plain ports 9000 and 8123 stay open, like the plain port of Redis.
            self::CLICKHOUSE => ['--', [
                '--tcp_port_secure='.self::CLICKHOUSE_TLS_PORT,
                '--https_port='.self::CLICKHOUSE_HTTPS_PORT,
                '--openSSL.server.certificateFile='.$secret(self::SSL_CERTIFICATE_FILE),
                '--openSSL.server.privateKeyFile='.$secret(self::SSL_KEY_FILE),
            ]],
        };
        if ($command === []) {
            return [$program, ...$options];
        }
        if ($this === self::CLICKHOUSE && ! in_array('--', $command, true)) {
            $options = ['--', ...$options];
        }
        if (count($command) === 3 && in_array($command[0], ['sh', 'bash', '/bin/sh', '/bin/bash'], true) && $command[1] === '-c') {
            return [$command[0], '-c', $command[2].' '.implode(' ', array_map(escapeshellarg(...), $options))];
        }

        return [...$command, ...$options];
    }

    /**
     * The health check command with the v4 TLS options, for an engine whose check cannot connect
     * without TLS. Only MongoDB: its server can refuse a connection without TLS.
     */
    public function withSslHealthCheck(string $command, ?string $sslMode): string
    {
        if ($this !== self::MONGODB || ! str_starts_with($command, 'mongosh ')) {
            return $command;
        }
        $options = ['--tls', '--tlsAllowInvalidHostnames', '--tlsCAFile', '/run/secrets/'.self::SSL_CA_FILE];
        if (($sslMode ?? $this->defaultSslMode()) === 'verify-full') {
            $options = [...$options, '--tlsCertificateKeyFile', '/run/secrets/'.self::SSL_PEM_FILE];
        }

        return 'mongosh '.implode(' ', $options).substr($command, strlen('mongosh'));
    }

    /**
     * The SSL secret files of the database (decision 0008), with the owner and the mode that the
     * engine accepts for its key. Postgres needs a key that only the owner reads, or root with
     * mode 0640 and the group of the server; its Alpine images use gid 70, the Debian images 999.
     * MySQL, MariaDB, MongoDB, and Redis run as uid 999 in the official images. KeyDB and Dragonfly
     * get 999 too; their start commands run as root. ClickHouse runs as uid 101. MongoDB reads the
     * certificate and the key from one PEM file. The CA certificate is public and keeps 0444.
     *
     * @return array<string, string|array{value: string, uid: int, gid: int, mode: int}>
     */
    public function sslSecrets(string $certificate, string $privateKey, string $caCertificate, string $image): array
    {
        $key = fn (string $value, int $uid, int $gid, int $mode): array => ['value' => $value, 'uid' => $uid, 'gid' => $gid, 'mode' => $mode];
        $secrets = [self::SSL_CA_FILE => $caCertificate];
        if ($this === self::MONGODB) {
            $secrets[self::SSL_PEM_FILE] = $key(rtrim($certificate)."\n".$privateKey, 999, 999, 0400);
        } elseif ($this === self::POSTGRESQL) {
            $secrets[self::SSL_CERTIFICATE_FILE] = $certificate;
            $secrets[self::SSL_KEY_FILE] = $key($privateKey, 0, str_contains($image, 'alpine') ? 70 : 999, 0640);
        } else {
            $owner = $this === self::CLICKHOUSE ? 101 : 999;
            $secrets[self::SSL_CERTIFICATE_FILE] = $certificate;
            $secrets[self::SSL_KEY_FILE] = $key($privateKey, $owner, $owner, 0400);
        }
        ksort($secrets);

        return $secrets;
    }
}
