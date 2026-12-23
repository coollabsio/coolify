<?php

namespace App\Livewire\Project\Shared;

use App\Http\Middleware\LimitLivewireUploads;
use App\Models\Application;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Models\Service;
use App\Services\ContainerFilesystemService;
use App\Services\ResourceFileBrowser;
use Illuminate\Contracts\View\View;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Livewire\Features\SupportFileUploads\TemporaryUploadedFile;
use Livewire\WithFileUploads;
use Symfony\Component\HttpFoundation\StreamedResponse;

class FileBrowser extends Component
{
    use AuthorizesRequests;
    use WithFileUploads;

    #[Locked]
    public Model $resource;

    /** 250 MB in KB, the PHP `post_max_size` of the Coolify container. */
    private const MAX_UPLOAD_KILOBYTES = ResourceFileBrowser::MAX_UPLOAD_KILOBYTES;

    #[Locked]
    public string $type = '';

    #[Locked]
    public bool $containerRunning = false;

    #[Locked]
    public bool $filesLoaded = false;

    #[Locked]
    public bool $loadFailed = false;

    /** The container has no usable shell, so a helper container reaches its files. */
    #[Locked]
    public bool $useHelper = false;

    #[Locked]
    public bool $shellUnavailable = false;

    /** Why the helper container failed, shown when the reason is known. */
    #[Locked]
    public ?string $helperError = null;

    #[Locked]
    public ?string $container = null;

    /** @var array<int, string> */
    #[Locked]
    public array $availableContainers = [];

    /** @var array<string, string> Picker labels of cluster containers, keyed by `nodeUuid:container`. */
    #[Locked]
    public array $containerLabels = [];

    /** Kept for one request only: it holds the resolved containers of a cluster resource. */
    protected ?ResourceFileBrowser $browser = null;

    public string $currentPath = '';

    /** @var array<int, array{name:string,type:string,size:int,mtime:int}> */
    public array $entries = [];

    #[Locked]
    public ?string $editingPath = null;

    public bool $editorOpen = false;

    public string $editorContent = '';

    public string $editorLanguage = '';

    public ?TemporaryUploadedFile $upload = null;

    /** @var array<int, string> */
    #[Locked]
    public array $pendingDownloads = [];

    /** @var array<string, mixed> */
    public array $parameters = [];

    public function mount(?Model $resource = null): void
    {
        $this->parameters = get_route_parameters();
        $this->resource = $resource ?? $this->resolveResourceFromRoute();

        // Security gate first, before any server or container resolution.
        $this->authorizeFileAccess();
        $this->type = $this->resolveType($this->resource);
        $this->containerRunning = (bool) $this->resource->isRunning();

        $this->filesLoaded = ! $this->containerRunning;
    }

    public function loadFiles(): void
    {
        $this->authorizeFileAccess();
        if ($this->filesLoaded) {
            return;
        }
        $this->loadFailed = false;
        $this->containerRunning = (bool) $this->resource->isRunning();

        try {
            $this->availableContainers = $this->containerRunning ? $this->resolveContainers() : [];
            $this->container = $this->availableContainers[0] ?? null;
            $this->useHelper = false;
            if (is_null($this->container)) {
                $this->containerRunning = false;
            } else {
                $this->currentPath = $this->service()->defaultRoot();
                $this->loadEntries();
            }
            $this->filesLoaded = true;
        } catch (\Throwable $e) {
            $this->container = null;
            $this->loadFailed = true;
            handleError($e, $this);
        }
    }

    public function selectContainer(string $name): void
    {
        $this->guard();
        if (! in_array($name, $this->availableContainers, true)) {
            return;
        }
        $this->closeEditor();
        $this->container = $name;
        $this->useHelper = false;
        $this->currentPath = $this->service()->defaultRoot();
        $this->loadEntries();
    }

    public function open(string $name): void
    {
        $this->guard();
        if ($this->isHelperSymlink($name)) {
            return;
        }
        $this->currentPath = $this->childPath($name);
        $this->loadEntries();
    }

    public function goTo(string $path): void
    {
        $this->guard();
        if (! str_starts_with($path, '/')) {
            return;
        }
        $this->currentPath = $path === '/' ? '/' : rtrim($path, '/');
        $this->loadEntries();
    }

    public function refresh(): void
    {
        $this->guard();
        $this->loadEntries();
    }

    public function createDirectory(string $name): void
    {
        $this->guard();
        try {
            $this->service()->makeDirectory($this->childPath($name));
            $this->loadEntries();
            $this->dispatch('success', 'Folder created.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function createFile(string $name): void
    {
        $this->guard();
        try {
            $this->service()->createFile($this->childPath($name));
            $this->loadEntries();
            $this->dispatch('success', 'File created.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function chmodEntry(string $name, string $mode): void
    {
        $this->guard();
        try {
            $this->service()->chmod($this->childPath($name), $mode);
            $this->loadEntries();
            $this->dispatch('success', 'Permissions updated.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function renameEntry(string $from, string $newName): void
    {
        $this->guard();
        try {
            $this->service()->rename($this->childPath($from), $this->childPath($newName));
            $this->loadEntries();
            $this->dispatch('success', 'Renamed.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function deleteEntry(string $name): void
    {
        $this->guard();
        try {
            $this->service()->delete($this->childPath($name));
            $this->loadEntries();
            $this->dispatch('success', 'Deleted.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function openEditor(string $name): void
    {
        $this->guard();
        if ($this->isHelperSymlink($name)) {
            return;
        }
        $path = $this->childPath($name);
        try {
            // read() guards binary/oversized files internally and throws.
            $this->editorContent = $this->service()->read($path);
            $this->editorLanguage = $this->guessLanguage($name);
            $this->editingPath = $path;
            $this->editorOpen = true;
            // Push content + language into the mounted Monaco editor. It lives
            // behind wire:ignore, so a dispatched event is how it receives them.
            $this->dispatch('load-file-editor', content: $this->editorContent, language: $this->editorLanguage);
        } catch (\RuntimeException $e) {
            $this->dispatch('error', "Can't edit this file - it's binary or larger than ".formatBytes($this->service()->editableSize()).'. Download it instead.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function saveEditor(): void
    {
        $this->guard();
        if (is_null($this->editingPath)) {
            return;
        }
        try {
            $this->service()->write($this->editingPath, $this->editorContent);
            $this->editingPath = null;
            $this->editorOpen = false;
            $this->editorContent = '';
            $this->loadEntries();
            $this->dispatch('success', 'Saved.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function closeEditor(): void
    {
        $this->editingPath = null;
        $this->editorOpen = false;
        $this->editorContent = '';
    }

    /**
     * The global Livewire upload rule is small, so only users who may use the file browser get a URL with its larger limit.
     */
    public function _startUpload($name, $fileInfo, $isMultiple): void
    {
        $this->authorizeFileAccess();
        $this->dispatch('upload:generatedSignedUrl', name: $name, url: LimitLivewireUploads::signedUploadUrl(self::MAX_UPLOAD_KILOBYTES))->self();
    }

    public function uploadFile(): void
    {
        $this->guard();
        $this->validate(['upload' => 'required|file|max:'.self::MAX_UPLOAD_KILOBYTES]);
        try {
            $localTmp = $this->upload->getRealPath();
            $filename = $this->sanitizeUploadName($this->upload->getClientOriginalName());
            $this->service()->upload($localTmp, $this->childPath($filename));
            $this->upload = null;
            $this->loadEntries();
            $this->dispatch('success', 'Uploaded.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function download(string $name): ?StreamedResponse
    {
        $this->guard();
        if ($this->isHelperSymlink($name)) {
            return null;
        }
        try {
            $result = $this->browser()->prepareDownload($this->container, $this->useHelper, $this->childPath($name), $name, auth()->id());
            if ($result['type'] === 'pending') {
                $this->pendingDownloads[] = $result['id'];
                $this->dispatch('info', $result['message']);

                return null;
            }
            if ($result['type'] === 'redirect') {
                $this->redirect($result['url']);

                return null;
            }
            if ($result['type'] === 'content') {
                return response()->streamDownload(function () use ($result): void {
                    echo $result['content'];
                }, $result['name']);
            }
            $this->dispatch('error', $result['message']);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }

        return null;
    }

    /**
     * Polled while S3 downloads are prepared. Opens each finished link once.
     */
    public function checkDownloads(): void
    {
        $this->authorizeFileAccess();
        foreach ($this->pendingDownloads as $index => $downloadId) {
            $result = ResourceFileBrowser::pullDownload($downloadId, auth()->id());
            if ($result === null) {
                continue;
            }

            unset($this->pendingDownloads[$index]);
            if ($result['status'] === 'ready') {
                $this->dispatch('open-file-download', url: $result['url']);
            } else {
                $this->dispatch('error', $result['message']);
            }
        }
        $this->pendingDownloads = array_values($this->pendingDownloads);
    }

    /**
     * Reduce a client-supplied upload name to a single safe basename,
     * stripping any directory traversal before it reaches the container.
     */
    protected function sanitizeUploadName(string $name): string
    {
        return ResourceFileBrowser::sanitizeUploadName($name);
    }

    /**
     * Map a filename to a Monaco language id for the editor.
     */
    protected function guessLanguage(string $name): string
    {
        return ResourceFileBrowser::guessLanguage($name);
    }

    protected function childPath(string $name): string
    {
        return ResourceFileBrowser::childPath($this->currentPath, $name);
    }

    protected function authorizeFileAccess(): void
    {
        $this->authorize('canAccessTerminal');
        $this->resource->refresh();
        $this->authorize('view', $this->resource);
        if ($this->resource instanceof NodeWorkload) {
            abort_unless(nodesEnabled(), 404);
            // Like the cluster terminal: a command in the container needs write access to the resource.
            $this->authorize('update', $this->resource);

            return;
        }
        abort_unless((int) $this->resource->environment->project->team_id === (int) auth()->user()->currentTeam()->id, 403);
    }

    protected function guard(): void
    {
        $this->authorizeFileAccess();
        $this->type = $this->resolveType($this->resource);
        $this->containerRunning = (bool) $this->resource->isRunning();
        $this->availableContainers = $this->containerRunning ? $this->resolveContainers() : [];
        if (! $this->containerRunning || is_null($this->container) || ! in_array($this->container, $this->availableContainers, true)) {
            throw new \RuntimeException('Container is not running.');
        }
    }

    /**
     * @return array<int, array{label:string,path:string}>
     */
    public function breadcrumbs(): array
    {
        return ResourceFileBrowser::breadcrumbs($this->currentPath);
    }

    protected function loadEntries(): void
    {
        $this->shellUnavailable = false;
        $this->helperError = null;
        $listing = $this->browser()->list($this->container, $this->currentPath, $this->useHelper, function (): void {
            $this->useHelper = true;
        });
        $this->useHelper = $listing['useHelper'];
        $this->shellUnavailable = $listing['shellUnavailable'];
        $this->helperError = $listing['helperError'];
        $this->entries = $listing['entries'];
    }

    protected function browser(): ResourceFileBrowser
    {
        return $this->browser ??= new ResourceFileBrowser($this->resource);
    }

    protected function service(): ContainerFilesystemService
    {
        return $this->browser()->filesystem($this->container, $this->useHelper);
    }

    /**
     * The helper resolves absolute symlinks in its own file system, not in the
     * container, so it would show the wrong files. It cannot change them,
     * because its root file system is read-only.
     */
    protected function isHelperSymlink(string $name): bool
    {
        if (! $this->useHelper || ! collect($this->entries)->contains(fn (array $entry) => $entry['name'] === $name && $entry['type'] === 'symlink')) {
            return false;
        }
        $this->dispatch('error', 'Symlinks cannot be opened in a container without a shell. Open the target path instead.');

        return true;
    }

    protected function server(): Server
    {
        return $this->browser()->server();
    }

    protected function resolveResourceFromRoute(): Model
    {
        $parameters = get_route_parameters();
        $teamId = data_get(auth()->user()->currentTeam(), 'id');

        if ($uuid = data_get($parameters, 'application_uuid')) {
            return Application::ownedByCurrentTeam()->where('uuid', $uuid)->firstOrFail();
        }
        if ($uuid = data_get($parameters, 'service_uuid')) {
            return Service::ownedByCurrentTeam()->where('uuid', $uuid)->firstOrFail();
        }
        if ($uuid = data_get($parameters, 'database_uuid')) {
            $resource = getResourceByUuid($uuid, $teamId);
            if (is_null($resource)) {
                abort(404);
            }

            return $resource;
        }

        abort(404);
    }

    protected function resolveType(Model $resource): string
    {
        return (new ResourceFileBrowser($resource))->type();
    }

    /**
     * @return array<int, string>
     */
    protected function resolveContainers(): array
    {
        $containers = $this->browser()->containers();
        $this->containerLabels = $this->browser()->containerLabels();

        return $containers;
    }

    public function render(): View
    {
        return view('livewire.project.shared.file-browser');
    }
}
