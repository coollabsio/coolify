<?php

namespace App\Services\Dns\Providers;

use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use Illuminate\Http\Client\PendingRequest;
use Illuminate\Http\Client\Response;
use Illuminate\Support\Facades\Http;
use RuntimeException;

class CloudflareDnsApi implements DnsProviderApi
{
    private const API = 'https://api.cloudflare.com/client/v4';

    public static function isNameServer(string $nameServer): bool
    {
        return str_ends_with($nameServer, '.ns.cloudflare.com');
    }

    public static function missingPermissionMessage(string $permission): string
    {
        return "The Cloudflare token needs the {$permission} permission.";
    }

    public function listZones(IntegrationToken $token): array
    {
        $zones = [];
        $page = 1;
        do {
            $response = $this->client($token)->get(self::API.'/zones', ['page' => $page, 'per_page' => 50]);
            if ($response->status() === 403) {
                throw new RuntimeException(self::missingPermissionMessage('Zone → Zone → Read'));
            }
            if (! $response->successful() || $response->json('success') !== true) {
                throw new RuntimeException('Cloudflare zones could not be synchronized.');
            }
            foreach ($response->json('result', []) as $zone) {
                $zones[] = [
                    'id' => (string) $zone['id'], 'name' => (string) $zone['name'],
                    'account_id' => data_get($zone, 'account.id'), 'account_name' => data_get($zone, 'account.name'),
                ];
            }
            $totalPages = max(1, (int) $response->json('result_info.total_pages', 1));
            $page++;
        } while ($page <= $totalPages);

        return $zones;
    }

    public function listRecords(DnsProviderZone $zone, string $hostname, ?string $type, int $timeoutSeconds = 30): array
    {
        $response = $this->client($zone->integrationToken)->timeout($timeoutSeconds)->get(
            $this->recordsUrl($zone),
            array_filter(['type' => $type, 'name' => $hostname, 'per_page' => 100]),
        );
        $this->throwUnlessSuccessful($response, 'Cloudflare DNS records could not be checked.');

        return collect($response->json('result', []))
            ->filter(fn ($remote): bool => is_array($remote))
            ->map(fn (array $remote): array => $this->normalize($remote, $hostname, $type ?? ''))
            ->values()
            ->all();
    }

    public function findRecord(DnsProviderZone $zone, string $recordId): ?array
    {
        $response = $this->client($zone->integrationToken)->get($this->recordsUrl($zone, $recordId));
        if ($response->status() === 404) {
            return null;
        }
        $remote = $response->json('result');
        if (! $response->successful() || ! is_array($remote)) {
            throw new RuntimeException('Cloudflare DNS records could not be checked.');
        }

        return $this->normalize($remote, '', '');
    }

    public function createRecord(DnsProviderZone $zone, string $type, string $hostname, string $content, bool $proxied, string $comment): string
    {
        $response = $this->client($zone->integrationToken)->post($this->recordsUrl($zone), [
            'type' => $type, 'name' => $hostname, 'content' => $content, 'ttl' => 1, 'proxied' => $proxied, 'comment' => $comment,
        ]);
        $this->throwUnlessSuccessful($response, 'Cloudflare could not create the DNS record.');
        if (! is_string($response->json('result.id'))) {
            throw new RuntimeException('Cloudflare could not create the DNS record.');
        }

        return $response->json('result.id');
    }

    public function updateRecord(DnsProviderZone $zone, array $remote, string $type, string $content, bool $proxied): string
    {
        $changes = ['content' => $content];
        if ($remote['type'] !== $type) {
            $changes['type'] = $type;
        }
        if ($proxied) {
            $changes['proxied'] = true;
        }
        $response = $this->client($zone->integrationToken)->patch($this->recordsUrl($zone, $remote['id']), $changes);
        $this->throwUnlessSuccessful($response, 'Cloudflare could not replace the conflicting DNS record.');

        return $remote['id'];
    }

    public function updateComment(DnsProviderZone $zone, array $remote, string $comment): void
    {
        $response = $this->client($zone->integrationToken)->patch($this->recordsUrl($zone, $remote['id']), ['comment' => $comment]);
        $this->throwUnlessSuccessful($response, 'Cloudflare could not update the DNS record.');
    }

    public function deleteRecord(DnsProviderZone $zone, array $remote): bool
    {
        $response = $this->client($zone->integrationToken)->delete($this->recordsUrl($zone, $remote['id']));
        if ($response->status() === 404) {
            return false;
        }
        $this->throwUnlessSuccessful($response, 'Cloudflare could not delete the DNS record.');

        return true;
    }

    private function throwUnlessSuccessful(Response $response, string $message): void
    {
        if ($response->status() === 403) {
            throw new RuntimeException(self::missingPermissionMessage('Zone → DNS → Edit'));
        }
        if (! $response->successful()) {
            throw new RuntimeException($message);
        }
    }

    private function recordsUrl(DnsProviderZone $zone, ?string $recordId = null): string
    {
        return self::API."/zones/{$zone->provider_zone_id}/dns_records".($recordId === null ? '' : "/{$recordId}");
    }

    /**
     * @param  array<string, mixed>  $remote
     * @return array{id: string, type: string, name: string, content: string, proxied: bool|null, ttl: int|null, comment: string|null}
     */
    private function normalize(array $remote, string $hostname, string $type): array
    {
        return [
            'id' => (string) ($remote['id'] ?? ''),
            'type' => (string) ($remote['type'] ?? $type),
            'name' => strtolower((string) ($remote['name'] ?? $hostname)),
            'content' => is_string($remote['content'] ?? null) ? $remote['content'] : '',
            'proxied' => isset($remote['proxied']) ? (bool) $remote['proxied'] : null,
            'ttl' => isset($remote['ttl']) ? (int) $remote['ttl'] : null,
            'comment' => isset($remote['comment']) && is_string($remote['comment']) ? $remote['comment'] : null,
        ];
    }

    private function client(IntegrationToken $token): PendingRequest
    {
        return Http::withToken($token->token)->acceptJson();
    }
}
