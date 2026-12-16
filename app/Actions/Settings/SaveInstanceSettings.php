<?php

namespace App\Actions\Settings;

use App\Models\InstanceSettings;
use App\Models\Server;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the General instance settings (the /settings page). The Livewire page (Livewire\Settings\Index) and its
 * Svelte version (Web\Settings\SettingsController) use this action. The caller authorizes the user
 * (InstanceSettingsPolicy::update) and checks the timezone and the port range first.
 */
class SaveInstanceSettings
{
    use AsAction;

    /** The fields of the form. The Livewire component uses them in its #[Validate] attributes. */
    public const RULES = [
        'fqdn' => 'nullable|string|max:255|url',
        'is_dashboard_force_https_enabled' => 'boolean',
        'public_port_min' => 'required|integer|min:1025|max:65535',
        'public_port_max' => 'required|integer|min:1025|max:65535',
        'instance_name' => 'nullable|string|max:255',
        'public_ipv4' => 'nullable|ipv4',
        'public_ipv6' => 'nullable|ipv6',
        'instance_timezone' => 'required|string|timezone',
        'dev_helper_version' => ['nullable', 'string', 'max:128', 'regex:/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$/'],
    ];

    public const MESSAGES = [
        'fqdn.url' => 'Invalid instance URL.',
        'fqdn.max' => 'URL must not exceed 255 characters.',
        'dev_helper_version.regex' => 'Dev helper version must match Docker tag format (alphanumeric, _, ., -; first char cannot be . or -).',
    ];

    /**
     * Validates the given fields, checks the DNS entry and the domain usage of the URL, and saves.
     * With domain conflicts (and without $forceSaveDomains) nothing is saved.
     *
     * @param  array<string, mixed>  $values  Fields of RULES; a field that is not given keeps its saved value.
     * @return array{saved: bool, conflicts: array<int, array<string, mixed>>, dnsError: string|null}
     *
     * @throws ValidationException
     */
    public function handle(InstanceSettings $settings, ?Server $server, array $values, bool $forceSaveDomains = false): array
    {
        if (is_string($values['fqdn'] ?? null)) {
            $values['fqdn'] = trim($values['fqdn']);
        }
        Validator::make($values, array_intersect_key(self::RULES, $values), self::MESSAGES)->validate();

        $fqdn = $values['fqdn'] ?? null;
        $dnsError = null;
        if ($settings->is_dns_validation_enabled && $fqdn && $server && ! validateDNSEntry($fqdn, $server)) {
            $target = serverDnsTargetIp($server) ?? $server->ip;
            $guidance = dnsMismatchGuidanceMessage($target, $target);
            $dnsError = "Validating DNS failed.<br><br>{$guidance}<br><br>Check this <a target='_blank' class='underline dark:text-white' href='https://coolify.io/docs/knowledge-base/dns-configuration'>documentation</a> for further help.";
        }

        if ($fqdn && ! $forceSaveDomains) {
            $result = checkDomainUsage(domain: $fqdn);
            if ($result['hasConflicts']) {
                return ['saved' => false, 'conflicts' => $result['conflicts'], 'dnsError' => $dnsError];
            }
        }

        $this->fill($settings, $values);
        self::saveAndAudit($settings);
        $server?->setupDynamicProxyConfiguration();

        return ['saved' => true, 'conflicts' => [], 'dnsError' => $dnsError];
    }

    /**
     * Sets the given fields on the model without saving it.
     *
     * @param  array<string, mixed>  $values
     */
    public function fill(InstanceSettings $settings, array $values): void
    {
        foreach (array_keys(self::RULES) as $field) {
            if (array_key_exists($field, $values)) {
                $settings->{$field} = $field === 'fqdn' && is_string($values[$field]) ? trim($values[$field]) : $values[$field];
            }
        }
    }

    /**
     * Saves the instance settings and records the changed field names.
     */
    public static function saveAndAudit(InstanceSettings $settings): void
    {
        $changedFields = auditChangedFields($settings);
        $settings->save();

        if ($changedFields === []) {
            return;
        }

        auditLog('ui.instance.settings.updated', [
            'team_id' => null,
            'resource' => 'instance',
            'section' => 'general',
            'changed_fields' => $changedFields,
        ]);
    }

    /**
     * Looks up the public IPs of this host again and saves them.
     *
     * @return array<string, string> The detected addresses by column (empty when none was found; nothing is saved then).
     */
    public static function detectPublicIps(InstanceSettings $settings): array
    {
        $detected = detect_public_ips();
        if ($detected !== []) {
            $settings->fill($detected);
            self::saveAndAudit($settings);
        }

        return $detected;
    }
}
