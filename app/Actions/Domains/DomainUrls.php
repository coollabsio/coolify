<?php

namespace App\Actions\Domains;

use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Validator;

/**
 * Pure helpers of the domain actions for applications and services: domain lists, hosts, www counterparts,
 * redirect directions, and the validation of the domain forms (the rules and messages of the Livewire components).
 */
final class DomainUrls
{
    public const REDIRECTS = ['both', 'www', 'non-www'];

    /**
     * @return array<int, string>
     */
    public static function split(?string $value): array
    {
        if (blank($value)) {
            return [];
        }

        return collect(explode(',', $value))
            ->map(fn ($domain) => trim((string) $domain))
            ->filter()
            ->values()
            ->all();
    }

    public static function host(string $url): ?string
    {
        try {
            $host = parse_url($url, PHP_URL_HOST);

            return is_string($host) && $host !== '' ? $host : null;
        } catch (\Throwable) {
            return null;
        }
    }

    public static function normalizeRedirect(?string $redirect): string
    {
        return in_array($redirect, self::REDIRECTS, true) ? $redirect : 'both';
    }

    /**
     * The www/non-www counterpart URL for a host.
     *
     * @param  bool  $forRedirectPairing  When true, also pair sslip/nip hosts so www↔non-www
     *                                    redirects can be configured (suggestions still skip them).
     */
    public static function wwwCounterpartUrl(string $url, bool $forRedirectPairing = false): ?string
    {
        $host = self::host($url);
        if ($host === null) {
            return null;
        }

        $lowerHost = strtolower($host);

        // Always skip bare IPs and localhost.
        if (filter_var(trim($host, '[]'), FILTER_VALIDATE_IP) !== false || $lowerHost === 'localhost') {
            return null;
        }

        // Optional suggestions skip auto-generated hosts; redirect pairing includes them so
        // Set Direction can promote the missing side to a real domain.
        if (
            ! $forRedirectPairing
            && (str_contains($lowerHost, 'sslip.io') || str_contains($lowerHost, 'nip.io'))
        ) {
            return null;
        }

        $counterpartHost = str_starts_with($lowerHost, 'www.')
            ? substr($host, 4)
            : 'www.'.$host;

        if ($counterpartHost === '' || $counterpartHost === $host) {
            return null;
        }

        $parts = parse_url($url);
        if ($parts === false) {
            return null;
        }

        $scheme = $parts['scheme'] ?? 'https';
        $port = isset($parts['port']) ? ':'.$parts['port'] : '';
        $path = $parts['path'] ?? '';
        $query = isset($parts['query']) ? '?'.$parts['query'] : '';
        $fragment = isset($parts['fragment']) ? '#'.$parts['fragment'] : '';

        return "{$scheme}://{$counterpartHost}{$port}{$path}{$query}{$fragment}";
    }

    /**
     * Adds the missing www/non-www counterpart of every host that has one.
     *
     * @param  array<int, string>  $domains
     * @return array<int, string>
     */
    public static function withWwwNonWwwCounterparts(array $domains): array
    {
        $knownHosts = [];
        foreach ($domains as $url) {
            $host = self::host($url);
            if ($host !== null) {
                $knownHosts[strtolower($host)] = true;
            }
        }

        $added = [];
        foreach ($domains as $url) {
            // Include sslip/nip hosts so www/non-www redirects can be configured for them.
            $counterpart = self::wwwCounterpartUrl($url, forRedirectPairing: true);
            if ($counterpart === null) {
                continue;
            }

            $counterpartHost = self::host($counterpart);
            if ($counterpartHost === null) {
                continue;
            }

            $hostKey = strtolower($counterpartHost);
            if (isset($knownHosts[$hostKey])) {
                continue;
            }

            $knownHosts[$hostKey] = true;
            $added[] = $counterpart;
        }

        return [...$domains, ...$added];
    }

    /**
     * @param  array{scheme?: string, host?: string, port?: string, path?: string}  $parts
     */
    public static function portFromParts(array $parts): ?int
    {
        $port = trim((string) ($parts['port'] ?? ''));
        if ($port === '' || ! ctype_digit($port) || (int) $port <= 0) {
            return null;
        }

        return (int) $port;
    }

    /**
     * Human-readable DNS target: real IP, with configured hostname when it differs.
     */
    public static function dnsTargetLabel(?string $serverIp, ?string $serverIpConfigured): ?string
    {
        if (blank($serverIp)) {
            return $serverIpConfigured;
        }

        if (
            filled($serverIpConfigured)
            && $serverIpConfigured !== $serverIp
            && filter_var($serverIpConfigured, FILTER_VALIDATE_IP) === false
        ) {
            return "{$serverIp} ({$serverIpConfigured})";
        }

        return $serverIp;
    }

    /**
     * The error toast when a www/non-www redirect lacks one of the two hosts, or null when both exist.
     *
     * @param  Collection<int, string>  $domains
     */
    public static function missingRedirectDomainMessage(string $redirect, Collection $domains, ?string $serverIp, ?string $serverIpConfigured): ?string
    {
        if (! in_array($redirect, ['www', 'non-www'], true)) {
            return null;
        }

        $hasWww = $domains->filter(
            fn ($fqdn) => str_starts_with(strtolower((string) self::host((string) $fqdn)), 'www.')
        )->count();
        $hasNonWww = $domains->filter(
            function ($fqdn) {
                $host = strtolower((string) self::host((string) $fqdn));

                return $host !== '' && ! str_starts_with($host, 'www.');
            }
        )->count();

        $dnsHint = dnsMismatchGuidanceMessage(
            self::dnsTargetLabel($serverIp, $serverIpConfigured) ?? $serverIp,
            $serverIp,
        );

        // Redirects need both hosts: canonical target + source the proxy redirects from.
        if ($hasWww === 0 || $hasNonWww === 0) {
            $missing = $hasWww === 0 ? 'www' : 'non-www';

            return "Redirect requires both www and non-www domains, but the {$missing} host could not be added automatically (e.g. only IP/sslip hosts).<br><br>Please add the {$missing} domain manually ({$dnsHint}).";
        }

        return null;
    }

    /**
     * The host that replaces the edited host after "Regenerate hostname": a www host stays a www host.
     */
    public static function regeneratedHost(string $currentHost, string $generatedHost): string
    {
        return str_starts_with(strtolower($currentHost), 'www.') ? 'www.'.$generatedHost : $generatedHost;
    }

    /**
     * The URL that the domain form sends: the composed parts when the user changed them or a host is set, else
     * the plain value (Livewire `newDomain` / `editingDomain`).
     *
     * @param  array{scheme?: string, host?: string, port?: string, path?: string}  $parts
     */
    public static function formValue(string $value, array $parts, bool $partsChanged, bool $composeWhenHostFilled = true): string
    {
        if ($partsChanged || ($composeWhenHostFilled && filled($parts['host'] ?? null))) {
            return DomainUrlParts::compose(...self::parts($parts));
        }

        return $value;
    }

    /**
     * @param  array<mixed>  $parts
     * @return array{scheme: string, host: string, port: string, path: string}
     */
    public static function parts(array $parts): array
    {
        $scalar = fn (mixed $value): string => is_scalar($value) ? (string) $value : '';

        return [
            'scheme' => $scalar($parts['scheme'] ?? 'https'),
            'host' => $scalar($parts['host'] ?? ''),
            'port' => $scalar($parts['port'] ?? ''),
            'path' => $scalar($parts['path'] ?? ''),
        ];
    }

    /**
     * Livewire validateOnly($field) of the domain components: the same rules and messages. A failure throws the
     * ValidationException that the components turn into an error toast (handleError()).
     *
     * @param  array<string, mixed>  $extraMessages
     */
    public static function validate(string $field, mixed $value, DomainResult $result, array $extraMessages = []): void
    {
        $rules = match (true) {
            in_array($field, ['newDomain', 'editingDomain'], true) => ValidationPatterns::applicationDomainRules(),
            $field === 'editingIndexing' => 'string|required|in:index,noindex',
            in_array($field, ['editingRedirect', 'redirect'], true) => 'string|required|in:both,www,non-www',
            str_starts_with($field, 'serviceRedirects.') => 'string|in:both,www,non-www',
            in_array($field, ['isForceHttpsEnabled', 'isPermanentRedirectEnabled'], true), str_starts_with($field, 'forceHttpsRedirects.'), str_starts_with($field, 'permanentRedirects.') => 'boolean',
            $field === 'newServiceApplicationId' => 'nullable|integer',
        };

        $data = [];
        data_set($data, $field, $value);
        Validator::make($data, [$field => $rules], [...ValidationPatterns::combinedMessages(), ...$extraMessages])->validate();
        $result->validated($field);
    }
}
