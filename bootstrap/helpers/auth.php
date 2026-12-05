<?php

use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;

/**
 * The client IP for rate limits, allow-lists, and audit logs.
 *
 * TrustProxies trusts every peer, so a client that connects directly to the dashboard port could
 * set $request->ip() with X-Forwarded-For. The TCP peer (REMOTE_ADDR) decides what to trust:
 * - A trusted proxy (isTrustedProxyIp) forwarded the request, so the address it forwarded is used.
 * - Any other peer is the client, also on a private LAN, VPN, or VPC. Docker keeps its address
 *   on a published port, so forwarded headers from it are ignored.
 * CF-Connecting-IP is used only when the client address is a Cloudflare edge, and always on
 * cloud, which runs behind Cloudflare.
 */
function client_ip(Request $request): string
{
    $cloudflareIp = $request->header('CF-Connecting-IP');
    $cloudflareIp = is_string($cloudflareIp) && filter_var($cloudflareIp, FILTER_VALIDATE_IP) !== false ? $cloudflareIp : null;

    $peer = (string) $request->server('REMOTE_ADDR');
    $hop = isTrustedProxyIp($peer) ? (string) $request->ip() : $peer;

    if ($cloudflareIp !== null && (isCloud() || isCloudflareIp($hop))) {
        return $cloudflareIp;
    }

    return $hop;
}

/**
 * Whether a peer is a reverse proxy whose forwarded headers are used (IPv4, IPv6, or
 * IPv4-mapped IPv6). Loopback is always trusted. With `Trusted proxies` in the instance settings,
 * only those proxies are trusted. Without it, every peer on a network of this container is
 * trusted: coolify-proxy, a reverse proxy container, or the Docker gateway for a proxy on the host.
 */
function isTrustedProxyIp(string $ip): bool
{
    if (filter_var($ip, FILTER_VALIDATE_IP) === false) {
        return false;
    }

    $packed = inet_pton($ip);
    if (strlen($packed) === 16 && str_starts_with($packed, str_repeat("\0", 10)."\xff\xff")) {
        $ip = inet_ntop(substr($packed, 12));
    }

    if (ipMatch($ip, ['127.0.0.0/8', '::1/128'])) {
        return true;
    }

    $configured = rescue(fn () => instanceSettings()->trusted_proxies, null, false);
    $entries = array_filter(array_map('trim', explode(',', (string) $configured)));

    return ipMatch($ip, $entries === [] ? localNetworkSubnets() : trustedProxySubnets($entries));
}

/**
 * The `Trusted proxies` entries as CIDRs. A host name (a container name such as coolify-proxy)
 * is resolved through DNS and cached for 10 seconds, because container addresses change.
 *
 * @param  array<int, string>  $entries
 * @return array<int, string>
 */
function trustedProxySubnets(array $entries): array
{
    $subnets = [];
    foreach ($entries as $entry) {
        if (str_contains($entry, '/')) {
            $subnets[] = $entry;

            continue;
        }

        $addresses = filter_var($entry, FILTER_VALIDATE_IP) !== false
            ? [$entry]
            : Cache::remember('trusted-proxy-host:'.strtolower($entry), 10, fn (): array => resolveHostAddresses($entry));

        foreach ($addresses as $address) {
            $subnets[] = $address.(str_contains($address, ':') ? '/128' : '/32');
        }
    }

    return $subnets;
}

/**
 * The IPv4 and IPv6 addresses of a host name, or none when it does not resolve.
 *
 * @return array<int, string>
 */
function resolveHostAddresses(string $host): array
{
    $ipv4 = gethostbynamel($host) ?: [];
    $ipv6 = array_column(@dns_get_record($host, DNS_AAAA) ?: [], 'ipv6');

    return array_values(array_filter([...$ipv4, ...$ipv6], fn ($ip) => filter_var($ip, FILTER_VALIDATE_IP) !== false));
}

/**
 * The subnets of the network interfaces of this container (loopback and its Docker networks),
 * as CIDRs.
 *
 * @param  array<string, array<string, mixed>>|null  $interfaces  net_get_interfaces() output; read when null.
 * @return array<int, string>
 */
function localNetworkSubnets(?array $interfaces = null): array
{
    $interfaces ??= net_get_interfaces() ?: [];

    $subnets = ['127.0.0.0/8', '::1/128'];
    foreach ($interfaces as $interface) {
        foreach ($interface['unicast'] ?? [] as $address) {
            $ip = $address['address'] ?? null;
            $netmask = isset($address['netmask']) ? @inet_pton($address['netmask']) : false;
            if (! is_string($ip) || filter_var($ip, FILTER_VALIDATE_IP) === false || $netmask === false || strlen($netmask) !== strlen(inet_pton($ip))) {
                continue;
            }

            $prefixLength = 0;
            foreach (str_split($netmask) as $byte) {
                $prefixLength += substr_count(decbin(ord($byte)), '1');
            }
            if ($prefixLength > 0) {
                $subnets[] = $ip.'/'.$prefixLength;
            }
        }
    }

    return array_values(array_unique($subnets));
}
