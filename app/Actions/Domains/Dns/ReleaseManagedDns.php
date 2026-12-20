<?php

namespace App\Actions\Domains\Dns;

use App\Actions\Domains\DomainResult;
use App\Enums\ManagedDnsDeletionResult;
use App\Services\Dns\ManagedDnsRecordCleanup;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Releases the reference of a resource to the managed DNS records of hostnames that it no longer uses, after a
 * domain was removed or edited.
 */
class ReleaseManagedDns
{
    use AsAction;

    /**
     * A removed URL: the provider record is deleted only when $deleteRecord is set, Coolify created it, and no other
     * resource or URL (in any team) still uses the hostname.
     */
    public function handle(string $url, ?Model $resource, int $teamId, bool $deleteRecord, DomainResult $result): void
    {
        $hostname = parse_url($url, PHP_URL_HOST);
        if (! is_string($hostname) || $resource === null) {
            return;
        }

        $deletion = app(ManagedDnsRecordCleanup::class)->releaseHostname($resource, $hostname, $teamId, $deleteRecord);
        self::report($deletion, 'removed', $result);
    }

    /**
     * The hostnames of a resource before a domain edit, for afterEdit().
     *
     * @return array<int, string>
     */
    public static function hostnamesOf(Model $resource): array
    {
        return app(ManagedDnsRecordCleanup::class)->hostnamesOf($resource->fresh() ?? $resource);
    }

    /**
     * The hostnames that the resource no longer uses after a domain edit, like a removed domain. An edit has no
     * "also delete the DNS record" choice, so the safe default applies: only records that Coolify created and that
     * no live resource uses any more are deleted; records changed outside Coolify stay.
     *
     * @param  array<int, string>  $previousHostnames
     */
    public static function afterEdit(Model $resource, array $previousHostnames, int $teamId, DomainResult $result): void
    {
        $deletion = app(ManagedDnsRecordCleanup::class)->releaseRemovedHostnames($resource, $previousHostnames, $teamId);
        self::report($deletion, 'updated', $result);
    }

    private static function report(?ManagedDnsDeletionResult $deletion, string $change, DomainResult $result): void
    {
        if ($deletion === ManagedDnsDeletionResult::ChangedExternally) {
            $result->toast('warning', "The domain was {$change}, but its DNS record changed externally and was left untouched.");
        } elseif ($deletion === ManagedDnsDeletionResult::Failed) {
            $result->toast('warning', "The domain was {$change}, but the deletion of its DNS record could not be confirmed because the DNS provider did not respond. Coolify still tracks the record; check it at the DNS provider.");
        } elseif ($deletion === ManagedDnsDeletionResult::Busy) {
            $result->toast('warning', "The domain was {$change}, but another DNS change for the same hostname was in progress. Its DNS record was left untouched.");
        }
    }
}
