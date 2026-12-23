<?php

namespace App\Actions\Shared;

use App\Support\ValidationPatterns;
use Closure;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\HealthChecks::submit() / toggleHealthcheck() and their Svelte endpoints
 * (Sections\HealthCheckSection): saves the healthcheck of an application. The caller authorizes `update` and
 * validates the fields with validationRules().
 */
class SaveResourceHealthCheck
{
    use AsAction;

    /**
     * The form fields and their model attributes (the Livewire properties of HealthChecks).
     */
    public const FIELDS = [
        'healthCheckEnabled' => 'health_check_enabled',
        'healthCheckType' => 'health_check_type',
        'healthCheckCommand' => 'health_check_command',
        'healthCheckMethod' => 'health_check_method',
        'healthCheckScheme' => 'health_check_scheme',
        'healthCheckHost' => 'health_check_host',
        'healthCheckPort' => 'health_check_port',
        'healthCheckPath' => 'health_check_path',
        'healthCheckReturnCode' => 'health_check_return_code',
        'healthCheckResponseText' => 'health_check_response_text',
        'healthCheckInterval' => 'health_check_interval',
        'healthCheckTimeout' => 'health_check_timeout',
        'healthCheckRetries' => 'health_check_retries',
        'healthCheckStartPeriod' => 'health_check_start_period',
        'customHealthcheckFound' => 'custom_healthcheck_found',
    ];

    /**
     * @return array<string, mixed>
     */
    public static function validationRules(): array
    {
        return [
            'healthCheckEnabled' => 'boolean',
            'healthCheckType' => 'string|in:http,cmd',
            'healthCheckCommand' => ['nullable', 'string', 'max:1000', 'regex:/^[a-zA-Z0-9 \-_.\/:=@,+]+$/'],
            'healthCheckPath' => ['required', 'string', 'regex:#^[a-zA-Z0-9/\-_.~%,;]+$#'],
            'healthCheckPort' => 'nullable|integer|min:1|max:65535',
            'healthCheckHost' => ['required', 'string', function (string $attribute, mixed $value, Closure $fail): void {
                if (! ValidationPatterns::isValidHealthCheckHost($value)) {
                    $fail('The health check host must be a hostname, an IPv4 address, or an IPv6 address.');
                }
            }],
            'healthCheckMethod' => 'required|string|in:GET,HEAD,POST,OPTIONS',
            'healthCheckReturnCode' => 'integer|between:100,599',
            'healthCheckScheme' => 'required|string|in:http,https',
            'healthCheckResponseText' => ['nullable', 'string', 'max:255', 'not_regex:/[\x00-\x1F\x7F]/'],
            'healthCheckInterval' => 'integer|min:1',
            'healthCheckTimeout' => 'integer|min:1',
            'healthCheckRetries' => 'integer|min:1',
            'healthCheckStartPeriod' => 'integer',
            'customHealthcheckFound' => 'boolean',
        ];
    }

    /**
     * The form of the resource, like HealthChecks::mount(). The command and the response text can embed credentials,
     * so only users who can update the resource get them.
     *
     * @return array<string, mixed>
     */
    public static function fields(Model $resource, bool $canViewSecrets): array
    {
        $fields = [];
        foreach (self::FIELDS as $field => $attribute) {
            $fields[$field] = $resource->{$attribute};
        }
        $fields['healthCheckType'] ??= 'http';
        if (! $canViewSecrets) {
            $fields['healthCheckCommand'] = null;
            $fields['healthCheckResponseText'] = null;
        }

        return $fields;
    }

    /**
     * @param  array<string, mixed>  $fields  Validated fields (every key of FIELDS).
     */
    public function handle(Model $resource, array $fields): void
    {
        foreach (self::FIELDS as $field => $attribute) {
            $resource->{$attribute} = $fields[$field];
        }
        $resource->save();
    }
}
