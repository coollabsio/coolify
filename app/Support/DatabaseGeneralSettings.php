<?php

namespace App\Support;

use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Rules\DockerImageFormat;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Validation\ValidationException;
use InvalidArgumentException;

/**
 * The form of the "General" page of a standalone database (Livewire Project\Database\{Type}\General and the Svelte
 * section DatabaseGeneralSection): the validation rules, messages, and attributes, and the mapping of the form fields
 * (the Livewire property names, such as `postgresUser`) to the columns of the model.
 *
 * Both stacks validate with these rules and save with write(), so they accept and store the same values.
 */
final class DatabaseGeneralSettings
{
    /**
     * The form fields of every type, in the order of the Livewire properties.
     */
    private const COMMON_FIELDS = [
        'name' => 'name',
        'description' => 'description',
        'image' => 'image',
        'portsMappings' => 'ports_mappings',
        'isPublic' => 'is_public',
        'publicPort' => 'public_port',
        'publicPortTimeout' => 'public_port_timeout',
        'isLogDrainEnabled' => 'is_log_drain_enabled',
        'customDockerRunOptions' => 'custom_docker_run_options',
    ];

    /**
     * The type-specific form fields => columns.
     *
     * @var array<string, array<string, string>>
     */
    private const TYPE_FIELDS = [
        'standalone-postgresql' => [
            'postgresUser' => 'postgres_user',
            'postgresPassword' => 'postgres_password',
            'postgresDb' => 'postgres_db',
            'postgresInitdbArgs' => 'postgres_initdb_args',
            'postgresHostAuthMethod' => 'postgres_host_auth_method',
            'postgresConf' => 'postgres_conf',
            'initScripts' => 'init_scripts',
        ],
        'standalone-mysql' => [
            'mysqlRootPassword' => 'mysql_root_password',
            'mysqlUser' => 'mysql_user',
            'mysqlPassword' => 'mysql_password',
            'mysqlDatabase' => 'mysql_database',
            'mysqlConf' => 'mysql_conf',
        ],
        'standalone-mariadb' => [
            'mariadbRootPassword' => 'mariadb_root_password',
            'mariadbUser' => 'mariadb_user',
            'mariadbPassword' => 'mariadb_password',
            'mariadbDatabase' => 'mariadb_database',
            'mariadbConf' => 'mariadb_conf',
        ],
        'standalone-mongodb' => [
            'mongoConf' => 'mongo_conf',
            'mongoInitdbRootUsername' => 'mongo_initdb_root_username',
            'mongoInitdbRootPassword' => 'mongo_initdb_root_password',
            'mongoInitdbDatabase' => 'mongo_initdb_database',
        ],
        'standalone-redis' => [
            'redisConf' => 'redis_conf',
        ],
        'standalone-keydb' => [
            'keydbConf' => 'keydb_conf',
            'keydbPassword' => 'keydb_password',
        ],
        'standalone-dragonfly' => [
            'dragonflyPassword' => 'dragonfly_password',
        ],
        'standalone-clickhouse' => [
            'clickhouseAdminUser' => 'clickhouse_admin_user',
            'clickhouseAdminPassword' => 'clickhouse_admin_password',
        ],
        'standalone-influxdb' => [
            'influxdbAdminUser' => 'influxdb_admin_user',
            'influxdbAdminPassword' => 'influxdb_admin_password',
            'influxdbAdminToken' => 'influxdb_admin_token',
            'influxdbOrg' => 'influxdb_org',
            'influxdbBucket' => 'influxdb_bucket',
        ],
        'standalone-sqlite' => [
            'sqliteDatabases' => 'sqlite_databases',
        ],
    ];

    /**
     * The columns that only users who may update the database see (the Livewire $canSeeCredentials redaction).
     * The value of a hidden password field is '' and of a hidden text field null, like in Livewire.
     */
    private const HIDDEN_COLUMNS = [
        'postgres_password' => '',
        'postgres_conf' => null,
        'init_scripts' => null,
        'mysql_root_password' => '',
        'mysql_password' => '',
        'mysql_conf' => null,
        'mariadb_root_password' => '',
        'mariadb_password' => '',
        'mariadb_conf' => null,
        'mongo_conf' => null,
        'mongo_initdb_root_password' => '',
        'redis_conf' => null,
        'keydb_conf' => null,
        'keydb_password' => '',
        'dragonfly_password' => '',
        'clickhouse_admin_password' => '',
        'influxdb_admin_password' => '',
        'influxdb_admin_token' => '',
        'custom_docker_run_options' => null,
    ];

    public static function supports(Model $database): bool
    {
        return method_exists($database, 'type') && array_key_exists($database->type(), self::TYPE_FIELDS);
    }

    /**
     * The form fields of the database (Livewire property => column).
     *
     * @return array<string, string>
     */
    public static function fields(Model $database): array
    {
        $type = self::type($database);
        if ($type === 'standalone-sqlite') {
            return [
                'name' => 'name',
                'description' => 'description',
                ...self::TYPE_FIELDS[$type],
                'image' => 'image',
                'customDockerRunOptions' => 'custom_docker_run_options',
                'isLogDrainEnabled' => 'is_log_drain_enabled',
            ];
        }

        return [...self::COMMON_FIELDS, ...self::TYPE_FIELDS[$type]];
    }

    /**
     * The form values of the database, like Livewire syncData() without $toModel. Values that the user may not see
     * are blank. Redis adds its credentials from the runtime environment variables.
     *
     * @return array<string, mixed>
     */
    public static function read(Model $database, bool $canSeeCredentials): array
    {
        $values = [];
        foreach (self::fields($database) as $field => $column) {
            $values[$field] = ! $canSeeCredentials && array_key_exists($column, self::HIDDEN_COLUMNS)
                ? self::HIDDEN_COLUMNS[$column]
                : $database->getAttribute($column);
        }
        if ($database instanceof StandaloneRedis) {
            $values['redisUsername'] = $database->isUsernameLocked() ? null : $database->redis_username;
            $values['redisPassword'] = $canSeeCredentials && ! $database->isPasswordLocked() ? $database->redis_password : null;
        }

        return $values;
    }

    /**
     * The validation rules of the form (Livewire General::rules()). $values are the submitted form values: a changed
     * credential must match the stricter pattern, an unchanged legacy value stays valid.
     *
     * @param  array<string, mixed>  $values
     * @return array<string, mixed>
     */
    public static function rules(Model $database, array $values): array
    {
        $changed = fn (string $field, string $column): bool => ($values[$field] ?? null) !== $database->getAttribute($column);

        $common = [
            'image' => ['required', 'string', 'max:255', new DockerImageFormat],
            'portsMappings' => ValidationPatterns::portMappingRules(),
            'isPublic' => 'nullable|boolean',
            'publicPort' => 'nullable|required_if:isPublic,true|integer|min:1|max:65535',
            'publicPortTimeout' => 'nullable|integer|min:1',
        ];
        $identity = [
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
        ];

        return match (self::type($database)) {
            'standalone-postgresql' => [
                ...$identity,
                'postgresUser' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('postgresUser', 'postgres_user')),
                'postgresPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('postgresPassword', 'postgres_password')),
                'postgresDb' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('postgresDb', 'postgres_db')),
                'postgresInitdbArgs' => 'nullable',
                'postgresHostAuthMethod' => 'nullable',
                'postgresConf' => 'nullable',
                'initScripts' => 'nullable',
                ...$common,
                'isLogDrainEnabled' => 'nullable|boolean',
                'customDockerRunOptions' => 'nullable',
            ],
            'standalone-mysql' => [
                ...$identity,
                'mysqlRootPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('mysqlRootPassword', 'mysql_root_password')),
                'mysqlUser' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('mysqlUser', 'mysql_user')),
                'mysqlPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('mysqlPassword', 'mysql_password')),
                'mysqlDatabase' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('mysqlDatabase', 'mysql_database')),
                'mysqlConf' => 'nullable',
                ...$common,
                'isLogDrainEnabled' => 'nullable|boolean',
                'customDockerRunOptions' => 'nullable',
            ],
            'standalone-mariadb' => [
                ...$identity,
                'mariadbRootPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('mariadbRootPassword', 'mariadb_root_password')),
                'mariadbUser' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('mariadbUser', 'mariadb_user')),
                'mariadbPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('mariadbPassword', 'mariadb_password')),
                'mariadbDatabase' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('mariadbDatabase', 'mariadb_database')),
                'mariadbConf' => 'nullable',
                ...$common,
                'isLogDrainEnabled' => 'nullable|boolean',
                'customDockerRunOptions' => 'nullable',
            ],
            'standalone-mongodb' => [
                ...$identity,
                'mongoConf' => 'nullable',
                'mongoInitdbRootUsername' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('mongoInitdbRootUsername', 'mongo_initdb_root_username')),
                'mongoInitdbRootPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('mongoInitdbRootPassword', 'mongo_initdb_root_password')),
                'mongoInitdbDatabase' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('mongoInitdbDatabase', 'mongo_initdb_database')),
                ...$common,
                'isLogDrainEnabled' => 'nullable|boolean',
                'customDockerRunOptions' => 'nullable',
            ],
            'standalone-redis' => [
                ...$identity,
                'redisConf' => 'nullable',
                ...$common,
                'isLogDrainEnabled' => 'nullable|boolean',
                'customDockerRunOptions' => 'nullable',
                'redisUsername' => $database->isUsernameLocked()
                    ? ['nullable']
                    : ValidationPatterns::databaseIdentifierRules(enforcePattern: ($values['redisUsername'] ?? null) !== $database->redis_username),
                'redisPassword' => $database->isPasswordLocked()
                    ? ['nullable']
                    : ValidationPatterns::databasePasswordRules(enforcePattern: ($values['redisPassword'] ?? null) !== $database->redis_password),
            ],
            'standalone-keydb' => [
                ...$identity,
                'keydbConf' => 'nullable|string',
                'keydbPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('keydbPassword', 'keydb_password')),
                ...$common,
                'customDockerRunOptions' => 'nullable|string',
                'isLogDrainEnabled' => 'nullable|boolean',
            ],
            'standalone-dragonfly' => [
                ...$identity,
                'dragonflyPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('dragonflyPassword', 'dragonfly_password')),
                ...$common,
                'customDockerRunOptions' => 'nullable|string',
                'isLogDrainEnabled' => 'nullable|boolean',
            ],
            'standalone-clickhouse' => [
                ...$identity,
                'clickhouseAdminUser' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('clickhouseAdminUser', 'clickhouse_admin_user')),
                'clickhouseAdminPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('clickhouseAdminPassword', 'clickhouse_admin_password')),
                ...$common,
                'customDockerRunOptions' => 'nullable|string',
                'isLogDrainEnabled' => 'nullable|boolean',
            ],
            'standalone-influxdb' => [
                ...$identity,
                'influxdbAdminUser' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('influxdbAdminUser', 'influxdb_admin_user')),
                'influxdbAdminPassword' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('influxdbAdminPassword', 'influxdb_admin_password')),
                'influxdbAdminToken' => ValidationPatterns::databasePasswordRules(enforcePattern: $changed('influxdbAdminToken', 'influxdb_admin_token')),
                'influxdbOrg' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('influxdbOrg', 'influxdb_org')),
                'influxdbBucket' => ValidationPatterns::databaseIdentifierRules(enforcePattern: $changed('influxdbBucket', 'influxdb_bucket')),
                ...$common,
                'customDockerRunOptions' => 'nullable|string',
                'isLogDrainEnabled' => 'nullable|boolean',
            ],
            'standalone-sqlite' => [
                ...$identity,
                'sqliteDatabases' => ['required', 'string', 'max:255', 'regex:'.StandaloneSqlite::DATABASES_PATTERN],
                'image' => ['required', 'string', 'max:255', new DockerImageFormat],
                'customDockerRunOptions' => 'nullable|string',
                'isLogDrainEnabled' => 'nullable|boolean',
            ],
        };
    }

    /**
     * The validation messages (Livewire General::messages()).
     *
     * @return array<string, string>
     */
    public static function messages(Model $database): array
    {
        $type = self::type($database);
        if ($type === 'standalone-sqlite') {
            return array_merge(ValidationPatterns::combinedMessages(), [
                'sqliteDatabases.required' => 'The Database Files field is required.',
                'sqliteDatabases.regex' => 'The Database Files must be comma-separated file names containing only letters, numbers, dots, dashes and underscores.',
                'image.required' => 'The Docker Image field is required.',
                'image.string' => 'The Docker Image must be a string.',
            ]);
        }

        $publicPort = [
            'publicPort.required_if' => 'The Public Port is required when the database is public.',
            'publicPort.integer' => 'The Public Port must be an integer.',
            'publicPort.min' => 'The Public Port must be at least 1.',
            'publicPort.max' => 'The Public Port must not exceed 65535.',
            'publicPortTimeout.integer' => 'The Public Port Timeout must be an integer.',
            'publicPortTimeout.min' => 'The Public Port Timeout must be at least 1.',
        ];
        $nameRequired = ['name.required' => 'The Name field is required.'];
        $imageRequired = ['image.required' => 'The Docker Image field is required.'];
        $imageString = ['image.string' => 'The Docker Image must be a string.'];

        $specific = match ($type) {
            'standalone-postgresql' => [
                ...$nameRequired,
                ...ValidationPatterns::databaseIdentifierMessages('postgresUser', 'Postgres User'),
                ...ValidationPatterns::databasePasswordMessages('postgresPassword', 'Postgres Password'),
                ...ValidationPatterns::databaseIdentifierMessages('postgresDb', 'Postgres Database'),
                ...$imageRequired,
                ...$publicPort,
            ],
            'standalone-mysql' => [
                ...$nameRequired,
                ...ValidationPatterns::databasePasswordMessages('mysqlRootPassword', 'Root Password'),
                ...ValidationPatterns::databaseIdentifierMessages('mysqlUser', 'MySQL User'),
                ...ValidationPatterns::databasePasswordMessages('mysqlPassword', 'MySQL Password'),
                ...ValidationPatterns::databaseIdentifierMessages('mysqlDatabase', 'MySQL Database'),
                ...$imageRequired,
                ...$publicPort,
            ],
            'standalone-mariadb' => [
                ...$nameRequired,
                ...ValidationPatterns::databasePasswordMessages('mariadbRootPassword', 'Root Password'),
                ...ValidationPatterns::databaseIdentifierMessages('mariadbUser', 'MariaDB User'),
                ...ValidationPatterns::databasePasswordMessages('mariadbPassword', 'MariaDB Password'),
                ...ValidationPatterns::databaseIdentifierMessages('mariadbDatabase', 'MariaDB Database'),
                ...$imageRequired,
                ...$publicPort,
            ],
            'standalone-mongodb' => [
                ...$nameRequired,
                ...ValidationPatterns::databaseIdentifierMessages('mongoInitdbRootUsername', 'Root Username'),
                ...ValidationPatterns::databasePasswordMessages('mongoInitdbRootPassword', 'Root Password'),
                ...ValidationPatterns::databaseIdentifierMessages('mongoInitdbDatabase', 'MongoDB Database'),
                ...$imageRequired,
                ...$publicPort,
            ],
            'standalone-redis' => [
                ...$nameRequired,
                ...$imageRequired,
                ...$publicPort,
                ...ValidationPatterns::databaseIdentifierMessages('redisUsername', 'Redis Username'),
                ...ValidationPatterns::databasePasswordMessages('redisPassword', 'Redis Password'),
            ],
            'standalone-keydb' => [
                ...ValidationPatterns::databasePasswordMessages('keydbPassword', 'KeyDB Password'),
                ...$imageRequired,
                ...$imageString,
                ...$publicPort,
            ],
            'standalone-dragonfly' => [
                ...ValidationPatterns::databasePasswordMessages('dragonflyPassword', 'Dragonfly Password'),
                ...$imageRequired,
                ...$imageString,
                ...$publicPort,
            ],
            'standalone-clickhouse' => [
                ...ValidationPatterns::databaseIdentifierMessages('clickhouseAdminUser', 'Admin User'),
                ...ValidationPatterns::databasePasswordMessages('clickhouseAdminPassword', 'Admin Password'),
                ...$imageRequired,
                ...$imageString,
                ...$publicPort,
            ],
            'standalone-influxdb' => [
                ...ValidationPatterns::databaseIdentifierMessages('influxdbAdminUser', 'Admin User'),
                ...ValidationPatterns::databasePasswordMessages('influxdbAdminPassword', 'Admin Password'),
                ...ValidationPatterns::databasePasswordMessages('influxdbAdminToken', 'Admin Token'),
                ...ValidationPatterns::databaseIdentifierMessages('influxdbOrg', 'Organization'),
                ...ValidationPatterns::databaseIdentifierMessages('influxdbBucket', 'Bucket'),
                ...$imageRequired,
                ...$imageString,
                ...$publicPort,
            ],
        };

        return array_merge(ValidationPatterns::combinedMessages(), ValidationPatterns::portMappingMessages(), $specific);
    }

    /**
     * The validation attributes (Livewire General::$validationAttributes; KeyDB, Dragonfly, ClickHouse, InfluxDB, and
     * SQLite have none).
     *
     * @return array<string, string>
     */
    public static function attributes(Model $database): array
    {
        $common = [
            'image' => 'Image',
            'portsMappings' => 'Port Mapping',
            'isPublic' => 'Is Public',
            'publicPort' => 'Public Port',
            'publicPortTimeout' => 'Public Port Timeout',
        ];
        $identity = ['name' => 'Name', 'description' => 'Description'];

        return match (self::type($database)) {
            'standalone-postgresql' => [
                ...$identity,
                'postgresUser' => 'Postgres User',
                'postgresPassword' => 'Postgres Password',
                'postgresDb' => 'Postgres DB',
                'postgresInitdbArgs' => 'Postgres Initdb Args',
                'postgresHostAuthMethod' => 'Postgres Host Auth Method',
                'postgresConf' => 'Postgres Configuration',
                'initScripts' => 'Init Scripts',
                ...$common,
                'customDockerRunOptions' => 'Custom Docker Run Options',
            ],
            'standalone-mysql' => [
                ...$identity,
                'mysqlRootPassword' => 'Root Password',
                'mysqlUser' => 'User',
                'mysqlPassword' => 'Password',
                'mysqlDatabase' => 'Database',
                'mysqlConf' => 'MySQL Configuration',
                ...$common,
                'customDockerRunOptions' => 'Custom Docker Run Options',
            ],
            'standalone-mariadb' => [
                ...$identity,
                'mariadbRootPassword' => 'Root Password',
                'mariadbUser' => 'User',
                'mariadbPassword' => 'Password',
                'mariadbDatabase' => 'Database',
                'mariadbConf' => 'MariaDB Configuration',
                ...$common,
                'customDockerRunOptions' => 'Custom Docker Options',
            ],
            'standalone-mongodb' => [
                ...$identity,
                'mongoConf' => 'Mongo Configuration',
                'mongoInitdbRootUsername' => 'Root Username',
                'mongoInitdbRootPassword' => 'Root Password',
                'mongoInitdbDatabase' => 'Database',
                ...$common,
                'customDockerRunOptions' => 'Custom Docker Run Options',
            ],
            'standalone-redis' => [
                ...$identity,
                'redisConf' => 'Redis Configuration',
                ...$common,
                'customDockerRunOptions' => 'Custom Docker Options',
                'redisUsername' => 'Redis Username',
                'redisPassword' => 'Redis Password',
            ],
            default => [],
        };
    }

    /**
     * Tells what sets the password of a KeyDB or Dragonfly database instead of the stored password, or null when the
     * stored password is used. A new stored password then has no effect.
     */
    public static function passwordOverrideMessage(Model $database, ?string $keydbConf = null): ?string
    {
        if (! $database instanceof StandaloneKeydb && ! $database instanceof StandaloneDragonfly) {
            return null;
        }
        if ($database instanceof StandaloneKeydb && self::configurationSetsRequirePass($keydbConf ?? $database->keydb_conf)) {
            return 'The requirepass directive in the KeyDB configuration sets the password. Change it there.';
        }
        $variable = $database->serverPasswordEnvironmentVariable();
        // An empty variable does not replace the stored password.
        if ($variable === null || (! $database->environmentVariableUsesSecretManager($variable) && blank($database->resolveSecretManagerEnvironmentVariableValue($variable)))) {
            return null;
        }

        return 'The REDIS_PASSWORD environment variable sets the password. Change it there.';
    }

    /**
     * Whether a custom redis.conf or keydb.conf sets its own password with a `requirepass` directive. A comment or
     * another directive that contains the word does not.
     */
    public static function configurationSetsRequirePass(?string $configuration): bool
    {
        return preg_match('/^[ \t]*requirepass[ \t]+\S/m', (string) $configuration) === 1;
    }

    /**
     * Saves validated form values to the database (Livewire syncData(true) after validate()). ClickHouse and
     * InfluxDB keep their credentials after the first start: the form shows them read-only there. KeyDB and Dragonfly
     * get their password on each start, so a change applies after the next restart.
     *
     * @param  array<string, mixed>  $values
     */
    public static function write(Model $database, array $values): void
    {
        $fields = self::fields($database);
        $passwordField = match (true) {
            $database instanceof StandaloneKeydb => 'keydbPassword',
            $database instanceof StandaloneDragonfly => 'dragonflyPassword',
            default => null,
        };
        if ($passwordField !== null && array_key_exists($passwordField, $values) && $values[$passwordField] !== $database->{$fields[$passwordField]}) {
            $keydbConf = array_key_exists('keydbConf', $values) ? (string) $values['keydbConf'] : null;
            if ($message = self::passwordOverrideMessage($database, $keydbConf)) {
                throw ValidationException::withMessages([$passwordField => $message]);
            }
        }

        $lockedAfterStart = match (true) {
            $database instanceof StandaloneClickhouse => ['clickhouseAdminUser', 'clickhouseAdminPassword'],
            // InfluxDB applies these values only on the first start.
            $database instanceof StandaloneInfluxdb => ['influxdbAdminUser', 'influxdbAdminPassword', 'influxdbAdminToken', 'influxdbOrg', 'influxdbBucket'],
            default => [],
        };

        foreach ($fields as $field => $column) {
            if (! array_key_exists($field, $values)) {
                continue;
            }
            if (in_array($field, $lockedAfterStart, true) && $database->started_at) {
                continue;
            }
            $value = $values[$field];
            if ($field === 'publicPort' || $field === 'publicPortTimeout') {
                $value = $value ?: null;
            }
            $database->setAttribute($column, $value);
        }
        $database->save();
    }

    /**
     * Livewire Redis\General::submit(): stores the credentials as runtime environment variables. The form never
     * loads a locked username or password, so saving its empty value would overwrite it. The username needs Redis 6.0
     * or newer: `$redisVersion` is the version of the image before the save (the one the form showed).
     */
    public static function writeRedisCredentials(StandaloneRedis $database, ?string $username, ?string $password, string $redisVersion): void
    {
        if (version_compare($redisVersion, '6.0', '>=') && ! $database->isUsernameLocked()) {
            $database->runtime_environment_variables()->updateOrCreate(
                ['key' => 'REDIS_USERNAME'],
                ['value' => $username, 'resourceable_id' => $database->id]
            );
        }
        if (! $database->isPasswordLocked()) {
            $database->runtime_environment_variables()->updateOrCreate(
                ['key' => 'REDIS_PASSWORD'],
                ['value' => $password, 'resourceable_id' => $database->id]
            );
        }
    }

    /**
     * The SSL modes of the connection settings (Livewire {Postgresql,Mysql,Mongodb}\StatusInfo::sslModeOptions()), or
     * null for the types without a mode.
     *
     * @return array<string, array{title: string, label: string}>|null
     */
    public static function sslModeOptions(Model $database): ?array
    {
        return match ($database->type()) {
            'standalone-postgresql' => [
                'allow' => ['title' => 'Allow insecure connections', 'label' => 'allow (insecure)'],
                'prefer' => ['title' => 'Prefer secure connections', 'label' => 'prefer (secure)'],
                'require' => ['title' => 'Require secure connections', 'label' => 'require (secure)'],
                'verify-ca' => ['title' => 'Verify CA certificate', 'label' => 'verify-ca (secure)'],
                'verify-full' => ['title' => 'Verify full certificate', 'label' => 'verify-full (secure)'],
            ],
            'standalone-mongodb' => [
                'allow' => ['title' => 'Allow insecure connections', 'label' => 'allow (insecure)'],
                'prefer' => ['title' => 'Prefer secure connections', 'label' => 'prefer (secure)'],
                'require' => ['title' => 'Require secure connections', 'label' => 'require (secure)'],
                'verify-full' => ['title' => 'Verify full certificate', 'label' => 'verify-full (secure)'],
            ],
            'standalone-mysql' => [
                'PREFERRED' => ['title' => 'Prefer secure connections', 'label' => 'Prefer (secure)'],
                'REQUIRED' => ['title' => 'Require secure connections', 'label' => 'Require (secure)'],
                'VERIFY_CA' => ['title' => 'Verify CA certificate', 'label' => 'Verify CA (secure)'],
                'VERIFY_IDENTITY' => ['title' => 'Verify full certificate', 'label' => 'Verify Full (secure)'],
            ],
            default => null,
        };
    }

    public static function sslModeHelper(Model $database): ?string
    {
        return match ($database->type()) {
            'standalone-postgresql' => 'Choose the SSL verification mode for PostgreSQL connections',
            'standalone-mongodb' => 'Choose the SSL verification mode for MongoDB connections',
            'standalone-mysql' => 'Choose the SSL verification mode for MySQL connections',
            default => null,
        };
    }

    private static function type(Model $database): string
    {
        $type = method_exists($database, 'type') ? $database->type() : null;
        if (! is_string($type) || ! array_key_exists($type, self::TYPE_FIELDS)) {
            throw new InvalidArgumentException('Unsupported database type.');
        }

        return $type;
    }
}
