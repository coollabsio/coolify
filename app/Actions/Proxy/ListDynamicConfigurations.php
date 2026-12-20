<?php

namespace App\Actions\Proxy;

use App\Models\Server;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Reads the dynamic proxy configuration files of a server over SSH. The Livewire page
 * (Livewire\Server\Proxy\DynamicConfigurations) and its Svelte version (Web\Server\ServerProxyDynamicController)
 * use this action. The caller authorizes `view` and checks that the server is functional.
 */
class ListDynamicConfigurations
{
    use AsAction;

    public const MAX_CONFIGURATION_FILE_SIZE_BYTES = 1024 * 1024;

    public const MAX_TOTAL_CONFIGURATION_SIZE_BYTES = 5 * 1024 * 1024;

    public const MAX_CONFIGURATION_FILES = 100;

    /**
     * @param  bool  $withContents  false: file names only (members; contents can hold credentials)
     * @return array{contents: Collection<string, string|null>, skipped: Collection<int, string>}
     *                                                                                            `contents` is keyed by the file name with dots as pipes (the Livewire property keys)
     */
    public function handle(Server $server, bool $withContents): array
    {
        $proxy_path = $server->proxyPath();
        $fileLimit = self::MAX_CONFIGURATION_FILES + 1;
        $files = instant_remote_process(["mkdir -p $proxy_path/dynamic && ls -1 {$proxy_path}/dynamic | head -n {$fileLimit}"], $server);
        $files = collect(explode("\n", $files))->filter(fn ($file) => ! empty($file));
        $files = $files->map(fn ($file) => trim($file));
        $files = $files->sort();
        if (! $withContents) {
            return [
                'contents' => $files->take(self::MAX_CONFIGURATION_FILES)
                    ->mapWithKeys(fn ($file) => [str_replace('.', '|', $file) => null]),
                'skipped' => collect(),
            ];
        }
        $contents = collect([]);
        $skippedFiles = collect([]);
        $totalBytes = 0;
        if ($files->count() > self::MAX_CONFIGURATION_FILES) {
            $skippedFiles->push('additional files');
        }
        foreach ($files->take(self::MAX_CONFIGURATION_FILES) as $file) {
            $without_extension = str_replace('.', '|', $file);
            $filePath = escapeshellarg("{$proxy_path}/dynamic/{$file}");
            $readLimit = self::MAX_CONFIGURATION_FILE_SIZE_BYTES + 1;
            $content = instant_remote_process(["head -c {$readLimit} {$filePath}"], $server);
            $content = $content ?? '';
            $contentBytes = strlen($content);

            if ($contentBytes > self::MAX_CONFIGURATION_FILE_SIZE_BYTES || $totalBytes + $contentBytes > self::MAX_TOTAL_CONFIGURATION_SIZE_BYTES) {
                $skippedFiles->push($file);

                continue;
            }

            $contents[$without_extension] = $content;
            $totalBytes += $contentBytes;
        }

        return ['contents' => $contents, 'skipped' => $skippedFiles];
    }

    /** The files that Coolify writes itself: the page shows them as "Managed", without Edit and Delete. */
    public static function isManaged(string $fileName): bool
    {
        return in_array($fileName, [
            'coolify.yaml',
            'Caddyfile',
            'coolify.caddy',
            'default_redirect_404.yaml',
            'default_redirect_404.caddy',
            'default_redirect_503.yaml',
            'default_redirect_503.caddy',
        ], true);
    }
}
