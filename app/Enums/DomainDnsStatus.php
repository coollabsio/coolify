<?php

namespace App\Enums;

/** Who changes the DNS record of a domain (decision 0019, amendment of 2026-12-16). */
enum DomainDnsStatus: string
{
    /** Exactly one zone of the team manages the domain, and its token has automatic DNS on. Coolify changes the record. */
    case Automatic = 'automatic';

    /** No zone of the team manages the domain, but a provider that Coolify supports serves its zone. */
    case NotConnected = 'not_connected';

    /** A zone of the team manages the domain, but automatic DNS is off (or several zones manage it). */
    case AutomaticOff = 'automatic_off';

    /** Another DNS provider, or the name servers could not be read. The user changes the record. */
    case Manual = 'manual';

    public function label(?string $provider = null): string
    {
        return match ($this) {
            self::Automatic => 'Automatic',
            self::NotConnected => ($provider ?? 'Provider').', not connected',
            self::AutomaticOff => 'Automatic DNS off',
            self::Manual => 'Manual',
        };
    }

    /** The type of `x-status-badge`. */
    public function badgeType(): string
    {
        return match ($this) {
            self::Automatic => 'success',
            self::NotConnected, self::AutomaticOff => 'warning',
            self::Manual => 'neutral',
        };
    }
}
