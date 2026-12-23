<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Rules\ValidServerIp;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the "General" page of a server (name, connection, timezone, wildcard domain, public IPs). The Livewire page
 * (Livewire\Server\Show::syncData(true)) and its Svelte version (Web\Server\ServerShowController) use this action.
 * The caller authorizes `update` on the server.
 */
class UpdateServerGeneralSettings
{
    use AsAction;

    /**
     * The fields of the form. The field names are the properties of the Livewire page.
     *
     * A saved description is checked only when it changes, because older descriptions can contain characters that
     * the current rules reject.
     *
     * @return array<string, mixed>
     */
    public static function rules(?Server $server = null, mixed $description = null): array
    {
        return [
            'name' => ValidationPatterns::nameRules(),
            'description' => $server !== null && $description === $server->getRawOriginal('description')
                ? ['nullable']
                : ValidationPatterns::descriptionRules(),
            'ip' => ['required', new ValidServerIp],
            'user' => ValidationPatterns::serverUsernameRules(),
            'port' => 'required|integer|between:1,65535',
            'connectionTimeout' => 'required|integer|min:1|max:300',
            'wildcardDomain' => 'nullable|url',
            'publicIpv4' => 'nullable|ipv4',
            'publicIpv6' => 'nullable|ipv6',
            'serverTimezone' => 'required',
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return array_merge(
            ValidationPatterns::combinedMessages(),
            [
                'ip.required' => 'The IP Address field is required.',
                'user.required' => 'The User field is required.',
                ...ValidationPatterns::serverUsernameMessages(),
                'port.required' => 'The Port field is required.',
                'connectionTimeout.required' => 'The SSH Connection Timeout field is required.',
                'connectionTimeout.integer' => 'The SSH Connection Timeout must be an integer.',
                'connectionTimeout.min' => 'The SSH Connection Timeout must be at least 1 second.',
                'connectionTimeout.max' => 'The SSH Connection Timeout must not exceed 300 seconds.',
                'wildcardDomain.url' => 'The Wildcard Domain must be a valid URL.',
                'publicIpv4.ipv4' => 'The Public IPv4 must be a valid IPv4 address.',
                'publicIpv6.ipv6' => 'The Public IPv6 must be a valid IPv6 address.',
                'serverTimezone.required' => 'The Server Timezone field is required.',
            ]
        );
    }

    /**
     * The form values of the server (Livewire Show::syncData()).
     *
     * @return array{name: string, description: string|null, ip: string, user: string, port: string, connectionTimeout: int, serverTimezone: string, wildcardDomain: string|null, publicIpv4: string|null, publicIpv6: string|null}
     */
    public static function values(Server $server): array
    {
        return [
            'name' => (string) $server->name,
            'description' => $server->description,
            'ip' => (string) $server->ip,
            'user' => (string) $server->user,
            'port' => (string) $server->port,
            'connectionTimeout' => (int) $server->settings->connection_timeout,
            'serverTimezone' => (string) $server->settings->server_timezone,
            'wildcardDomain' => $server->settings->wildcard_domain,
            'publicIpv4' => $server->settings->public_ipv4,
            'publicIpv6' => $server->settings->public_ipv6,
        ];
    }

    /**
     * Validates and saves the fields of rules(). The Livewire page also passes its other settings (Sentinel,
     * metrics, validation logs) in `$extra`, which are saved as they are.
     *
     * @param  array<string, mixed>  $values
     * @param  array{validationLogs?: string|null, isMetricsEnabled?: bool, sentinelToken?: string, sentinelMetricsRefreshRateSeconds?: int, sentinelMetricsHistoryDays?: int, sentinelPushIntervalSeconds?: int, sentinelCustomUrl?: string|null, isSentinelDebugEnabled?: bool}  $extra
     * @return string the normalized IP
     *
     * @throws ValidationException
     * @throws ServerSettingsRejected when a value cannot be saved; `reset` holds the field values to show again
     */
    public function handle(Server $server, array $values, array $extra = []): string
    {
        $validated = Validator::make($values, self::rules($server, $values['description'] ?? null), self::messages())->validate();
        $ip = Server::normalizeIp((string) $validated['ip']);
        $user = (string) $validated['user'];
        $port = $validated['port'];

        $endpointChanged = $ip !== Server::normalizeIp($server->getRawOriginal('ip'))
            || (int) $port !== (int) $server->port;
        if ($server->isTransferredAway() && ($endpointChanged || $user !== (string) $server->user)) {
            throw new ServerSettingsRejected(
                'The IP address, SSH user, and SSH port of a transferred server cannot be changed.',
                ['ip' => $server->ip, 'user' => $server->user, 'port' => $server->port],
            );
        }
        // Check only a changed IP or port, so that an old duplicate does not block saving other fields.
        if ($endpointChanged && Server::sshEndpointInUse($ip, $port, $server->id)) {
            throw new ServerSettingsRejected('A server with this IP/Domain and SSH port already exists.', ['ip' => $server->ip, 'port' => $server->port]);
        }

        $server->name = $validated['name'];
        $server->description = $validated['description'] ?? null;
        $server->ip = $ip;
        $server->user = $user;
        $server->port = $port;
        if (array_key_exists('validationLogs', $extra)) {
            $server->validation_logs = $extra['validationLogs'];
        }
        $server->save();

        $settings = $server->settings;
        $settings->connection_timeout = $validated['connectionTimeout'];
        $settings->wildcard_domain = $validated['wildcardDomain'] ?? null;
        if (! $server->isLocalhost()) {
            $settings->public_ipv4 = $validated['publicIpv4'] ?? null;
            $settings->public_ipv6 = $validated['publicIpv6'] ?? null;
        }
        $columns = [
            'isMetricsEnabled' => 'is_metrics_enabled',
            'sentinelToken' => 'sentinel_token',
            'sentinelMetricsRefreshRateSeconds' => 'sentinel_metrics_refresh_rate_seconds',
            'sentinelMetricsHistoryDays' => 'sentinel_metrics_history_days',
            'sentinelPushIntervalSeconds' => 'sentinel_push_interval_seconds',
            'sentinelCustomUrl' => 'sentinel_custom_url',
            'isSentinelDebugEnabled' => 'is_sentinel_debug_enabled',
        ];
        foreach ($columns as $field => $column) {
            if (array_key_exists($field, $extra)) {
                $settings->{$column} = $extra[$field];
            }
        }

        if (! validate_timezone($validated['serverTimezone'])) {
            throw new ServerSettingsRejected('Invalid timezone.', ['serverTimezone' => config('app.timezone'), 'ip' => $server->ip]);
        }
        $settings->server_timezone = $validated['serverTimezone'];

        $changedFields = auditChangedFields($settings);
        $settings->save();
        if ($changedFields !== []) {
            // Server columns are audited by the model. Settings live on ServerSetting, so record their names here.
            auditLog('ui.server.settings_updated', [
                'team_id' => $server->team_id,
                'server_uuid' => $server->uuid,
                'server_name' => $server->name,
                'changed_fields' => $changedFields,
            ]);
        }

        return $ip;
    }
}
