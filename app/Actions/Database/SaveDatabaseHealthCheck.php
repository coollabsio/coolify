<?php

namespace App\Actions\Database;

use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Database\Health::submit() / toggleHealthcheck() and their Svelte endpoints
 * (Sections\DatabaseHealthCheckSection): saves the Docker healthcheck of a standalone database. The caller authorizes
 * `update` and validates with RULES.
 */
class SaveDatabaseHealthCheck
{
    use AsAction;

    public const RULES = [
        'healthCheckEnabled' => ['boolean'],
        'healthCheckInterval' => ['integer', 'min:1'],
        'healthCheckTimeout' => ['integer', 'min:1'],
        'healthCheckRetries' => ['integer', 'min:1'],
        'healthCheckStartPeriod' => ['integer', 'min:0'],
    ];

    private const FIELDS = [
        'healthCheckEnabled' => 'health_check_enabled',
        'healthCheckInterval' => 'health_check_interval',
        'healthCheckTimeout' => 'health_check_timeout',
        'healthCheckRetries' => 'health_check_retries',
        'healthCheckStartPeriod' => 'health_check_start_period',
    ];

    /**
     * @return array{healthCheckEnabled: mixed, healthCheckInterval: mixed, healthCheckTimeout: mixed, healthCheckRetries: mixed, healthCheckStartPeriod: mixed}
     */
    public static function fields(Model $database): array
    {
        $fields = [];
        foreach (self::FIELDS as $field => $attribute) {
            $fields[$field] = $database->{$attribute};
        }

        return $fields;
    }

    /**
     * Saves the validated fields.
     *
     * @param  array<string, mixed>  $fields
     * @return bool True when the configuration checker must be refreshed (Livewire `configurationChanged`); false when
     *              the database has no configuration hash yet and the change was recorded on the model.
     */
    public function handle(Model $database, array $fields): bool
    {
        foreach (self::FIELDS as $field => $attribute) {
            $database->{$attribute} = $fields[$field];
        }
        $database->save();

        if (is_null($database->config_hash)) {
            $database->isConfigurationChanged(true);

            return false;
        }

        return true;
    }
}
