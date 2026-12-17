<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Models\ServerSetting;
use App\Rules\ValidFluentBitConfig;
use App\Rules\ValidHostname;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the log drain settings of a server. The Livewire page (Livewire\Server\LogDrains) and its Svelte version
 * (Web\Server\ServerLogDrainsController) use this action. The field names are the properties of the Livewire page.
 * The caller authorizes `update` and validates first (Livewire customValidation(); the controller: validate()).
 */
class SaveServerLogDrains
{
    use AsAction;

    /** Field => ServerSetting column. */
    public const COLUMNS = [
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

    /** Provider => its enabled field. */
    public const ENABLED = [
        'newrelic' => 'isLogDrainNewRelicEnabled',
        'axiom' => 'isLogDrainAxiomEnabled',
        'custom' => 'isLogDrainCustomEnabled',
        'cloudwatch' => 'isLogDrainCloudwatchEnabled',
    ];

    /** Fields that only a user who can update the server sees (Livewire syncData()). */
    public const SECRET_FIELDS = ['logDrainNewRelicLicenseKey', 'logDrainAxiomApiKey', 'logDrainCustomConfig', 'logDrainCustomConfigParser'];

    /**
     * The #[Validate] rules of the Livewire properties.
     *
     * @return array<string, array<int, mixed>>
     */
    public static function rules(): array
    {
        return [
            'isLogDrainNewRelicEnabled' => ['boolean'],
            'isLogDrainCustomEnabled' => ['boolean'],
            'isLogDrainAxiomEnabled' => ['boolean'],
            'logDrainNewRelicLicenseKey' => ['string', 'nullable', 'regex:/^[a-zA-Z0-9_\-\.]+$/'],
            'logDrainNewRelicBaseUri' => ['url', 'nullable'],
            'logDrainAxiomDatasetName' => ['string', 'nullable', 'regex:/^[a-zA-Z0-9_\-\.]+$/'],
            'logDrainAxiomApiKey' => ['string', 'nullable', 'regex:/^[a-zA-Z0-9_\-\.]+$/'],
            'logDrainAxiomDomain' => ['string', 'nullable', new ValidHostname],
            'logDrainCustomConfig' => ['string', 'nullable'],
            'logDrainCustomConfigParser' => ['string', 'nullable'],
            'isLogDrainCloudwatchEnabled' => ['boolean'],
            'logDrainCloudwatchRegion' => ['string', 'nullable', 'max:64', 'regex:/^[a-z]{2}(-[a-z]+)+-\d+$/'],
            'logDrainCloudwatchGroup' => ['string', 'nullable', 'regex:/^[\.\-_\/#A-Za-z0-9]{1,512}$/'],
            'logDrainCloudwatchStreamPrefix' => ['string', 'nullable', 'max:256', 'regex:/^[A-Za-z0-9_\-\.\/#]*$/'],
        ];
    }

    /**
     * The rules that an enabled provider needs (Livewire customValidation() and validateLogDrainSettings()).
     *
     * @return array<string, array<int, mixed>>
     */
    public static function providerRules(string $type): array
    {
        return match ($type) {
            'newrelic' => [
                'logDrainNewRelicLicenseKey' => ['required', 'regex:/^[a-zA-Z0-9_\-\.]+$/'],
                'logDrainNewRelicBaseUri' => ['required', 'url'],
            ],
            'axiom' => [
                'logDrainAxiomDatasetName' => ['required', 'regex:/^[a-zA-Z0-9_\-\.]+$/'],
                'logDrainAxiomApiKey' => ['required', 'regex:/^[a-zA-Z0-9_\-\.]+$/'],
                'logDrainAxiomDomain' => ['required', new ValidHostname],
            ],
            'custom' => [
                'logDrainCustomConfig' => ['required', new ValidFluentBitConfig],
                'logDrainCustomConfigParser' => ['string', 'nullable', new ValidFluentBitConfig(parsersOnly: true)],
            ],
            'cloudwatch' => [
                'logDrainCloudwatchRegion' => ['required', 'max:64', 'regex:/^[a-z]{2}(-[a-z]+)+-\d+$/'],
                'logDrainCloudwatchGroup' => ['required', 'regex:/^[\.\-_\/#A-Za-z0-9]{1,512}$/'],
                'logDrainCloudwatchStreamPrefix' => ['string', 'nullable', 'max:256', 'regex:/^[A-Za-z0-9_\-\.\/#]*$/'],
            ],
            default => throw new \InvalidArgumentException('Unknown log drain type.'),
        };
    }

    /**
     * The saved values (Livewire syncData()). The secret fields are null for a user who cannot update the server.
     *
     * @return array<string, mixed>
     */
    public static function values(Server $server, bool $canUpdate): array
    {
        $settings = $server->settings;
        $values = collect(self::COLUMNS)->map(fn (string $column) => $settings->{$column})->all();
        $values['logDrainAxiomDomain'] = $settings->logdrain_axiom_domain ?: ServerSetting::DEFAULT_AXIOM_DOMAIN;
        foreach (self::ENABLED as $field) {
            $values[$field] = (bool) $values[$field];
        }
        if (! $canUpdate) {
            foreach (self::SECRET_FIELDS as $field) {
                $values[$field] = null;
            }
        }

        return $values;
    }

    /**
     * Livewire customValidation() for a form without the Livewire component. On a failure, `$values` changes as the
     * Livewire properties do: more than one enabled provider puts back the saved values; an invalid enabled provider
     * is disabled again.
     *
     * @param  array<string, mixed>  $values
     *
     * @throws ValidationException
     */
    public static function validate(Server $server, array &$values): void
    {
        $enabled = array_filter(self::ENABLED, fn (string $field): bool => (bool) ($values[$field] ?? false));
        if (count($enabled) > 1) {
            $values = self::values($server, true);

            throw ValidationException::withMessages([
                'logDrain' => 'Only one log drain can be enabled at a time. Disable the current log drain first.',
            ]);
        }

        foreach ($enabled as $type => $field) {
            try {
                Validator::make($values, self::providerRules($type))->validate();
            } catch (ValidationException $e) {
                $values[$field] = false;

                throw $e;
            }
        }

        // Every field is saved, also the fields of a disabled log drain, so each must be valid.
        Validator::make($values, self::rules())->validate();
    }

    /**
     * Livewire syncData(true) after the validation: writes every field, audits, and saves.
     *
     * @param  array<string, mixed>  $values
     */
    public function handle(Server $server, array $values): void
    {
        foreach (self::COLUMNS as $field => $column) {
            $server->settings->{$column} = $values[$field] ?? null;
        }
        self::audit($server, 'updated');
        $server->settings->save();
    }

    /**
     * Starts the log drain service when a drain is enabled, else stops it. Returns the success message.
     */
    public static function applyRuntime(Server $server): string
    {
        if ($server->isLogDrainEnabled()) {
            StartLogDrain::run($server);

            return 'Log drain service started.';
        }

        StopLogDrain::run($server);

        return 'Log drain service stopped.';
    }

    public static function audit(Server $server, string $action, ?string $type = null): void
    {
        auditLog("ui.server.log_drain.{$action}", [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'provider' => $type,
        ]);
    }
}
