<?php

namespace App\Actions\Server;

use App\Events\ServerReachabilityChanged;
use App\Models\Server;
use App\Services\DigitalOceanService;
use App\Services\HetznerService;
use App\Services\HostingerService;
use App\Services\VultrService;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The cloud provider state of a server on its General page: refresh the state (Livewire\Server\Show::
 * checkHetznerServerStatus() and the others) and "Power On" (startHetznerServer() and the others). The Svelte page
 * (Web\Server\ServerShowController) uses this action. The caller authorizes the user (`view` for a refresh,
 * `update` for power on).
 */
class RefreshServerProviderStatus
{
    use AsAction;

    /**
     * The provider of the server: hetzner, digitalocean, vultr, hostinger, or null (the order of the Blade view).
     */
    public static function provider(Server $server): ?string
    {
        return match (true) {
            filled($server->hetzner_server_id) => 'hetzner',
            filled($server->digitalocean_droplet_id) => 'digitalocean',
            filled($server->vultr_instance_id) => 'vultr',
            filled($server->hostinger_virtual_machine_id) => 'hostinger',
            default => null,
        };
    }

    /**
     * Refreshes the state of the linked provider server. The toasts are the Livewire `dispatch()` calls,
     * as [type, title or null, message].
     *
     * @return list<array{0: string, 1: string|null, 2: string}>
     */
    public function handle(Server $server, bool $manual = false): array
    {
        if ($server->isTransferredAway()) {
            return [];
        }
        $provider = self::provider($server);
        if ($provider === null || ! $server->cloudProviderToken) {
            return [['error', null, match ($provider) {
                'digitalocean' => 'This server is not associated with a DigitalOcean droplet or token.',
                'vultr' => 'This server is not associated with a Vultr instance or token.',
                'hostinger' => 'This server is not associated with a Hostinger VPS or token.',
                default => 'This server is not associated with a Hetzner Cloud server or token.',
            }]];
        }

        if ($provider !== 'hetzner') {
            $status = match ($provider) {
                'digitalocean' => $server->refreshDigitalOceanState(),
                'vultr' => $server->refreshVultrState(),
                default => $server->refreshHostingerState(),
            };
            $server->refresh();
            $label = match ($provider) {
                'digitalocean' => 'Droplet',
                'vultr' => 'Instance',
                default => 'VPS',
            };

            return $manual ? [['success', null, "{$label} status refreshed: ".e(ucfirst($status ?? 'unknown'))]] : [];
        }

        $serverData = (new HetznerService($server->cloudProviderToken->token))->getServer($server->hetzner_server_id);
        $status = $serverData['status'] ?? null;
        if ($server->hetzner_server_status !== $status) {
            $server->update(['hetzner_server_status' => $status]);
        }
        $assignedIp = data_get($serverData, 'public_net.ipv4.ip') ?? hetznerServerIpv6(data_get($serverData, 'public_net.ipv6.ip'));
        $server->backfillPlaceholderIp($assignedIp);
        $toasts = $manual ? [['success', null, 'Server status refreshed: '.e(ucfirst($status ?? 'unknown'))]] : [];

        // If Hetzner server is off but Coolify thinks it's still reachable, update Coolify's state
        if ($status === 'off' && $server->settings->is_reachable) {
            Server::throttleValidation($server->team_id, $server->ip);
            ['uptime' => $uptime, 'error' => $error] = $server->validateConnection();
            if ($uptime) {
                $server->settings->is_reachable = true;
                $server->settings->is_usable = true;
                $server->settings->save();
                ServerReachabilityChanged::dispatch($server);
                $toasts[] = ['success', null, 'Server is reachable.'];
            } else {
                $toasts[] = ['error', 'Server is not reachable.', self::unreachableHelp($error)];
            }
        }

        return $toasts;
    }

    /**
     * "Power On" of the provider server.
     *
     * @return array{0: string, 1: string|null, 2: string} the toast
     */
    public function powerOn(Server $server): array
    {
        $server->assertNotTransferredAway();
        $provider = self::provider($server);
        if ($provider === null || ! $server->cloudProviderToken) {
            return ['error', null, 'This server is not associated with a cloud provider server or token.'];
        }
        $token = $server->cloudProviderToken->token;
        switch ($provider) {
            case 'hetzner':
                (new HetznerService($token))->powerOnServer($server->hetzner_server_id);
                $server->update(['hetzner_server_status' => 'starting']);

                return ['success', null, 'Hetzner server is starting...'];
            case 'vultr':
                (new VultrService($token))->startInstance($server->vultr_instance_id);
                $server->update(['vultr_instance_status' => 'starting']);

                return ['success', null, 'Vultr instance is starting...'];
            case 'digitalocean':
                (new DigitalOceanService($token))->powerOnDroplet((int) $server->digitalocean_droplet_id);
                $server->update(['digitalocean_droplet_status' => 'new']);

                return ['success', null, 'DigitalOcean droplet is starting...'];
            default:
                (new HostingerService($token))->startVirtualMachine((int) $server->hostinger_virtual_machine_id);
                $server->update(['hostinger_virtual_machine_status' => 'starting']);

                return ['success', null, 'Hostinger VPS is starting...'];
        }
    }

    /**
     * The description of the "Server is not reachable." toast of the Livewire page.
     */
    public static function unreachableHelp(?string $error): string
    {
        return 'Please validate your configuration and connection.<br><br>Check this <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help. <br><br>Error: '.e((string) $error);
    }
}
