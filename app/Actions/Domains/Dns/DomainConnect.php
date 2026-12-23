<?php

namespace App\Actions\Domains\Dns;

use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use App\Support\DnsRecordHints;
use App\Support\DomainConnect\CloudflareDomainConnect;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Configure DNS on Cloudflare" (Coolify Cloud): Cloudflare Domain Connect opens one tab per hostname with an A
 * record to the public server address. handle() checks that the dialog can open, apply() builds the URLs.
 */
class DomainConnect
{
    use AsAction;

    /**
     * Whether the dialog can open; otherwise an error toast says why.
     *
     * @param  array<int, string>  $candidates  Domains typed into a form (the new or edited domain).
     */
    public function handle(DomainDnsTarget $target, DomainResult $result, array $candidates = []): bool
    {
        Gate::authorize('update', $target->dnsResource());

        if (! self::available()) {
            $result->toast('error', 'Automated DNS configuration is only available on Coolify Cloud when Domain Connect is configured.');

            return false;
        }

        if (DomainHostnames::all($target, false, $candidates) === []) {
            $result->toast('error', 'Add at least one domain before configuring DNS on Cloudflare.');

            return false;
        }

        if (self::publicIp($target) === null) {
            $result->toast('error', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE);

            return false;
        }

        return true;
    }

    /**
     * The Domain Connect URLs ($result->openUrls). Returns false when the dialog must close.
     *
     * @param  array<int, string>  $candidates  Domains typed into a form (the new or edited domain).
     */
    public static function apply(DomainDnsTarget $target, DomainResult $result, array $candidates = []): bool
    {
        Gate::authorize('update', $target->dnsResource());

        $domainConnect = app(CloudflareDomainConnect::class);

        if (! $domainConnect->isAvailable()) {
            $result->toast('error', 'Automated DNS configuration is only available on Coolify Cloud when a Domain Connect private key is configured.');

            return true;
        }

        $serverIp = $target->serverIp();
        if (blank($serverIp) || filter_var($serverIp, FILTER_VALIDATE_IP) === false) {
            $result->toast('error', 'A resolvable server IP is required before autoconfiguring DNS. Set a public IP on the server (or instance settings for localhost).');

            return true;
        }

        $ip = self::publicIp($target);
        if ($ip === null) {
            $result->toast('error', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE);

            return false;
        }

        $hostnames = DomainHostnames::all($target, false, $candidates);
        if ($hostnames === []) {
            $result->toast('error', 'Add at least one domain before configuring DNS on Cloudflare.');

            return true;
        }

        $urls = [];

        try {
            foreach ($hostnames as $hostname) {
                $parts = CloudflareDomainConnect::splitHostname($hostname);
                $urls[] = $domainConnect->buildHostingApplyUrl(
                    domain: $parts['domain'],
                    ip: $ip,
                    host: $parts['host'] !== '' ? $parts['host'] : null,
                );
            }
        } catch (\Throwable $e) {
            $result->toast('error', $e->getMessage());

            return true;
        }

        $result->openUrls = array_values(array_unique($urls));

        return false;
    }

    public static function available(): bool
    {
        return app(CloudflareDomainConnect::class)->isAvailable();
    }

    /**
     * Address that Domain Connect may publish at Cloudflare: the first public server address (IPv4 first).
     * Private, reserved, CGNAT, and link-local addresses are never sent to Cloudflare.
     */
    public static function publicIp(DomainDnsTarget $target): ?string
    {
        return $target->serverDnsAddresses()->publicAddresses()[0] ?? null;
    }
}
