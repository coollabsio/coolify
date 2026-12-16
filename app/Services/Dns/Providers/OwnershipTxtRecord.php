<?php

namespace App\Services\Dns\Providers;

use App\Models\DnsProviderZone;
use RuntimeException;

/**
 * Name of the TXT record that holds the ownership comment for providers without record comments:
 * `_coolify-<type>-<first label>` in front of the rest of the hostname (`_coolify-a-app.example.com` for the A record
 * of `app.example.com`, `_coolify-a.example.com` for the zone apex). The prefix goes into the first label, so the TXT
 * record never adds a name level that could hide a wildcard record.
 *
 * When that name breaks a DNS length limit (63 bytes for a label, 253 bytes for the name), the TXT record goes
 * directly below the zone with a hash of the hostname: `_coolify-<type>-<hash>.<zone>`.
 */
final class OwnershipTxtRecord
{
    private const MAX_LABEL_LENGTH = 63;

    private const MAX_NAME_LENGTH = 253;

    public static function name(DnsProviderZone $zone, string $hostname, string $type): string
    {
        $hostname = strtolower(rtrim($hostname, '.'));
        $prefix = '_coolify-'.strtolower($type);
        $name = $hostname === $zone->name ? $prefix.'.'.$zone->name : $prefix.'-'.$hostname;
        if (! self::fits($name) && $hostname !== $zone->name) {
            $name = $prefix.'-'.substr(hash('sha256', $hostname), 0, 32).'.'.$zone->name;
        }
        if (! self::fits($name)) {
            throw new RuntimeException("The name of {$hostname} is too long for the ownership TXT record of Coolify.");
        }

        return $name;
    }

    private static function fits(string $name): bool
    {
        return strlen($name) <= self::MAX_NAME_LENGTH && strlen(explode('.', $name)[0]) <= self::MAX_LABEL_LENGTH;
    }
}
