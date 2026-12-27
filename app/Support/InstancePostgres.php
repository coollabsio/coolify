<?php

namespace App\Support;

use Carbon\CarbonImmutable;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\DB;

/**
 * The PostgreSQL server that stores the data of this Coolify instance, and the major version that
 * scripts/upgrade-postgres.sh can upgrade it to.
 */
final class InstancePostgres
{
    public const TARGET_MAJOR = 19;

    /** The container that the script upgrades. It cannot upgrade an external database. */
    private const CONTAINER = 'coolify-db';

    /** The final release of each major version: https://www.postgresql.org/support/versioning/ */
    private const SUPPORT_ENDS = [
        14 => '2026-11-12',
        15 => '2027-11-11',
        16 => '2028-11-09',
        17 => '2029-11-08',
        18 => '2030-11-14',
    ];

    public function __construct(public readonly string $version, private readonly string $host = self::CONTAINER) {}

    /** Null on Coolify Cloud, where no user can upgrade the database. */
    public static function current(): ?self
    {
        if (isCloud()) {
            return null;
        }

        $connection = DB::connection();
        if ($connection->getDriverName() !== 'pgsql') {
            return null;
        }

        return new self(
            // Debian images report "15.20 (Debian 15.20-1.pgdg13+1)".
            strtok($connection->getServerVersion(), ' '),
            // The database container of the development setup has another name.
            // With DB_READ_HOST set, the host is a list of write hosts.
            isDev() ? self::CONTAINER : implode(',', Arr::wrap($connection->getConfig('host'))),
        );
    }

    public function canUpgrade(): bool
    {
        return $this->host === self::CONTAINER && (int) $this->version < self::TARGET_MAJOR;
    }

    public function supportEndsAt(): ?CarbonImmutable
    {
        $date = self::SUPPORT_ENDS[(int) $this->version] ?? null;

        return $date ? CarbonImmutable::parse($date) : null;
    }

    public function isSupportEnding(): bool
    {
        return $this->supportEndsAt()?->subMonths(6)->isPast() ?? false;
    }

    /** Marks the Updates item of the sidebar. */
    public function needsUpgrade(): bool
    {
        return $this->canUpgrade() && $this->isSupportEnding();
    }

    /**
     * What the Updates settings page shows.
     *
     * @return array{version: string, supportedUntil: string|null, isSupportEnding: bool, upgrade: array{major: int, command: string}|null}
     */
    public function toArray(): array
    {
        return [
            'version' => $this->version,
            'supportedUntil' => $this->supportEndsAt()?->format('F Y'),
            'isSupportEnding' => $this->isSupportEnding(),
            'upgrade' => $this->canUpgrade() ? [
                'major' => self::TARGET_MAJOR,
                'command' => '/data/coolify/source/upgrade-postgres.sh '.self::TARGET_MAJOR,
            ] : null,
        ];
    }
}
