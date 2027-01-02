<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Services\CloudflareTunnelService;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Disables the Cloudflare Tunnel of a server: deletes the tunnel that Coolify manages (or removes the cloudflared
 * container), and restores the previous IP address. The Livewire page (Livewire\Server\CloudflareTunnel) and its
 * Svelte version (Web\Server\ServerCloudflareTunnelController) use this action. The caller authorizes `update`.
 */
class DisableCloudflareTunnel
{
    use AsAction;

    /**
     * @param  (\Closure(string, string): mixed)|null  $onToast  Gets each toast when it happens (then it is not returned), so a
     *                                                           toast before a failing step still shows.
     * @param  (\Closure(): mixed)|null  $beforeSave  Runs right before the setting is saved.
     * @param  string  $auditEvent  The audit event of the caller.
     * @return list<array{0: 'success'|'warning', 1: string}> the toasts, in order (the second part is HTML)
     */
    public function handle(Server $server, CloudflareTunnelService $tunnels, ?\Closure $onToast = null, ?\Closure $beforeSave = null, string $auditEvent = 'ui.server.cloudflare_tunnel.disabled'): array
    {
        $server->assertNotTransferredAway();
        $toasts = [];
        $toast = function (string $type, string $message) use (&$toasts, $onToast): void {
            if ($onToast !== null) {
                $onToast($type, $message);
            } else {
                $toasts[] = [$type, $message];
            }
        };
        if (filled($server->settings->cloudflare_tunnel_id)) {
            foreach ($tunnels->tearDown($server) as $warning) {
                $toast('warning', $warning);
            }
        } else {
            if (($warning = $tunnels->removeConnector($server)) !== null) {
                $toast('warning', $warning);
            }
        }
        if ($beforeSave !== null) {
            $beforeSave();
        }
        $wasEnabled = (bool) $server->settings->is_cloudflare_tunnel;
        $server->settings->is_cloudflare_tunnel = false;
        $server->settings->save();
        auditLog($auditEvent, [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ]);
        if (! $wasEnabled) {
            // The server never used the tunnel, so its address did not change.
            $toast('success', 'Cloudflare Tunnel disabled.');
        } elseif ($server->ip_previous) {
            $server->update(['ip' => $server->ip_previous]);
            $toast('success', 'Cloudflare Tunnel disabled.<br><br>Manually updated the server IP address to its previous IP address.');
        } else {
            $toast('warning', 'Cloudflare Tunnel disabled. Action required: Update the server IP address to its real IP address in the Advanced settings.');
        }

        return $toasts;
    }
}
