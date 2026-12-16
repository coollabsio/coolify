<?php

namespace App\Actions\Server;

use App\Models\CloudProviderToken;
use App\Models\Server;
use App\Services\DigitalOceanService;
use App\Services\HetznerService;
use App\Services\HostingerService;
use App\Services\VultrService;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Link provider" of the General page of a server: find the cloud provider resource of the server (by its IP or
 * an ID) with a token of the team, then link it. The Svelte page (Web\Server\ServerShowController) uses this
 * action; the texts are the ones of the Livewire methods (Livewire\Server\Show::searchHetznerServer() and the
 * others). The caller authorizes `update` on the server and checks that it is not transferred away.
 */
class LinkServerCloudProvider
{
    use AsAction;

    /**
     * provider => the texts and the server column of the provider.
     *
     * @var array<string, array{label: string, column: string, statusColumn: string, resource: string, idLabel: string, searchFailed: string, fetchFailed: string, notFound: string, linked: string, manualLabel: string, manualPlaceholder: string}>
     */
    public const PROVIDERS = [
        'hetzner' => [
            'label' => 'Hetzner', 'column' => 'hetzner_server_id', 'statusColumn' => 'hetzner_server_status',
            'resource' => 'Hetzner server', 'idLabel' => 'Hetzner Server ID',
            'searchFailed' => 'Failed to search Hetzner servers: ', 'fetchFailed' => 'Failed to fetch Hetzner server: ',
            'notFound' => 'Could not find Hetzner server with ID: ', 'linked' => 'Server successfully linked to Hetzner Cloud!',
            'manualLabel' => 'Server ID', 'manualPlaceholder' => '12345678',
        ],
        'digitalocean' => [
            'label' => 'DigitalOcean', 'column' => 'digitalocean_droplet_id', 'statusColumn' => 'digitalocean_droplet_status',
            'resource' => 'DigitalOcean droplet', 'idLabel' => 'DigitalOcean Droplet ID',
            'searchFailed' => 'Failed to search DigitalOcean droplets: ', 'fetchFailed' => 'Failed to fetch DigitalOcean droplet: ',
            'notFound' => 'Could not find DigitalOcean droplet with ID: ', 'linked' => 'Server successfully linked to DigitalOcean!',
            'manualLabel' => 'Droplet ID', 'manualPlaceholder' => '12345678',
        ],
        'vultr' => [
            'label' => 'Vultr', 'column' => 'vultr_instance_id', 'statusColumn' => 'vultr_instance_status',
            'resource' => 'Vultr instance', 'idLabel' => 'Vultr Instance ID',
            'searchFailed' => 'Failed to search Vultr instances: ', 'fetchFailed' => 'Failed to fetch Vultr instance: ',
            'notFound' => 'Could not find Vultr instance with ID: ', 'linked' => 'Server successfully linked to Vultr!',
            'manualLabel' => 'Instance ID', 'manualPlaceholder' => '6d4b…',
        ],
        'hostinger' => [
            'label' => 'Hostinger', 'column' => 'hostinger_virtual_machine_id', 'statusColumn' => 'hostinger_virtual_machine_status',
            'resource' => 'Hostinger virtual machine', 'idLabel' => 'Hostinger Virtual Machine ID',
            'searchFailed' => 'Failed to search Hostinger virtual machines: ', 'fetchFailed' => 'Failed to fetch Hostinger virtual machine: ',
            'notFound' => 'Could not find Hostinger virtual machine with ID: ', 'linked' => 'Server successfully linked to Hostinger!',
            'manualLabel' => 'Virtual Machine ID', 'manualPlaceholder' => '17923',
        ],
    ];

    /**
     * The tokens of the team of the server for a provider that the server is not linked to yet (the entries of the
     * "Link provider" menu), in the order of the Blade view.
     *
     * @return list<array{provider: string, label: string, manualLabel: string, manualPlaceholder: string, tokens: list<array{value: int, label: string}>}>
     */
    public static function linkable(Server $server): array
    {
        $tokens = CloudProviderToken::where('team_id', $server->team_id)->whereIn('provider', array_keys(self::PROVIDERS))->get()->groupBy('provider');

        return collect(['hetzner', 'digitalocean', 'vultr', 'hostinger'])
            ->filter(fn (string $provider): bool => ! $server->{self::PROVIDERS[$provider]['column']} && ($tokens[$provider] ?? collect())->isNotEmpty())
            ->map(fn (string $provider): array => [
                'provider' => $provider,
                'label' => self::PROVIDERS[$provider]['label'],
                'manualLabel' => self::PROVIDERS[$provider]['manualLabel'],
                'manualPlaceholder' => self::PROVIDERS[$provider]['manualPlaceholder'],
                'tokens' => $tokens[$provider]->map(fn (CloudProviderToken $token): array => ['value' => $token->id, 'label' => $token->name])->values()->all(),
            ])
            ->values()
            ->all();
    }

    /**
     * A token of the team of the server for the provider, or null.
     */
    public static function token(Server $server, string $provider, mixed $tokenId): ?CloudProviderToken
    {
        return CloudProviderToken::where('team_id', $server->team_id)->where('provider', $provider)->where('id', (int) $tokenId)->first();
    }

    /**
     * The provider resource of the server IP (`$id` null) or of the ID, as {name, id, status}; null when none matches.
     *
     * @return array{name: string, id: int|string|null, status: string|null}|null
     *
     * @throws \RuntimeException with the message of the Livewire search error
     */
    public function search(Server $server, string $provider, CloudProviderToken $token, ?string $id): ?array
    {
        $texts = self::PROVIDERS[$provider];
        try {
            $raw = $id === null ? $this->findByIp($provider, $token, (string) $server->ip) : $this->get($provider, $token, $id);
        } catch (\Throwable $e) {
            throw new \RuntimeException(($id === null ? $texts['searchFailed'] : $texts['fetchFailed']).$e->getMessage(), 0, $e);
        }

        return empty($raw) ? null : self::match($provider, $raw);
    }

    /**
     * Links the server to the provider resource `$id` after reading it again with the token.
     *
     * @return string the success message
     *
     * @throws \RuntimeException when the resource is not found
     */
    public function handle(Server $server, string $provider, CloudProviderToken $token, string $id): string
    {
        $texts = self::PROVIDERS[$provider];
        $raw = $this->get($provider, $token, $id);
        if (empty($raw)) {
            throw new \RuntimeException($texts['notFound'].$id);
        }

        $updates = [
            'cloud_provider_token_id' => $token->id,
            $texts['column'] => $provider === 'hostinger' ? $raw['id'] : $id,
            $texts['statusColumn'] => $provider === 'hostinger' ? ($raw['state'] ?? null) : ($raw['status'] ?? null),
        ];
        $ip = match ($provider) {
            'digitalocean' => (new DigitalOceanService($token->token))->getPublicIpAddress($raw),
            'hostinger' => (new HostingerService($token->token))->getPublicIpAddress($raw),
            default => null,
        };
        if ($ip) {
            $updates['ip'] = $ip;
        }
        $server->update($updates);

        return $texts['linked'];
    }

    /**
     * The fields that the "Match found" card shows (livewire/server/show.blade.php $hetznerMatch and the others).
     *
     * @param  array<string, mixed>  $raw
     * @return array{name: string, id: int|string|null, status: string|null}
     */
    public static function match(string $provider, array $raw): array
    {
        return match ($provider) {
            'hetzner' => ['name' => $raw['name'] ?? 'Hetzner server', 'id' => $raw['id'] ?? null, 'status' => $raw['status'] ?? null],
            'digitalocean' => ['name' => $raw['name'] ?? 'DigitalOcean Droplet', 'id' => $raw['id'] ?? null, 'status' => $raw['status'] ?? null],
            'vultr' => ['name' => $raw['label'] ?? $raw['hostname'] ?? 'Vultr instance', 'id' => $raw['id'] ?? null, 'status' => $raw['status'] ?? null],
            default => ['name' => $raw['hostname'] ?? 'Hostinger VPS', 'id' => $raw['id'] ?? null, 'status' => $raw['state'] ?? null],
        };
    }

    /**
     * @return array<string, mixed>|null
     */
    private function findByIp(string $provider, CloudProviderToken $token, string $ip): ?array
    {
        return match ($provider) {
            'hetzner' => (new HetznerService($token->token))->findServerByIp($ip),
            'digitalocean' => (new DigitalOceanService($token->token))->findDropletByIp($ip),
            'vultr' => (new VultrService($token->token))->findInstanceByIp($ip),
            default => (new HostingerService($token->token))->findVirtualMachineByIp($ip),
        };
    }

    /**
     * @return array<string, mixed>
     */
    private function get(string $provider, CloudProviderToken $token, string $id): array
    {
        return match ($provider) {
            'hetzner' => (new HetznerService($token->token))->getServer((int) $id),
            'digitalocean' => (new DigitalOceanService($token->token))->getDroplet((int) $id),
            'vultr' => (new VultrService($token->token))->getInstance($id),
            default => (new HostingerService($token->token))->getVirtualMachine((int) $id),
        };
    }
}
