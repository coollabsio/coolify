<?php

namespace App\Actions\Proxy;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

class SaveTraefikAcmeFile
{
    use AsAction;

    /**
     * @param  ?string  $basedOn  the acme.json that $contents was made from. Traefik can store a certificate at any time,
     *                            so the file is not replaced when it changed after it was read.
     */
    public function handle(Server $server, string $contents, ?string $basedOn = null): void
    {
        $path = rtrim($server->proxyPath(), '/').'/acme.json';
        $suffix = bin2hex(random_bytes(8));
        $temporaryPath = "{$path}.coolify-{$suffix}";
        $uploadPath = "/tmp/coolify-acme-{$suffix}.json";

        // Upload the file with scp: a certificate store can exceed the size limit of one shell argument.
        $localPath = tempnam(sys_get_temp_dir(), 'coolify-acme-');
        try {
            chmod($localPath, 0600);
            file_put_contents($localPath, $contents);
            instant_scp($localPath, $uploadPath, $server);
        } finally {
            @unlink($localPath);
        }

        // Keep a copy of the current file, so a change can be rolled back from the proxy page.
        $backup = ListTraefikAcmeBackups::backupCommands($server);
        $unchanged = $basedOn === null ? [] : [
            'if [ "$(sha256sum < '.escapeshellarg($path).' | cut -c1-64)" != '.hash('sha256', $basedOn).' ]; then echo '
                .escapeshellarg('Traefik changed acme.json in the meantime. Try again.').' >&2; exit 1; fi',
        ];
        $script = implode('; ', [
            'set -e',
            'trap '.escapeshellarg('rm -f -- '.escapeshellarg($uploadPath).' '.escapeshellarg($temporaryPath).' '.escapeshellarg($backup['temporary_path'])).' EXIT',
            'umask 077',
            'cat -- '.escapeshellarg($uploadPath).' > '.escapeshellarg($temporaryPath),
            'chmod 600 '.escapeshellarg($temporaryPath),
            ...$unchanged,
            $backup['script'],
            'mv -- '.escapeshellarg($temporaryPath).' '.escapeshellarg($path),
            ListTraefikAcmeBackups::pruneCommands($server),
        ]);

        instant_remote_process(['sh -c '.escapeshellarg($script)], $server);
    }
}
