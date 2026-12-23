<?php

namespace App\Actions\Server;

use App\Enums\LogDrainType;
use App\Models\Server;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the log drain of a server: the active type (`logdrain_type`) and the fields of every type
 * (`logdrain_config`). The Livewire page (Livewire\Server\LogDrains) and its Svelte version
 * (Web\Server\ServerLogDrainsController) use this action. The caller authorizes `update` and validates the config
 * with validateConfig() first, or calls toggle().
 */
class SaveServerLogDrains
{
    use AsAction;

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

    /**
     * Validates the config of every type (the form field `logDrainConfig`). With $requiredType, the fields that the
     * type needs before it is enabled are required.
     *
     * @param  array<string, array<string, mixed>>  $config
     *
     * @throws ValidationException
     */
    public static function validateConfig(array $config, ?LogDrainType $requiredType = null): void
    {
        $rules = self::rules(LogDrainType::cases(), requireFields: false);
        if ($requiredType !== null) {
            $rules = [...$rules, ...self::rules([$requiredType], requireFields: true)];
        }
        Validator::make(['logDrainConfig' => $config], $rules, [], self::attributes(LogDrainType::cases()))->validate();
    }

    /**
     * The "Enable" and "Disable" buttons of the page: disables the type when it is the active one, otherwise enables
     * it with the config (it replaces the active one). The fields of every type are saved, so the fields of the other
     * types must be valid too. The caller authorizes `update`.
     *
     * @param  array<string, array<string, mixed>>  $config
     * @return string the success message
     *
     * @throws ValidationException before anything is saved
     * @throws \Throwable after the saved type is restored, so the page never claims a state that StartLogDrain or
     *                    StopLogDrain failed to apply
     */
    public static function toggle(Server $server, ?LogDrainType $type, array $config): string
    {
        $previousType = $server->settings->logdrain_type;
        try {
            if (! $type) {
                throw new \InvalidArgumentException('Unknown log drain type.');
            }
            if ($previousType === $type) {
                self::disable($server, $type);

                return 'Log drain service stopped.';
            }
            self::validateConfig($config, $type);
            self::enable($server, $type, $config);

            return 'Log drain service started.';
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            $server->settings->logdrain_type = $previousType;
            $server->settings->save();

            throw $e;
        }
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
}
