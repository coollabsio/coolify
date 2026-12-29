<?php

namespace App\Models;

use App\Exceptions\RemoteSecretException;
use App\Models\EnvironmentVariable as ModelsEnvironmentVariable;
use App\Services\ProjectConfig\ManagedResources;
use App\Support\RemoteSecretReferences;
use App\Support\RemoteSecretValueFormatter;
use App\Support\ServiceEndpoints;
use App\Support\ValidationPatterns;
use App\Traits\Auditable;
use Closure;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Casts\Attribute;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Log;
use Illuminate\Validation\ValidationException;
use OpenApi\Attributes as OA;
use PDOException;

#[OA\Schema(
    description: 'Environment Variable model',
    type: 'object',
    properties: [
        'id' => ['type' => 'integer'],
        'uuid' => ['type' => 'string'],
        'resourceable_type' => ['type' => 'string'],
        'resourceable_id' => ['type' => 'integer'],
        'is_literal' => ['type' => 'boolean'],
        'is_multiline' => ['type' => 'boolean'],
        'is_preview' => ['type' => 'boolean'],
        'is_runtime' => ['type' => 'boolean'],
        'is_buildtime' => ['type' => 'boolean'],
        'is_shared' => ['type' => 'boolean'],
        'is_shown_once' => ['type' => 'boolean', 'description' => 'If true, the saved value is hidden in the UI and API responses. A lock is permanent: false does not unlock a locked variable, but a new value can still replace the locked one. MCP never returns environment variable values.'],
        'key' => ['type' => 'string'],
        'value' => ['type' => 'string'],
        'real_value' => ['type' => 'string'],
        'comment' => ['type' => 'string', 'nullable' => true],
        'compose_services' => ['type' => 'array', 'items' => ['type' => 'string'], 'nullable' => true, 'description' => 'Docker Compose services that get this variable. Null means all services.'],
        'version' => ['type' => 'string'],
        'created_at' => ['type' => 'string'],
        'updated_at' => ['type' => 'string'],
    ]
)]
class EnvironmentVariable extends BaseModel
{
    use Auditable;

    /** The key is in the metadata of the row, and the flags of a new variable have little audit value. */
    protected bool $auditCreatedChanges = false;

    /**
     * Flags that a "# coolify:" line of the developer view can set, with their defaults.
     *
     * @var array<string, bool>
     */
    public const DEV_VIEW_FLAG_DEFAULTS = ['literal' => false, 'buildtime' => true, 'runtime' => true];

    public const BUILDPACK_CONTROL_VARIABLE_PREFIXES = ['NIXPACKS_', 'RAILPACK_'];

    /** Nodes of a decoded Compose file that composeReferenceText() visits at most. */
    public const COMPOSE_REFERENCE_NODE_LIMIT = 100_000;

    /**
     * Buildpack control variables that the built image reads when the container starts,
     * e.g. the Nixpacks PHP prestart script renders nginx.conf from NIXPACKS_PHP_ROOT_DIR.
     */
    public const RUNTIME_BUILDPACK_CONTROL_VARIABLES = [
        'NIXPACKS_PHP_ROOT_DIR',
        'NIXPACKS_PHP_FALLBACK_PATH',
        'NIXPACKS_SPA_OUTPUT_DIR',
        'RAILPACK_SKIP_MIGRATIONS',
    ];

    /**
     * Variables that a Nixpacks deployment of a PHP application adds itself. Only the start command of the image reads them.
     */
    public const DEPLOYMENT_VARIABLES = ['NIXPACKS_PHP_FALLBACK_PATH', 'NIXPACKS_PHP_ROOT_DIR'];

    /**
     * Magic variable commands (SERVICE_<COMMAND>_<NAME>) whose value generateEnvValue() generates.
     */
    public const GENERATED_MAGIC_VARIABLE_COMMANDS = [
        'PASSWORD', 'PASSWORD_64', 'PASSWORDWITHSYMBOLS', 'PASSWORDWITHSYMBOLS_64',
        'BASE64', 'BASE64_32', 'BASE64_64', 'BASE64_128',
        'REALBASE64', 'REALBASE64_32', 'REALBASE64_64', 'REALBASE64_128',
        'HEX_32', 'HEX_64', 'HEX_128',
        'USER', 'LOWERCASEUSER', 'SUPABASEANON', 'SUPABASESERVICE',
    ];

    protected $attributes = [
        'is_runtime' => true,
        'is_buildtime' => true,
    ];

    protected $fillable = [
        // Core identification
        'key',
        'value',
        'comment',

        // Polymorphic relationship
        'resourceable_type',
        'resourceable_id',

        // Boolean flags
        'is_preview',
        'is_multiline',
        'is_literal',
        'is_runtime',
        'is_buildtime',
        'is_shown_once',
        'is_shared',
        'is_required',
        'is_file_secret',
        'secret_file_uid',
        'secret_file_gid',
        'secret_file_mode',

        // Docker Compose services that get the variable; null means all
        'compose_services',

        // Metadata
        'version',
        'order',
        'config_meta',
    ];

    protected $casts = [
        'is_required' => 'boolean',
        'is_shared' => 'boolean',
        'is_shown_once' => 'boolean',
        'key' => 'string',
        'value' => 'encrypted',
        'preserve_compose_null' => 'boolean',
        'is_multiline' => 'boolean',
        'is_literal' => 'boolean',
        'is_preview' => 'boolean',
        'is_production_value_copy' => 'boolean',
        'is_runtime' => 'boolean',
        'is_buildtime' => 'boolean',
        'is_file_secret' => 'boolean',
        'secret_file_uid' => 'integer',
        'secret_file_gid' => 'integer',
        'uses_legacy_escaping' => 'boolean',
        'compose_services' => 'array',
        'version' => 'string',
        'config_meta' => 'array',
        'resourceable_type' => 'string',
        'resourceable_id' => 'integer',
    ];

    protected $appends = ['real_value', 'is_shared', 'is_really_required', 'is_buildpack_control', 'is_coolify'];

    /**
     * Sensitive fields hidden by default in serialized output (toArray/toJson).
     * API controllers should call makeVisible([...]) for callers with the
     * `read:sensitive` or `root` token ability.
     */
    protected $hidden = [
        'value',
        'real_value',
        // Internal: decides the escaping of variables saved before exact escaping.
        'uses_legacy_escaping',
    ];

    /**
     * Not stored: false leaves the preview copy of a new production variable of an application empty.
     * It cannot copy the value when the "New preview variables" setting of the application is "Leave empty".
     */
    public ?bool $copyValueToPreview = null;

    protected static function booted()
    {
        static::deleting(fn (ModelsEnvironmentVariable $environmentVariable) => ManagedResources::guardVariable($environmentVariable, deleting: true));
        static::creating(function (ModelsEnvironmentVariable $environment_variable) {
            $environment_variable->version = config('constants.coolify.version');
        });
        static::created(function (ModelsEnvironmentVariable $environment_variable) {
            if ($environment_variable->resourceable_type === Application::class && ! $environment_variable->is_preview) {
                $found = ModelsEnvironmentVariable::where('key', $environment_variable->key)
                    ->where('resourceable_type', Application::class)
                    ->where('resourceable_id', $environment_variable->resourceable_id)
                    ->where('is_preview', true)
                    ->first();

                if (! $found) {
                    $application = Application::find($environment_variable->resourceable_id);
                    // A compose preview generates its own magic secrets on the first pull request parse.
                    if ($application && ! ($application->build_pack === 'dockercompose' && $environment_variable->isGeneratedMagicVariable())) {
                        // The preview copy is part of the same change, so it gets no audit rows of its own.
                        $usesProductionValue = $application->settings?->use_production_values_in_previews !== false
                            && $environment_variable->copyValueToPreview !== false;
                        // forceFill: is_production_value_copy is not fillable.
                        $preview = (new ModelsEnvironmentVariable)->forceFill([
                            'key' => $environment_variable->key,
                            // Without production values, the copy only shows which keys the previews need.
                            'value' => $usesProductionValue ? $environment_variable->value : '',
                            'is_production_value_copy' => $usesProductionValue && filled($environment_variable->value),
                            'is_multiline' => $environment_variable->is_multiline ?? false,
                            'is_literal' => $environment_variable->is_literal ?? false,
                            'is_runtime' => $environment_variable->is_runtime ?? false,
                            'is_buildtime' => $environment_variable->is_buildtime ?? false,
                            'is_required' => $environment_variable->is_required ?? false,
                            'is_shown_once' => $environment_variable->is_shown_once ?? false,
                            'comment' => $environment_variable->comment,
                            'compose_services' => $environment_variable->compose_services,
                            'resourceable_type' => Application::class,
                            'resourceable_id' => $environment_variable->resourceable_id,
                            'is_preview' => true,
                        ]);
                        $preview->withoutAuditLogging(fn () => $preview->save());
                    }
                }
            }
        });

        static::updated(function (ModelsEnvironmentVariable $environmentVariable) {
            // The Domains page owns the endpoint URLs, so a changed endpoint variable changes its domain.
            if (
                $environmentVariable->resourceable_type === Service::class
                && ! $environmentVariable->is_preview
                && $environmentVariable->wasChanged('value')
                && ServiceEndpoints::isEndpointVariable($environmentVariable->key)
            ) {
                Service::find($environmentVariable->resourceable_id)?->applications
                    ->each->applyServiceEndpointVariable($environmentVariable->key, $environmentVariable->value);
            }
        });

        static::saving(function (ModelsEnvironmentVariable $environmentVariable) {
            ManagedResources::guardVariable($environmentVariable);
            // A lock is permanent: no UI, API, or MCP path can unlock a variable and show its value again.
            if ($environmentVariable->exists && $environmentVariable->getOriginal('is_shown_once')) {
                $environmentVariable->is_shown_once = true;
            }
            if ($environmentVariable->preserve_compose_null && $environmentVariable->isDirty('value') && $environmentVariable->value !== null) {
                $environmentVariable->preserve_compose_null = false;
            }
            if ($environmentVariable->isDirty('value')) {
                ValidationPatterns::rejectNulByteInEnvironmentVariableValue($environmentVariable->value);
            }
            $environmentVariable->authorizeAddedSharedVariableReferences();
            // A changed preview value is the user's own value, not the copy of production.
            if ($environmentVariable->exists && $environmentVariable->is_preview && $environmentVariable->isDirty('value')) {
                $environmentVariable->is_production_value_copy = false;
            }
            $composeServices = collect($environmentVariable->compose_services ?? [])->filter(fn (mixed $name): bool => filled($name))->map(fn (mixed $name): string => (string) $name)->unique()->values()->all();
            $environmentVariable->compose_services = $composeServices === [] ? null : $composeServices;
            $environmentVariable->updateIsShared();
        });
        static::updated(function (ModelsEnvironmentVariable $environmentVariable) {
            if ($environmentVariable->is_shown_once && $environmentVariable->wasChanged(['key', 'value', 'is_shown_once'])) {
                $environmentVariable->forgetGeneratedComposeOfResource();
            }
        });
        static::deleted(function (ModelsEnvironmentVariable $environmentVariable) {
            if ($environmentVariable->is_shown_once) {
                $environmentVariable->forgetGeneratedComposeOfResource();
            }
        });
    }

    /**
     * The generated Compose file of the resource holds the previous value of this locked variable, which the display
     * redaction no longer knows. It is cleared, and the next parse writes it again.
     */
    public function forgetGeneratedComposeOfResource(): void
    {
        match ($this->resourceable_type) {
            (new Application)->getMorphClass() => Application::query()->whereKey($this->resourceable_id)->whereNotNull('docker_compose')->update(['docker_compose' => null]),
            (new Service)->getMorphClass() => Service::forgetGeneratedCompose(Service::query()->whereKey($this->resourceable_id)),
            default => null,
        };
    }

    public function isGeneratedMagicVariable(): bool
    {
        return str_starts_with($this->key, 'SERVICE_')
            && in_array(parseCommandFromMagicEnvVariable($this->key)->value(), self::GENERATED_MAGIC_VARIABLE_COMMANDS, true);
    }

    public function preservesLegacyComposeNull(): bool
    {
        return $this->preserve_compose_null && $this->value === null;
    }

    public function service()
    {
        return $this->belongsTo(Service::class);
    }

    /**
     * The variables of one resource and preview flag that have the given key.
     */
    public function scopeForResourceKey(Builder $query, string $resourceableType, int $resourceableId, bool $isPreview, string $key): Builder
    {
        return $query->where('resourceable_type', $resourceableType)
            ->where('resourceable_id', $resourceableId)
            ->where('is_preview', $isPreview)
            ->where('key', $key);
    }

    /**
     * The other variables of this resource and preview flag that have the given key (by default its own key).
     */
    public function sameKeyVariables(?string $key = null): Builder
    {
        return static::query()
            ->forResourceKey($this->resourceable_type, $this->resourceable_id, (bool) $this->is_preview, $key ?? $this->key)
            ->whereKeyNot($this->getKey());
    }

    /**
     * The table has no unique index on resource and key, so two requests that create the same key at the
     * same time (parallel Compose parses or saves) could both insert it. Inserts of one key wait for each
     * other, and a second row is refused like a unique index refuses it, so firstOrCreate() returns the
     * existing row.
     */
    protected function performInsert(Builder $query)
    {
        if ($this->resourceable_type === null || $this->resourceable_id === null) {
            return parent::performInsert($query);
        }

        $connection = $this->getConnection();

        return $connection->transaction(function () use ($connection, $query) {
            if ($connection->getDriverName() === 'pgsql') {
                // Held until the transaction commits, so the next insert of this key sees this row.
                $connection->select('select pg_advisory_xact_lock(hashtextextended(?, 0))', [
                    "environment_variables:{$this->resourceable_type}:{$this->resourceable_id}:".(int) (bool) $this->is_preview.":{$this->key}",
                ]);
            }

            if ($this->sameKeyVariables()->exists()) {
                throw new UniqueConstraintViolationException(
                    $connection->getName(),
                    'insert into "environment_variables"',
                    [],
                    new PDOException("Environment variable {$this->key} already exists."),
                );
            }

            return parent::performInsert($query);
        });
    }

    public function scopeWithoutBuildpackControlVariables(Builder $query): Builder
    {
        foreach (self::BUILDPACK_CONTROL_VARIABLE_PREFIXES as $prefix) {
            $query->where('key', 'not like', "{$prefix}%");
        }

        return $query;
    }

    public function scopeWithoutBuildOnlyBuildpackControlVariables(Builder $query): Builder
    {
        return $query->where(function (Builder $query) {
            $query->whereIn('key', self::RUNTIME_BUILDPACK_CONTROL_VARIABLES)
                ->orWhere(fn (Builder $query) => $query->withoutBuildpackControlVariables());
        });
    }

    public static function isBuildpackControlKey(?string $key): bool
    {
        if (blank($key)) {
            return false;
        }

        foreach (self::BUILDPACK_CONTROL_VARIABLE_PREFIXES as $prefix) {
            if (str($key)->startsWith($prefix)) {
                return true;
            }
        }

        return false;
    }

    protected function value(): Attribute
    {
        return Attribute::make(
            get: fn (?string $value = null) => $this->get_environment_variables($value),
            set: fn (?string $value = null) => $this->set_environment_variables($value),
        );
    }

    /**
     * Get the parent resourceable model.
     */
    public function resourceable()
    {
        return $this->morphTo();
    }

    public function resource()
    {
        return $this->resourceable;
    }

    /**
     * The value that the container gets: the old escaped form for variables saved before exact
     * escaping, otherwise the resolved value without escaping.
     */
    public function realValue(): Attribute
    {
        return Attribute::make(
            get: fn () => $this->resolveRealValue(),
        );
    }

    /**
     * Whether this variable has the same value as the other variable. Resolved values are compared too,
     * so different references to one shared variable, such as {{team.KEY}} and {{ team.KEY }}, are the same value.
     */
    public function hasSameValueAs(?self $other): bool
    {
        if (! $other) {
            return false;
        }

        return $this->value === $other->value
            || $this->resolveRealValue(escapeLegacyValue: false) === $other->resolveRealValue(escapeLegacyValue: false);
    }

    /**
     * Resolved value for display and copy. References to locked shared variables, and to shared
     * variables whose value the user cannot read, keep their reference text.
     */
    public function displayRealValue(): ?string
    {
        return $this->resolveRealValue(revealLockedSharedVariables: false, canReveal: self::sharedVariablesReadableBy(auth()->user()));
    }

    /**
     * Filter for the shared variables whose value the user can read. Without a user, none.
     *
     * @return Closure(SharedEnvironmentVariable): bool
     */
    public static function sharedVariablesReadableBy(?User $user): Closure
    {
        return fn (SharedEnvironmentVariable $shared): bool => $user !== null && Gate::forUser($user)->allows('viewSensitive', $shared);
    }

    /**
     * @param  Collection<int, SharedEnvironmentVariable>|null  $sharedVariables
     * @param  (Closure(SharedEnvironmentVariable): bool)|null  $canReveal
     */
    private function resolveRealValue(bool $revealLockedSharedVariables = true, bool $escapeLegacyValue = true, ?Collection $sharedVariables = null, ?Closure $canReveal = null): ?string
    {
        if (! $this->relationLoaded('resourceable')) {
            $this->load('resourceable');
        }
        $resource = $this->resourceable;
        if (! $resource) {
            return null;
        }

        // Load relationships needed for shared variable resolution
        if (! $resource->relationLoaded('environment')) {
            $resource->load('environment');
        }
        if (! $resource->relationLoaded('server') && method_exists($resource, 'server')) {
            $resource->load('server');
        }
        if (! $resource->relationLoaded('destination') && method_exists($resource, 'destination')) {
            $resource->load('destination.server');
        }

        $value = $this->get_real_environment_variables_internal($this->value, $resource, null, $revealLockedSharedVariables, $sharedVariables, $canReveal);

        if ($value === null || ! $escapeLegacyValue || ! $this->uses_legacy_escaping) {
            return $value;
        }

        return method_exists($resource, 'useExactEscaping') && $resource->useExactEscaping($this) ? $value : $this->legacyEscapedValue($value);
    }

    /**
     * The escaping used before exact escaping.
     */
    private function legacyEscapedValue(string $value): string
    {
        // Skip escaping for valid JSON objects/arrays to prevent quote corruption (see #6160)
        if (json_validate($value) && (str_starts_with($value, '{') || str_starts_with($value, '['))) {
            return $value;
        }

        return $this->is_literal || $this->is_multiline
            ? '\''.$value.'\''
            : escapeEnvVariables($value);
    }

    protected function isReallyRequired(): Attribute
    {
        return Attribute::make(
            get: fn () => $this->is_required && str($this->real_value)->isEmpty(),
        );
    }

    protected function isBuildpackControl(): Attribute
    {
        return Attribute::make(
            get: fn () => self::isBuildpackControlKey($this->key),
        );
    }

    protected function isCoolify(): Attribute
    {
        return Attribute::make(
            get: function () {
                if (str($this->key)->startsWith('SERVICE_')) {
                    return true;
                }

                return false;
            }
        );
    }

    protected function isShared(): Attribute
    {
        return Attribute::make(
            get: fn () => $this->isSharedReference(),
        );
    }

    private function isSharedReference(): bool
    {
        if (blank($this->value)) {
            return false;
        }

        $types = implode('|', SHARED_VARIABLE_TYPES);

        return preg_match('/^{{\s*(?:'.$types.')\..*}}$/s', trim($this->value)) === 1;
    }

    /**
     * @param  (Closure(SharedEnvironmentVariable): bool)|null  $canReveal  Resolve only the shared variables that pass this filter.
     */
    public function get_real_environment_variables_with_server(?string $environment_variable = null, $resource = null, $server = null, bool $revealLockedSharedVariables = true, ?Closure $canReveal = null)
    {
        return $this->get_real_environment_variables_internal($environment_variable, $resource, $server, $revealLockedSharedVariables, canReveal: $canReveal);
    }

    public function getResolvedValueWithServer($server = null)
    {
        if (! $this->relationLoaded('resourceable')) {
            $this->load('resourceable');
        }
        $resource = $this->resourceable;
        if (! $resource) {
            return null;
        }

        // Load relationships needed for shared variable resolution
        if (! $resource->relationLoaded('environment')) {
            $resource->load('environment');
        }
        if (! $resource->relationLoaded('server') && method_exists($resource, 'server')) {
            $resource->load('server');
        }
        if (! $resource->relationLoaded('destination') && method_exists($resource, 'destination')) {
            $resource->load('destination.server');
        }

        $real_value = $this->get_real_environment_variables_internal($this->value, $resource, $server);

        // Skip escaping for valid JSON objects/arrays to prevent quote corruption (see #6160)
        if (json_validate($real_value) && (str_starts_with($real_value, '{') || str_starts_with($real_value, '['))) {
            return $real_value;
        }

        if ($this->is_literal || $this->is_multiline) {
            $real_value = '\''.$real_value.'\'';
        } else {
            $real_value = escapeEnvVariables($real_value);
        }

        return $real_value;
    }

    /** @return array<int, string> */
    /**
     * @param  Collection<int, SharedEnvironmentVariable>|null  $sharedVariables  Preloaded shared variables, to avoid one query per reference.
     */
    public function logRedactionValues(?Collection $sharedVariables = null): array
    {
        $resolvedValue = $this->resolveRealValue(escapeLegacyValue: false, sharedVariables: $sharedVariables);
        if (! is_string($resolvedValue) || $resolvedValue === '') {
            return [];
        }

        // Build-time paths still write the old escaped form, so redact both forms.
        $value = $this->legacyEscapedValue($resolvedValue);
        $values = [$value, $resolvedValue, ...self::shellQuotedForms($resolvedValue), ...self::shellQuotedForms($value)];
        if ($this->is_multiline || $this->is_literal) {
            $unquoted = str_starts_with($value, "'") && str_ends_with($value, "'")
                ? substr($value, 1, -1)
                : $value;
            $values = array_merge($values, self::logRedactionVariants($unquoted, (bool) $this->is_multiline));
        }

        return array_values(array_unique(array_filter($values, static fn (string $item): bool => $item !== '')));
    }

    /**
     * @param  array<array-key, mixed>  $secrets
     * @return array<int, string>
     */
    public static function remoteSecretLogRedactionValues(array $secrets): array
    {
        return collect($secrets)
            ->filter(static fn (mixed $secret): bool => is_string($secret) && $secret !== '')
            ->flatMap(static fn (string $secret): array => [
                ...self::logRedactionVariants($secret, preg_match('/\r|\n/', $secret) === 1),
                RemoteSecretValueFormatter::composeFile($secret),
            ])
            ->filter(static fn (string $item): bool => $item !== '')
            ->unique()
            ->values()
            ->all();
    }

    /**
     * Also covers the value inside a quoted argument such as 'KEY=value'.
     *
     * @return array<int, string>
     */
    private static function logRedactionVariants(string $value, bool $splitLines): array
    {
        $values = [
            $value,
            escapeBashEnvValue($value),
            ...self::shellQuotedForms($value),
            str_replace(["\r\n", "\r", "\n"], ['\\n', '\\n', '\\n'], $value),
        ];
        if ($splitLines) {
            $values = array_merge($values, preg_split('/\r\n|\r|\n/', $value) ?: []);
        }

        return $values;
    }

    /**
     * The value inside the quotes of a command, and inside the quotes of the command that runs it in the helper container.
     *
     * @return array<int, string>
     */
    private static function shellQuotedForms(string $value): array
    {
        $once = str_replace("'", "'\\''", $value);

        return $once === $value ? [] : [$once, str_replace("'", "'\\''", $once)];
    }

    /**
     * Collect the values to hide in a resource's logs.
     *
     * Locked values, database passwords, and resolved remote secrets are always hidden,
     * whatever their length. Other values are hidden unless the resource limits log redaction
     * to locked values only.
     *
     * Remote secrets are fetched at most once per call, and only when a variable references one.
     * Callers that already hold the fetched values, such as deployments, pass $resolveRemoteSecrets = false.
     *
     * @return array{known: array<int, string>, locked: array<int, string>}
     */
    public static function logRedactionSecretsFor(Application|Service|StandalonePostgresql|StandaloneRedis|StandaloneMongodb|StandaloneMysql|StandaloneMariadb|StandaloneKeydb|StandaloneDragonfly|StandaloneClickhouse|StandaloneInfluxdb|StandaloneSqlite|NodeWorkload|null $resource, bool $includePreview = false, bool $resolveRemoteSecrets = true): array
    {
        if ($resource === null) {
            return ['known' => [], 'locked' => []];
        }

        $isDatabase = ! $resource instanceof Application && ! $resource instanceof Service && ! $resource instanceof NodeWorkload;
        $secrets = ['known' => [], 'locked' => []];
        if ($isDatabase) {
            foreach (array_keys($resource->getAttributes()) as $attribute) {
                if (str_contains($attribute, 'password') || str_ends_with($attribute, '_token')) {
                    $value = $resource->getAttribute($attribute);
                    if (is_string($value) && $value !== '') {
                        $secrets['locked'][] = $value;
                    }
                }
            }
        }

        if ($resource instanceof Application && filled($resource->git_https_password)) {
            $secrets['locked'][] = $resource->git_https_password;
            $secrets['locked'][] = $resource->gitHttpsCredentialBasicToken();
        }

        $variables = collect($isDatabase ? $resource->runtime_environment_variables : $resource->environment_variables);
        if ($includePreview && $resource instanceof Application) {
            $variables = $variables->merge($resource->environment_variables_preview ?? []);
        }
        if ($variables->isEmpty()) {
            return $secrets;
        }

        // Load the resource relations once and share them, so each variable does not load its own copy.
        $resource->loadMissing('environment.project.team');
        if (method_exists($resource, 'server')) {
            $resource->loadMissing('server');
        }
        if (method_exists($resource, 'destination')) {
            $resource->loadMissing('destination.server');
        }
        // Use copies so the resource's own loaded variables do not get a reference back to the resource.
        $variables = $variables->map(fn (self $variable): self => (clone $variable)->setRelation('resourceable', $resource));
        $sharedVariables = self::sharedVariablesReferencedBy($variables, $resource->team()?->id);

        $redactAllValues = $resource->redactsAllEnvValuesInLogs();
        $unresolvedKeys = [];
        $remoteSecretFailure = null;
        foreach ($variables as $variable) {
            // Cluster applications do not resolve secret manager references.
            if ($resolveRemoteSecrets && ! $resource instanceof NodeWorkload) {
                $secrets['locked'] = array_merge(
                    $secrets['locked'],
                    self::remoteSecretLogRedactionValuesFor($resource, $variable, $sharedVariables, $remoteSecretFailure, $unresolvedKeys),
                );
            }
            // A secret file of a cluster application is always hidden, like a locked variable.
            if ($variable->isLockedForLogs($sharedVariables) || $variable->is_file_secret) {
                $secrets['locked'] = array_merge($secrets['locked'], $variable->logRedactionValues($sharedVariables));
            } elseif ($redactAllValues) {
                $values = array_filter($variable->logRedactionValues($sharedVariables), fn (string $value): bool => ! self::isPlainLogValue($variable->key, $value));
                $secrets['known'] = array_merge($secrets['known'], $values);
            }
        }

        if ($remoteSecretFailure !== null) {
            Log::warning('Could not resolve remote secrets for log redaction; their resolved values are not hidden.', [
                'resource_type' => $resource->getMorphClass(),
                'resource_uuid' => $resource->uuid,
                'variables' => array_values(array_unique($unresolvedKeys)),
                'exception' => $remoteSecretFailure::class,
            ]);
        }

        return $secrets;
    }

    /**
     * An unlocked value that cannot be a secret, so redacting it in logs only hides useful text:
     * numbers and IP addresses (chat IDs, ports, hosts), environment names, and the domains that
     * Coolify generates. A key that looks sensitive keeps its value redacted whatever its shape.
     */
    private static function isPlainLogValue(string $key, string $value): bool
    {
        if (preg_match('/PASS|SECRET|TOKEN|KEY|AUTH|CRED|PRIVATE|SALT|SIGN|CERT|DSN|PIN|OTP|SESSION|COOKIE/i', $key) === 1) {
            return false;
        }
        if (str_starts_with($key, 'SERVICE_URL_') || str_starts_with($key, 'SERVICE_FQDN_')) {
            return true;
        }

        return preg_match('/^[0-9][0-9.:]*$/', $value) === 1
            || in_array(strtolower($value), ['production', 'development', 'localhost'], true);
    }

    /**
     * Resolved remote secret values of a variable; these are always hidden.
     *
     * When the references cannot be resolved, export still works: the reference text and any keys
     * that did resolve are hidden, and the variable is reported. After a failed or empty fetch the
     * source is not asked again.
     *
     * @param  Collection<int, SharedEnvironmentVariable>|null  $sharedVariables
     * @param  array<int, string>  $unresolvedKeys
     * @return array<int, string>
     */
    private static function remoteSecretLogRedactionValuesFor(Application|Service|StandalonePostgresql|StandaloneRedis|StandaloneMongodb|StandaloneMysql|StandaloneMariadb|StandaloneKeydb|StandaloneDragonfly|StandaloneClickhouse|StandaloneInfluxdb|StandaloneSqlite $resource, self $variable, ?Collection $sharedVariables, ?RemoteSecretException &$failure, array &$unresolvedKeys): array
    {
        // Cheap check first, so variables without references never query or contact a source.
        $value = $variable->resolveRealValue(escapeLegacyValue: false, sharedVariables: $sharedVariables);
        if (! RemoteSecretReferences::containsReference($value) || ! $resource->environmentVariableUsesSecretManager($variable)) {
            return [];
        }

        if ($failure === null || $resource->resolvedSecretManagerValuesForRedaction() !== []) {
            try {
                return self::remoteSecretLogRedactionValues([$resource->resolveSecretManagerEnvironmentVariableValue($variable)]);
            } catch (RemoteSecretException $e) {
                $failure = $e;
            }
        }

        $unresolvedKeys[] = $variable->key;
        $available = array_intersect_key($resource->resolvedSecretManagerValuesForRedaction(), array_flip(RemoteSecretReferences::referencedKeys($value)));

        return [...self::remoteSecretLogRedactionValues(array_values($available)), ...$variable->logRedactionValues($sharedVariables)];
    }

    /**
     * The secret entry of a `workload.deploy.v1` revision (decision 0008 amendment): the bare value when
     * the file keeps the Sentinel default (root, 0444), so the configuration hash of such a revision
     * does not change, else the value with the fields that are set. The mode is an integer.
     *
     * @return string|array{value: string, uid?: int, gid?: int, mode?: int}
     */
    public function secretFileEntry(string $value): string|array
    {
        $owner = array_filter([
            'uid' => $this->secret_file_uid,
            'gid' => $this->secret_file_gid,
            'mode' => filled($this->secret_file_mode) ? (int) octdec($this->secret_file_mode) : null,
        ], fn (?int $field): bool => $field !== null);

        return $owner === [] ? $value : ['value' => $value, ...$owner];
    }

    /**
     * A variable is locked when it is locked itself or references a locked shared variable.
     *
     * @param  Collection<int, SharedEnvironmentVariable>|null  $sharedVariables  Preloaded shared variables of the resource's team.
     */
    public function isLockedForLogs(?Collection $sharedVariables = null): bool
    {
        if ($this->is_shown_once) {
            return true;
        }

        $references = self::sharedVariableReferences($this->value);
        if ($references === []) {
            return false;
        }

        $sharedVariables ??= self::sharedVariablesReferencedBy(collect([$this]), $this->resourceable?->team()?->id);
        if ($sharedVariables === null) {
            return true;
        }

        return $sharedVariables->contains(fn (SharedEnvironmentVariable $shared): bool => $shared->is_shown_once
            && in_array(['type' => $shared->type, 'key' => $shared->key], $references, true));
    }

    /**
     * Load every shared variable that the given variables reference, with one query.
     *
     * @param  Collection<int, self>  $variables
     * @return Collection<int, SharedEnvironmentVariable>|null Null when the team is unknown.
     */
    private static function sharedVariablesReferencedBy(Collection $variables, ?int $teamId): ?Collection
    {
        if ($teamId === null) {
            return null;
        }

        $keys = $variables
            ->flatMap(fn (self $variable): array => self::sharedVariableReferences($variable->value))
            ->pluck('key')
            ->unique()
            ->values();

        return $keys->isEmpty()
            ? collect()
            : SharedEnvironmentVariable::query()->where('team_id', $teamId)->whereIn('key', $keys)->get();
    }

    /**
     * @return array<int, array{type: string, key: string}>
     */
    private static function sharedVariableReferences(?string $value): array
    {
        preg_match_all(SHARED_VARIABLE_REFERENCE_PATTERN, (string) $value, $matches, PREG_SET_ORDER);

        return array_map(fn (array $match): array => ['type' => $match[1], 'key' => $match[2]], $matches);
    }

    /**
     * A user can only add a reference to a shared variable whose value they can read, because the
     * resource gets the resolved value. References that the stored value already has are kept, so
     * the other fields stay editable. Queue jobs and console commands have no user.
     *
     * @throws ValidationException
     */
    private function authorizeAddedSharedVariableReferences(): void
    {
        if ($this->isDirty('value')) {
            self::authorizeAddedSharedVariableReferencesIn($this->resourceable, $this->exists ? $this->getOriginal('value') : null, $this->value, 'value');
        }
    }

    /**
     * Rejects references to shared variables that are new in $value and that the logged-in user cannot read.
     * Also used for compose files, where the parser resolves the same references.
     *
     * Without a logged-in user, nobody can be checked. $denyWithoutUser rejects every new reference then: use it
     * for content that a user did not save, such as a Compose file that a deployment reads from the repository.
     * $denyEveryNewReference rejects every new reference also with a user: use it for content that is saved
     * without an action of the user, such as a Compose file that is loaded when the user opens a page.
     * $actor is the user to check when it is not the logged-in user.
     *
     * @throws ValidationException
     */
    public static function authorizeAddedSharedVariableReferencesIn(?Model $resource, ?string $storedValue, ?string $value, string $field, bool $denyWithoutUser = false, bool $denyEveryNewReference = false, ?User $actor = null): void
    {
        $user = $denyEveryNewReference ? null : ($actor ?? auth()->user());
        $denyWithoutUser = $denyWithoutUser || $denyEveryNewReference;
        if (! str_contains((string) $value, '{{') || (! $user instanceof User && ! $denyWithoutUser)) {
            return;
        }

        $storedReferences = self::sharedVariableReferences($storedValue);
        foreach (self::sharedVariableReferences($value) as $reference) {
            if (! in_array($reference['type'], SHARED_VARIABLE_TYPES, true) || in_array($reference, $storedReferences, true)) {
                continue;
            }

            if ($denyEveryNewReference) {
                throw ValidationException::withMessages([
                    $field => "It adds a reference to the shared variable {$reference['type']}.{$reference['key']}. Check the Docker Compose file, then load it with the Load compose button.",
                ]);
            }
            if (! $user instanceof User) {
                throw ValidationException::withMessages([
                    $field => "It adds a reference to the shared variable {$reference['type']}.{$reference['key']}, and no user is logged in to check that the reference is allowed. Load the Docker Compose file in Coolify as a user who can read the variable, then deploy again.",
                ]);
            }

            $scope = self::sharedVariableScope($resource, $reference['type']);
            if ($scope === null || Gate::forUser($user)->denies('viewSensitive', $scope)) {
                $name = "{$reference['type']}.{$reference['key']}";

                throw ValidationException::withMessages([
                    $field => self::isBlockedOnlyByTokenScope($user, $scope)
                        ? "This API token is limited to selected projects, environments, or resources, so it cannot reference the {$reference['type']} shared variable {$name}. Use a token for the whole team."
                        : "You cannot reference the shared variable {$name}, because you cannot read its value.",
                ]);
            }
        }
    }

    /**
     * Rejects a move or clone of the resource into $environment when the resource references environment (or, in
     * another project, project) shared variables that the logged-in user cannot read there. The stored references
     * resolve against the new environment and project after the move.
     *
     * @throws ValidationException
     */
    public static function authorizeSharedVariableReferencesInEnvironment(Model $resource, Environment $environment): void
    {
        $user = auth()->user();
        if (! $user instanceof User) {
            return;
        }

        $types = ['environment'];
        if ((int) $environment->project_id !== (int) data_get($resource, 'environment.project_id')) {
            $types[] = 'project';
        }
        $target = fn (string $type): SharedEnvironmentVariable => new SharedEnvironmentVariable([
            'type' => $type,
            'team_id' => $environment->project?->team_id,
            'project_id' => $environment->project_id,
            'environment_id' => $environment->id,
        ]);
        $deniedTypes = array_values(array_filter($types, fn (string $type): bool => Gate::forUser($user)->denies('viewSensitive', $target($type))));
        if ($deniedTypes === []) {
            return;
        }

        $values = static::query()
            ->where('resourceable_type', $resource->getMorphClass())
            ->where('resourceable_id', $resource->getKey())
            ->pluck('value');
        if ($resource instanceof Application || $resource instanceof Service) {
            $values->push(self::composeReferenceText($resource->docker_compose_raw));
        }
        foreach (self::sharedVariableReferences($values->implode("\n")) as $reference) {
            if (in_array($reference['type'], $deniedTypes, true)) {
                throw ValidationException::withMessages([
                    'environment_uuid' => "The resource references the shared variable {$reference['type']}.{$reference['key']}, and you cannot read the {$reference['type']} variables of the target environment.",
                ]);
            }
        }
    }

    /**
     * Rejects new shared variable references in a Docker Compose file, like authorizeAddedSharedVariableReferencesIn().
     * The parser resolves references in the decoded YAML values, so escapes such as "\u007b" are decoded first.
     *
     * @throws ValidationException
     */
    public static function authorizeAddedSharedVariableReferencesInCompose(?Model $resource, ?string $storedCompose, ?string $compose, bool $denyWithoutUser = false, bool $denyEveryNewReference = false, ?User $actor = null): void
    {
        self::authorizeAddedSharedVariableReferencesIn($resource, self::composeReferenceText($storedCompose), self::composeReferenceText($compose), 'docker_compose_raw', $denyWithoutUser, $denyEveryNewReference, $actor);
    }

    /**
     * The raw Compose text, followed by every string key and value of the decoded YAML. Shared variable
     * references in this text are the references that the parser can resolve.
     *
     * YAML aliases repeat a node without copying the text, so the walk stops after a fixed number of nodes.
     *
     * @throws ValidationException when the decoded YAML has more nodes than the walk visits
     */
    public static function composeReferenceText(?string $compose): ?string
    {
        if (blank($compose)) {
            return $compose;
        }

        try {
            $decoded = parseDockerComposeYaml($compose);
        } catch (\Throwable) {
            return $compose;
        }

        $strings = [];
        $budget = self::COMPOSE_REFERENCE_NODE_LIMIT;
        $collect = function (mixed $node) use (&$collect, &$strings, &$budget): void {
            if (--$budget < 0) {
                throw ValidationException::withMessages([
                    'docker_compose_raw' => 'The Docker Compose file has too many values after its YAML aliases are expanded.',
                ]);
            }
            if (is_string($node)) {
                $strings[] = $node;
            } elseif (is_array($node)) {
                foreach ($node as $key => $value) {
                    $collect($key);
                    $collect($value);
                }
            }
        };
        $collect($decoded);

        return implode("\n", [$compose, ...$strings]);
    }

    /**
     * True when the user is an admin who can read team and server variables, but the API token of the request
     * is limited to selected projects, environments, or resources.
     */
    private static function isBlockedOnlyByTokenScope(User $user, ?SharedEnvironmentVariable $scope): bool
    {
        return $scope !== null
            && in_array($scope->type, ['team', 'server'], true)
            && data_get($user->currentAccessToken(), 'scopes') !== null
            && $user->isAdminOfTeam((int) $scope->team_id);
    }

    /**
     * An unsaved shared variable of the given type for the resource. The policy decides by the
     * scope, so a reference to a key that does not exist yet is checked like an existing one.
     */
    private static function sharedVariableScope(?Model $resource, string $type): ?SharedEnvironmentVariable
    {
        $teamId = $resource?->team()?->id;
        if ($teamId === null) {
            return null;
        }

        $environment = data_get($resource, 'environment');

        return new SharedEnvironmentVariable([
            'type' => $type,
            'team_id' => $teamId,
            'project_id' => data_get($environment, 'project_id'),
            'environment_id' => data_get($environment, 'id'),
        ]);
    }

    public function resolveReferencedValue(): ?string
    {
        $value = $this->value;

        if ($this->is_literal || blank($value) || ! str($value)->startsWith('$')) {
            return $value;
        }

        $referencedKey = str($value)->after('$')->trim('{}')->value();

        return static::where('resourceable_type', $this->resourceable_type)
            ->where('resourceable_id', $this->resourceable_id)
            ->where('is_preview', (bool) $this->is_preview)
            ->where('is_shown_once', false)
            ->where('key', $referencedKey)
            ->first()?->value ?? $value;
    }

    /**
     * @param  Collection<int, SharedEnvironmentVariable>|null  $sharedVariables
     * @param  (Closure(SharedEnvironmentVariable): bool)|null  $canReveal
     */
    private function get_real_environment_variables_internal(?string $environment_variable = null, $resource = null, $serverOverride = null, bool $revealLockedSharedVariables = true, ?Collection $sharedVariables = null, ?Closure $canReveal = null)
    {
        if (is_null($environment_variable) || $environment_variable === '' || is_null($resource)) {
            return $environment_variable;
        }
        $environment_variable = self::withoutEdgeLineBreaks($environment_variable);
        preg_match_all(SHARED_VARIABLE_REFERENCE_PATTERN, $environment_variable, $references, PREG_SET_ORDER);
        foreach ($references as [$reference, $type, $variable]) {
            if (! in_array($type, SHARED_VARIABLE_TYPES, true)) {
                continue;
            }
            $id = null;
            if ($type === 'environment') {
                $id = $resource->environment->id;
            } elseif ($type === 'project') {
                $id = $resource->environment->project->id;
            } elseif ($type === 'team') {
                $id = $resource->team()->id;
            } elseif ($type === 'server') {
                if ($serverOverride) {
                    $id = $serverOverride->id;
                } elseif (isset($resource->server) && $resource->server) {
                    $id = $resource->server->id;
                } elseif (isset($resource->destination) && $resource->destination && isset($resource->destination->server)) {
                    $id = $resource->destination->server->id;
                }
            }
            if (is_null($id)) {
                continue;
            }
            $found = $sharedVariables !== null
                ? $sharedVariables->first(fn (SharedEnvironmentVariable $shared): bool => $shared->type === $type
                    && $shared->key === $variable
                    && (int) $shared->{"{$type}_id"} === (int) $id)
                : SharedEnvironmentVariable::where('type', $type)
                    ->where('key', $variable)
                    ->where('team_id', $resource->team()->id)
                    ->where("{$type}_id", $id)
                    ->first();
            if ($found && ($revealLockedSharedVariables || ! $found->is_shown_once) && ($canReveal === null || $canReveal($found))) {
                $environment_variable = str_replace($reference, $found->value, $environment_variable);
            }
        }

        return $environment_variable;
    }

    private function get_environment_variables(?string $environment_variable = null): ?string
    {
        if (! $environment_variable) {
            return null;
        }

        return self::withoutEdgeLineBreaks(decrypt($environment_variable));
    }

    /**
     * Single-line values lose the line breaks at their edges, which a paste often adds. Spaces
     * and tabs stay, because they can be part of a value such as a password (#4734). Multiline
     * content (a private key, a certificate, a config file) is kept as it is, because tools such
     * as OpenSSH reject a key without its trailing newline.
     */
    public static function withoutEdgeLineBreaks(string $value): string
    {
        $trimmed = trim($value, "\r\n");

        return str_contains($trimmed, "\n") ? $value : $trimmed;
    }

    private function set_environment_variables(?string $environment_variable = null): ?string
    {
        if (is_null($environment_variable)) {
            return null;
        }

        return encrypt(self::withoutEdgeLineBreaks($environment_variable));
    }

    protected function key(): Attribute
    {
        return Attribute::make(
            set: fn (string $value) => ValidationPatterns::validatedEnvironmentVariableKey(
                ValidationPatterns::normalizeEnvironmentVariableKey($value)
            ),
        );
    }

    protected function updateIsShared(): void
    {
        $this->is_shared = $this->isSharedReference();
    }
}
