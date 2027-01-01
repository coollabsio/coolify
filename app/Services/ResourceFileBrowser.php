<?php

namespace App\Services;

use App\Actions\Node\RunNodeWorkloadCommand;
use App\Exceptions\ContainerShellUnavailableException;
use App\Http\Controllers\FileBrowserDownloadController;
use App\Jobs\PrepareFileDownloadJob;
use App\Models\Application;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Models\Service;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Str;

/**
 * The file browser of the running containers of an application, standalone database, or service: the logic that
 * Livewire Project\Shared\FileBrowser and the Svelte version (Web\Resource\FileBrowserController) share.
 * Callers authorize first (canAccessTerminal, view, the team of the resource). Livewire also uses it for a cluster
 * application or database (NodeWorkload), which needs `update` and nodesEnabled(): its commands run through Sentinel.
 */
final class ResourceFileBrowser
{
    /** 250 MB in KB, the PHP `post_max_size` of the Coolify container. */
    public const MAX_UPLOAD_KILOBYTES = 256000;

    /**
     * The running containers of a cluster resource, keyed by `nodeUuid:container`. Set by containers().
     *
     * @var array<string, array{node: Node, container: string}>
     */
    private array $clusterTargets = [];

    public function __construct(public readonly Model $resource) {}

    /**
     * @return 'application'|'service'|'database'|'cluster'
     */
    public function type(): string
    {
        return match (true) {
            $this->resource instanceof NodeWorkload => 'cluster',
            $this->resource instanceof Application => 'application',
            $this->resource instanceof Service => 'service',
            default => 'database',
        };
    }

    public function server(): Server
    {
        return match ($this->type()) {
            'service' => $this->resource->server,
            default => $this->resource->destination->server,
        };
    }

    public function filesystem(?string $container, bool $useHelper): ContainerFilesystemService
    {
        if ($this->type() === 'cluster') {
            $target = $this->clusterTargets[$container] ?? throw new \RuntimeException('Container is not running.');

            return new ContainerFilesystemService($target['node'], $target['container']);
        }

        return new ContainerFilesystemService($this->server(), $container, $useHelper);
    }

    /**
     * The names of the running containers of the resource, or `nodeUuid:container` for a cluster resource.
     *
     * @return array<int, string>
     */
    public function containers(): array
    {
        if ($this->type() === 'cluster') {
            // One container per replica, the newest of the two slots, like the cluster terminal.
            $this->clusterTargets = RunNodeWorkloadCommand::runningContainers($this->resource)
                ->filter(fn (array $target): bool => $target['node']->is_reachable && $target['node']->is_usable
                    && ValidationPatterns::isValidContainerName($target['container']))
                ->keyBy(fn (array $target): string => $target['node']->uuid.':'.$target['container'])
                ->all();

            return array_keys($this->clusterTargets);
        }

        if ($this->type() === 'service') {
            $names = [];
            $this->resource->applications()->get()->each(function ($application) use (&$names) {
                if ($application->isRunning()) {
                    $names[] = $application->name.'-'.$this->resource->uuid;
                }
            });
            $this->resource->databases()->get()->each(function ($database) use (&$names) {
                if ($database->isRunning()) {
                    $names[] = $database->name.'-'.$this->resource->uuid;
                }
            });

            return array_values(array_filter($names, [ValidationPatterns::class, 'isValidContainerName']));
        }

        if ($this->type() === 'application') {
            $names = getCurrentApplicationContainerStatus($this->server(), $this->resource, includePullrequests: false)
                ->filter(fn ($c) => data_get($c, 'State') === 'running')
                ->map(fn ($c) => data_get($c, 'Names'))
                ->filter()
                ->values()
                ->all();

            return array_values(array_filter($names, [ValidationPatterns::class, 'isValidContainerName']));
        }

        // Standalone database: the container name is the resource uuid.
        $name = $this->resource->uuid;

        return ValidationPatterns::isValidContainerName($name) ? [$name] : [];
    }

    /**
     * Picker labels of the containers of a cluster resource that containers() found. Other resources have none.
     *
     * @return array<string, string>
     */
    public function containerLabels(): array
    {
        return array_map(fn (array $target): string => $target['container'].' · '.$target['node']->name, $this->clusterTargets);
    }

    /**
     * Lists a folder. A container without a usable shell is listed again through the helper container, but a Node has
     * no helper: Sentinel only runs commands in the workload container.
     *
     * @param  (\Closure(): mixed)|null  $beforeHelperRetry  Runs before the listing through the helper container.
     * @return array{entries: list<array{name: string, type: string, size: int, mtime: int, perms: string, owner: string, group: string}>, useHelper: bool, shellUnavailable: bool, helperError: ?string}
     */
    public function list(?string $container, string $path, bool $useHelper, ?\Closure $beforeHelperRetry = null): array
    {
        try {
            $entries = $this->filesystem($container, $useHelper)->list($path);
        } catch (ContainerShellUnavailableException $e) {
            $isCluster = $this->type() === 'cluster';
            if (! $useHelper && ! $isCluster) {
                if ($beforeHelperRetry !== null) {
                    $beforeHelperRetry();
                }

                return $this->list($container, $path, true);
            }
            Log::warning('File browser helper container failed', ['container' => $container, 'error' => $e->getMessage()]);

            return [
                'entries' => [],
                'useHelper' => $useHelper,
                'shellUnavailable' => true,
                'helperError' => match (true) {
                    $isCluster => 'The container has no shell (sh) or no find and stat commands.',
                    preg_match('/Unable to find image|failed to resolve reference|pull access denied|manifest unknown/i', $e->getMessage()) === 1 => 'The server could not pull the Coolify helper image ('.coolifyHelperImage().':'.getHelperVersion().'). Check that the server can reach the registry.',
                    default => null,
                },
            ];
        }

        return [
            'entries' => array_map(fn ($e) => [
                'name' => $e->name,
                'type' => $e->type,
                'size' => $e->size,
                'mtime' => $e->mtime,
                'perms' => $e->perms,
                'owner' => $e->owner,
                'group' => $e->group,
            ], $entries),
            'useHelper' => $useHelper,
            'shellUnavailable' => false,
            'helperError' => null,
        ];
    }

    /**
     * Starts the download of an entry: a one-time token for the streaming route, or a job that uploads it to S3.
     * A Node returns at most 1 MiB per command and has no streaming download, so the content of a cluster container
     * comes back in one command.
     *
     * @return array{type: 'error'|'info', message: string}|array{type: 'redirect', url: string}|array{type: 'pending', id: string, message: string}|array{type: 'content', name: string, content: string}
     */
    public function prepareDownload(?string $container, bool $useHelper, string $path, string $name, int $userId): array
    {
        $target = $this->filesystem($container, $useHelper)->downloadInfo($path);
        $downloadName = $target['isDir'] ? $name.'.tar.gz' : $name;
        if ($this->type() === 'cluster') {
            if ($target['size'] > ContainerFilesystemService::MAX_NODE_DOWNLOAD_SIZE) {
                return ['type' => 'error', 'message' => ($target['isDir'] ? 'This folder' : 'This file').' is larger than '.formatBytes(ContainerFilesystemService::MAX_NODE_DOWNLOAD_SIZE).'. Cluster containers allow downloads up to this size. Use the terminal or a volume backup instead.'];
            }

            return ['type' => 'content', 'name' => $downloadName, 'content' => $this->filesystem($container, $useHelper)->downloadFromNode($path, $target['isDir'])];
        }
        $s3Storage = FileDownloadStorageService::configuredStorage();
        $maxSize = $s3Storage ? FileDownloadStorageService::MAX_SIZE : ContainerFilesystemService::MAX_DOWNLOAD_SIZE;
        if ($target['size'] > $maxSize) {
            return ['type' => 'error', 'message' => ($target['isDir'] ? 'This folder' : 'This file').' is larger than '.formatBytes($maxSize).' and cannot be downloaded here. Use the terminal or a volume backup instead.'];
        }

        if ($s3Storage) {
            $downloadId = (string) Str::uuid();
            if (! FileDownloadStorageService::reserveDownload($userId, $downloadId)) {
                return ['type' => 'error', 'message' => 'Too many downloads are in progress. Wait for them to finish, then try again.'];
            }
            PrepareFileDownloadJob::dispatch($downloadId, $userId, $this->server()->id, $container, $path, $target['isDir'], $downloadName, $s3Storage->id, $useHelper);

            return ['type' => 'pending', 'id' => $downloadId, 'message' => 'Preparing '.$downloadName.'. The download starts when it is ready.'];
        }

        $token = Str::random(64);
        Cache::put(FileBrowserDownloadController::cacheKey($token), [
            'user_id' => $userId,
            'resource_type' => $this->resource::class,
            'resource_id' => $this->resource->getKey(),
            'server_id' => $this->server()->id,
            'container' => $container,
            'path' => $path,
            'name' => $downloadName,
            'is_dir' => $target['isDir'],
            'use_helper' => $useHelper,
        ], FileBrowserDownloadController::TOKEN_TTL_SECONDS);

        return ['type' => 'redirect', 'url' => route('project.files.download', $token)];
    }

    /**
     * The result of a prepared S3 download of this user, once: null while it is not ready.
     *
     * @return array{status: string, url?: string, message?: string}|null
     */
    public static function pullDownload(string $downloadId, int $userId): ?array
    {
        $result = Cache::get(PrepareFileDownloadJob::cacheKey($downloadId));
        if (! is_array($result) || ($result['user_id'] ?? null) !== $userId) {
            return null;
        }
        Cache::forget(PrepareFileDownloadJob::cacheKey($downloadId));

        return $result;
    }

    /**
     * The path of an entry of the current folder. Rejects names that leave the folder.
     */
    public static function childPath(string $currentPath, string $name): string
    {
        if ($name === '' || $name === '.' || $name === '..' || str_contains($name, '/') || str_contains($name, '\\') || str_contains($name, "\0")) {
            throw new \InvalidArgumentException('Invalid file name.');
        }
        validateShellSafePath($name, 'file name');

        return rtrim($currentPath, '/').'/'.$name;
    }

    /**
     * Reduce a client-supplied upload name to a single safe basename,
     * stripping any directory traversal before it reaches the container.
     */
    public static function sanitizeUploadName(string $name): string
    {
        $name = basename(str_replace('\\', '/', $name));
        if ($name === '' || preg_match('/^\.+$/', $name) === 1) {
            throw new \RuntimeException('Invalid file name.');
        }

        return $name;
    }

    /**
     * @return array<int, array{label: string, path: string}>
     */
    public static function breadcrumbs(string $currentPath): array
    {
        $crumbs = [['label' => '/', 'path' => '/']];
        $accumulated = '';
        foreach (array_filter(explode('/', $currentPath)) as $segment) {
            $accumulated .= '/'.$segment;
            $crumbs[] = ['label' => $segment, 'path' => $accumulated];
        }

        return $crumbs;
    }

    /**
     * Map a filename to a Monaco language id for the editor. Falls back to
     * well-known whole-file names so extension-less files still highlight.
     */
    public static function guessLanguage(string $name): string
    {
        $extMap = [
            'js' => 'javascript', 'mjs' => 'javascript', 'cjs' => 'javascript', 'ts' => 'typescript',
            'json' => 'json', 'php' => 'php', 'py' => 'python', 'rb' => 'ruby', 'go' => 'go',
            'rs' => 'rust', 'java' => 'java', 'sh' => 'shell', 'bash' => 'shell', 'zsh' => 'shell',
            'yml' => 'yaml', 'yaml' => 'yaml', 'toml' => 'ini', 'ini' => 'ini', 'env' => 'ini',
            'conf' => 'ini', 'cnf' => 'ini', 'md' => 'markdown', 'markdown' => 'markdown', 'html' => 'html',
            'htm' => 'html', 'xml' => 'xml', 'svg' => 'xml', 'css' => 'css', 'scss' => 'scss',
            'sql' => 'sql', 'dockerfile' => 'dockerfile',
        ];

        $base = strtolower(basename($name));

        // Whole-name matches for common extension-less/dotfiles.
        $nameMap = [
            'dockerfile' => 'dockerfile', 'containerfile' => 'dockerfile',
            '.gitignore' => 'ini', '.dockerignore' => 'ini', '.editorconfig' => 'ini',
            '.npmrc' => 'ini', '.gitconfig' => 'ini',
            '.bashrc' => 'shell', '.bash_profile' => 'shell', '.bash_aliases' => 'shell',
            '.profile' => 'shell', '.zshrc' => 'shell', '.zprofile' => 'shell',
        ];
        if (isset($nameMap[$base])) {
            return $nameMap[$base];
        }
        if ($base === '.env' || str_starts_with($base, '.env.')) {
            return 'ini';
        }

        $ext = strtolower(pathinfo($name, PATHINFO_EXTENSION));

        return $extMap[$ext] ?? '';
    }
}
