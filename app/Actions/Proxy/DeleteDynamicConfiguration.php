<?php

namespace App\Actions\Proxy;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes a dynamic proxy configuration file over SSH (and reloads Caddy). The Livewire button
 * (Livewire\Server\Proxy\DynamicConfigurationNavbar) and its Svelte version (Web\Server\ServerProxyDynamicController)
 * use this action. The caller authorizes `update`.
 */
class DeleteDynamicConfiguration
{
    use AsAction;

    /**
     * @param  string  $fileName  the file name; pipes stand for dots (the Livewire property keys)
     *
     * @throws \RuntimeException with the message of the error toast
     */
    public function handle(Server $server, string $fileName): void
    {
        if (! $server->isFunctional()) {
            throw new \RuntimeException('The server is not validated or not reachable. Validate it first.');
        }
        $proxy_path = $server->proxyPath();
        $proxy_type = $server->proxyType();

        // Decode filename: pipes are used to encode dots for Livewire property binding
        // (e.g., 'my|service.yaml' -> 'my.service.yaml')
        // This must happen BEFORE validation because validateFilenameSafe()
        // rejects pipe characters through validateShellSafePath().
        $file = str_replace('|', '.', $fileName);

        validateFilenameSafe($file, 'proxy configuration filename');

        if ($proxy_type === 'CADDY' && $file === 'Caddyfile') {
            throw new \RuntimeException('Cannot delete Caddyfile.');
        }

        $fullPath = "{$proxy_path}/dynamic/{$file}";
        $escapedPath = escapeshellarg($fullPath);
        instant_remote_process(["rm -f {$escapedPath}"], $server);
        if ($proxy_type === 'CADDY') {
            $server->reloadCaddy();
        }
    }
}
