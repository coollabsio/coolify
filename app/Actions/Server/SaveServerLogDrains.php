<?php

namespace App\Actions\Server;

use App\Enums\LogDrainType;
use App\Models\Server;
use App\Services\LogDrain\LegacyLogDrainFields;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the log drain of a server: the active type (`logdrain_type`) and the fields of every type
 * (`logdrain_config`). The Livewire page (Livewire\Server\LogDrains) and its Svelte version
 * (Web\Server\ServerLogDrainsController) use this action. The caller authorizes `update` and validates the config
 * with rules() first.
 *
 * The Svelte page still sends the flat fields of the page before the type and config model (LEGACY_FIELDS);
 * legacyValues() and fromLegacy() convert them.
 */
class SaveServerLogDrains
{
    use AsAction;

    /** The flat field of the Svelte page => the legacy server setting (LegacyLogDrainFields). */
    public const LEGACY_FIELDS = [
        'isLogDrainNewRelicEnabled' => 'is_logdrain_newrelic_enabled',
        'logDrainNewRelicLicenseKey' => 'logdrain_newrelic_license_key',
        'logDrainNewRelicBaseUri' => 'logdrain_newrelic_base_uri',
        'isLogDrainAxiomEnabled' => 'is_logdrain_axiom_enabled',
        'logDrainAxiomDatasetName' => 'logdrain_axiom_dataset_name',
        'logDrainAxiomApiKey' => 'logdrain_axiom_api_key',
        'logDrainAxiomDomain' => 'logdrain_axiom_domain',
        'isLogDrainCustomEnabled' => 'is_logdrain_custom_enabled',
        'logDrainCustomConfig' => 'logdrain_custom_config',
        'logDrainCustomConfigParser' => 'logdrain_custom_config_parser',
        'isLogDrainCloudwatchEnabled' => 'is_logdrain_cloudwatch_enabled',
        'logDrainCloudwatchRegion' => 'logdrain_cloudwatch_region',
        'logDrainCloudwatchGroup' => 'logdrain_cloudwatch_group',
        'logDrainCloudwatchStreamPrefix' => 'logdrain_cloudwatch_stream_prefix',
    ];

    /** Type => the enabled flag of the Svelte page. */
    public const LEGACY_ENABLED = [
        'newrelic' => 'isLogDrainNewRelicEnabled',
        'axiom' => 'isLogDrainAxiomEnabled',
        'custom' => 'isLogDrainCustomEnabled',
        'cloudwatch' => 'isLogDrainCloudwatchEnabled',
    ];

    /**
     * The form values: the fields of every type with their saved values. Secret fields are null for a user who
     * cannot update the server. An empty field shows its default.
     *
     * @return array<string, array<string, string|null>> type => field => value
     */
    public static function config(Server $server, bool $canUpdate): array
    {
        $settings = $server->settings;
        $config = [];
        foreach (LogDrainType::cases() as $type) {
            $saved = $settings->logDrainConfig($type);
            foreach ($type->driver()->fields() as $key => $field) {
                $value = $saved[$key] ?? null;
                if (($field['secret'] ?? false) && ! $canUpdate) {
                    $value = null;
                }
                $config[$type->value][$key] = filled($value) ? (string) $value : ($field['default'] ?? null);
            }
        }

        return $config;
    }

    /**
     * The validation rules of the config fields of the types. With $requireFields, the fields that the type needs
     * before it is enabled are required.
     *
     * @param  list<LogDrainType>  $types
     * @return array<string, list<mixed>>
     */
    public static function rules(array $types, bool $requireFields, string $prefix = 'logDrainConfig'): array
    {
        $rules = [];
        foreach ($types as $type) {
            foreach ($type->driver()->fields() as $key => $field) {
                $presence = $requireFields && ($field['required'] ?? false) ? 'required' : 'nullable';
                $rules["{$prefix}.{$type->value}.{$key}"] = [$presence, ...$field['rules']];
            }
        }

        return $rules;
    }

    /**
     * @param  list<LogDrainType>  $types
     * @return array<string, string>
     */
    public static function attributes(array $types, string $prefix = 'logDrainConfig'): array
    {
        $attributes = [];
        foreach ($types as $type) {
            foreach ($type->driver()->fields() as $key => $field) {
                $attributes["{$prefix}.{$type->value}.{$key}"] = $field['label'];
            }
        }

        return $attributes;
    }

    /**
     * Saves the typed values of every type. Empty values are not stored.
     *
     * @param  array<string, array<string, mixed>>  $config  type => field => value
     */
    public function handle(Server $server, array $config): void
    {
        $stored = [];
        foreach (LogDrainType::cases() as $type) {
            foreach (array_keys($type->driver()->fields()) as $key) {
                $value = data_get($config, "{$type->value}.{$key}");
                if (filled($value)) {
                    $stored[$type->value][$key] = $value;
                }
            }
        }
        $server->settings->logdrain_config = $stored === [] ? null : $stored;
        $server->settings->save();
    }

    /**
     * Enables a type with the given config (only one drain can be active, so it replaces the active one) and starts
     * the log drain service. The caller validates the config, with the required fields of the type.
     *
     * @param  array<string, array<string, mixed>>  $config
     */
    public static function enable(Server $server, LogDrainType $type, array $config): void
    {
        $server->settings->logdrain_type = $type;
        self::make()->handle($server, $config);
        self::audit($server, 'enabled', $type);
        StartLogDrain::run($server);
    }

    /**
     * Disables the active log drain and stops the log drain service.
     */
    public static function disable(Server $server, LogDrainType $type): void
    {
        $server->settings->logdrain_type = null;
        $server->settings->save();
        self::audit($server, 'disabled', $type);
        StopLogDrain::run($server);
    }

    public static function audit(Server $server, string $action, ?LogDrainType $type = null): void
    {
        auditLog("ui.server.log_drain.{$action}", [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'provider' => $type?->value,
        ]);
    }

    /**
     * The flat fields of the Svelte page with the saved values (config() for the fields, the enabled flags from
     * `logdrain_type`).
     *
     * @return array<string, mixed>
     */
    public static function legacyValues(Server $server, bool $canUpdate): array
    {
        $config = self::config($server, $canUpdate);
        $activeType = $server->settings->logdrain_type;
        $values = [];
        foreach (self::LEGACY_FIELDS as $field => $legacy) {
            if (isset(LegacyLogDrainFields::FLAGS[$legacy])) {
                $values[$field] = LegacyLogDrainFields::FLAGS[$legacy] === $activeType;

                continue;
            }
            [$type, $key] = LegacyLogDrainFields::FIELDS[$legacy];
            $values[$field] = $config[$type->value][$key] ?? null;
        }

        return $values;
    }

    /**
     * The enabled type and the config of the flat fields of the Svelte page.
     *
     * @param  array<string, mixed>  $form
     * @return array{type: LogDrainType|null, config: array<string, array<string, mixed>>}
     *
     * @throws ValidationException when more than one type is enabled
     */
    public static function fromLegacy(array $form): array
    {
        $enabled = array_keys(array_filter(self::LEGACY_ENABLED, fn (string $field): bool => (bool) ($form[$field] ?? false)));
        if (count($enabled) > 1) {
            throw ValidationException::withMessages([
                'logDrain' => 'Only one log drain can be enabled at a time. Disable the current log drain first.',
            ]);
        }

        $config = [];
        foreach (self::LEGACY_FIELDS as $field => $legacy) {
            if (isset(LegacyLogDrainFields::FIELDS[$legacy])) {
                [$type, $key] = LegacyLogDrainFields::FIELDS[$legacy];
                $config[$type->value][$key] = $form[$field] ?? null;
            }
        }

        return ['type' => LogDrainType::tryFrom($enabled[0] ?? ''), 'config' => $config];
    }

    /**
     * Validates a config for the Svelte page. The messages use the flat field names of the page.
     *
     * @param  array<string, array<string, mixed>>  $config
     *
     * @throws ValidationException
     */
    public static function validateLegacy(array $config, ?LogDrainType $requiredType = null): void
    {
        $rules = self::rules(LogDrainType::cases(), requireFields: false, prefix: 'config');
        if ($requiredType !== null) {
            $rules = [...$rules, ...self::rules([$requiredType], requireFields: true, prefix: 'config')];
        }
        $validator = Validator::make(['config' => $config], $rules, [], self::attributes(LogDrainType::cases(), 'config'));
        if ($validator->fails()) {
            $fieldNames = [];
            foreach (self::LEGACY_FIELDS as $field => $legacy) {
                if (isset(LegacyLogDrainFields::FIELDS[$legacy])) {
                    [$type, $key] = LegacyLogDrainFields::FIELDS[$legacy];
                    $fieldNames["config.{$type->value}.{$key}"] = $field;
                }
            }
            $messages = [];
            foreach ($validator->errors()->messages() as $key => $keyMessages) {
                $messages[$fieldNames[$key] ?? $key] = $keyMessages;
            }

            throw ValidationException::withMessages($messages);
        }
    }
}
