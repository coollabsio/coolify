<?php

namespace App\Actions\Proxy;

use App\Enums\ProxyTypes;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;
use Symfony\Component\Yaml\Yaml;

/**
 * Writes a dynamic proxy configuration file over SSH (and reloads Caddy). The Livewire form
 * (Livewire\Server\Proxy\NewDynamicConfiguration) and its Svelte version (Web\Server\ServerProxyDynamicController)
 * use this action. The caller authorizes `update` and validates the fields (fileName: required +
 * ValidProxyConfigFilename, value: required).
 */
class SaveDynamicConfiguration
{
    use AsAction;

    /**
     * @return array{fileName: string, value: string} the saved file name (with the extension that the proxy needs)
     *                                                and the saved content (Traefik YAML is normalized)
     *
     * @throws \RuntimeException with the message of the error toast
     */
    public function handle(Server $server, string $fileName, string $value, bool $newFile): array
    {
        validateFilenameSafe($fileName, 'proxy configuration filename');

        $proxy_type = $server->proxyType();
        $fileName = self::normalizeFileName($server, $fileName);
        if ($proxy_type === ProxyTypes::TRAEFIK->value && $fileName === 'coolify.yaml') {
            throw new \RuntimeException('File name is reserved.');
        }
        $proxy_path = $server->proxyPath();
        $file = "{$proxy_path}/dynamic/{$fileName}";
        $escapedFile = escapeshellarg($file);

        if ($newFile) {
            $exists = instant_remote_process(["test -f {$escapedFile} && echo 1 || echo 0"], $server);
            if ($exists == 1) {
                throw new \RuntimeException('File already exists');
            }
        }
        if ($proxy_type === ProxyTypes::TRAEFIK->value) {
            $yaml = Yaml::parse($value);
            $yaml = Yaml::dump($yaml, 10, 2);
            $value = $yaml;
        }
        $isCaddy = $proxy_type === 'CADDY';
        // Base64 keeps the exact bytes: the command output is trimmed.
        $previousValue = $isCaddy && ! $newFile ? base64_decode(instant_remote_process(["base64 -w0 {$escapedFile}"], $server)) : null;
        $this->writeFile($server, $escapedFile, $value);
        if ($isCaddy) {
            $this->reloadCaddyOrRestore($server, $escapedFile, $previousValue, $value);
        }

        return ['fileName' => $fileName, 'value' => $value];
    }

    /**
     * Adds the extension that the proxy reads: .yaml (or .yml) for Traefik, .caddy for Caddy.
     */
    public static function normalizeFileName(Server $server, string $fileName): string
    {
        $proxy_type = $server->proxyType();
        if ($proxy_type === ProxyTypes::TRAEFIK->value) {
            if (! str($fileName)->endsWith('.yaml') && ! str($fileName)->endsWith('.yml')) {
                $fileName = "{$fileName}.yaml";
            }
        } elseif ($proxy_type === 'CADDY') {
            if (! str($fileName)->endsWith('.caddy')) {
                $fileName = "{$fileName}.caddy";
            }
        }

        return $fileName;
    }

    /**
     * A global options block has no key. Caddy accepts it only as the first block of the Caddyfile.
     */
    private static function startsWithCaddyGlobalOptions(string $caddyfile): bool
    {
        foreach (preg_split('/\R/', $caddyfile) as $line) {
            $line = trim($line);
            if ($line === '' || str_starts_with($line, '#')) {
                continue;
            }

            // "{$DOMAIN} {" is a site address from an environment variable, not a global block.
            return preg_match('/^\{(\s|$)/', $line) === 1;
        }

        return false;
    }

    /**
     * Caddy keeps its running configuration when a reload fails, but it would fail to load the
     * saved file on the next proxy start. So a file that Caddy rejects is not kept.
     */
    private function reloadCaddyOrRestore(Server $server, string $escapedFile, ?string $previousValue, string $value): void
    {
        // A stopped proxy reads the file when it starts.
        if (getContainerStatus($server, 'coolify-proxy') !== 'running') {
            return;
        }
        try {
            $server->reloadCaddy();
        } catch (\Throwable $e) {
            if ($previousValue === null) {
                instant_remote_process(["rm -f {$escapedFile}"], $server);
            } else {
                $this->writeFile($server, $escapedFile, $previousValue);
            }

            // Global options are valid only where Caddy reads them first (for example a custom base file).
            $hint = self::startsWithCaddyGlobalOptions($value)
                ? ' Caddy reads global options only from the first block of the Caddyfile. Add them as labels of the proxy container on the Configuration page, for example caddy.email=you@example.com.'
                : '';

            throw new \RuntimeException('Caddy rejected the configuration, so it was not saved. '.$e->getMessage().$hint, previous: $e);
        }
    }

    private function writeFile(Server $server, string $escapedFile, string $value): void
    {
        $base64_value = base64_encode($value);
        instant_remote_process([
            "echo '{$base64_value}' | base64 -d | tee {$escapedFile} > /dev/null",
        ], $server);
    }
}
