<?php

namespace App\Services\Dns\Providers;

use App\Models\DnsProviderZone;
use RuntimeException;

/**
 * Name of the TXT record that holds the ownership comment for providers without record comments:
 * `_coolify-<type>-<first label>` in front of the rest of the hostname (`_coolify-a-app.example.com` for the A record
 * of `app.example.com`, `_coolify-a.example.com` for the zone apex). The prefix goes into the first label, so the TXT
 * record never adds a name level that could hide a wildcard record.
 */
final class OwnershipTxtRecord
{
    public static function name(DnsProviderZone $zone, string $hostname, string $type): string
    {
        $hostname = strtolower(rtrim($hostname, '.'));
        $prefix = '_coolify-'.strtolower($type);
        $name = $hostname === $zone->name ? $prefix.'.'.$zone->name : $prefix.'-'.$hostname;
        if (strlen(explode('.', $name)[0]) > 63) {
            throw new RuntimeException("The first label of {$hostname} is too long for the ownership TXT record of Coolify.");
        }

        return $name;
    }
}
