<?php

namespace App\Http\Controllers\Web\Resource;

use App\Http\Controllers\Controller;
use App\Models\NodeWorkload;
use App\Services\ContainerFilesystemService;
use App\Services\ResourceFileBrowser;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Files page of applications, databases, and services (Livewire
 * Project\Shared\FileBrowser): pages/Resource/Files.svelte inside the resource layout.
 *
 * The page is stateless: each JSON endpoint gets the container, the folder, and the helper mode from the client, checks
 * the access like FileBrowser::authorizeFileAccess() (canAccessTerminal, view, the team of the resource), checks that the
 * container still runs (FileBrowser::guard()), and answers with the new listing. A cluster application shows the same
 * browser as a section (Sections\ClusterFilesSection) and needs `update` and nodesEnabled(), as in Livewire.
 */
class FileBrowserController extends Controller
{
    /**
     * Registers the JSON endpoints inside the route group of a resource type.
     *
     * @param  'application'|'database'|'service'|'cluster-application'  $type
     */
    public static function routes(string $type): void
    {
        Route::middleware('can.access.terminal')->prefix('/files')->name("project.{$type}.files.")->controller(self::class)->group(function () {
            Route::post('/load', 'load')->name('load');
            Route::post('/list', 'list')->name('list');
            Route::post('/create', 'create')->name('create');
            Route::post('/chmod', 'chmod')->name('chmod');
            Route::post('/rename', 'rename')->name('rename');
            Route::post('/delete', 'delete')->name('delete');
            Route::post('/read', 'read')->name('read');
            Route::post('/write', 'write')->name('write');
            Route::post('/upload', 'upload')->name('upload');
            Route::post('/download', 'download')->name('download');
            Route::post('/downloads', 'downloads')->name('downloads');
        });
    }

    /**
     * FileBrowser::mount(): the files load in a second request (load()) when the resource runs.
     */
    public function show(Request $request): Response
    {
        $resolved = $this->authorizeFileAccess($request);
        $resource = $resolved->resource;
        $routeName = (string) $request->route()?->getName();
        $parameters = $resolved->routeParameters();
        $type = $resolved->type;

        return Inertia::render('Resource/Files', [
            'title' => Str::limit((string) $resource->name, 10).' > Files | Coolify',
            'layout' => fn () => ResourceLayout::props($resolved, $request, $routeName),
            'navContext' => [['depth' => 0, 'label' => 'Dashboard', 'backTitle' => 'Back to the main menu', 'name' => $resource->name]],
            'breadcrumbs' => fn () => ResourceLayout::breadcrumbs($resolved),
            'files' => self::filesProp($resource, $type, $parameters),
        ]);
    }

    /**
     * The `files` prop of components/resource/FileBrowser.svelte.
     *
     * @param  array<string, string>  $parameters  The route parameters of the resource.
     * @return array<string, mixed>
     */
    public static function filesProp(Model $resource, string $type, array $parameters): array
    {
        return [
            'containerRunning' => (bool) $resource->isRunning(),
            'maxUploadKilobytes' => ResourceFileBrowser::MAX_UPLOAD_KILOBYTES,
            'editorLimit' => $resource instanceof NodeWorkload
                ? ['bytes' => ContainerFilesystemService::MAX_NODE_WRITE_SIZE, 'label' => formatBytes(ContainerFilesystemService::MAX_NODE_WRITE_SIZE)]
                : null,
            'urls' => collect(['load', 'list', 'create', 'chmod', 'rename', 'delete', 'read', 'write', 'upload', 'download', 'downloads'])
                ->mapWithKeys(fn (string $name): array => [$name => route("project.{$type}.files.{$name}", $parameters, absolute: false)])
                ->all(),
        ];
    }

    /**
     * FileBrowser::loadFiles(): the running containers and the default folder of the first one.
     */
    public function load(Request $request): JsonResponse
    {
        $resolved = $this->authorizeFileAccess($request);
        $browser = new ResourceFileBrowser($resolved->resource);

        try {
            $containers = $resolved->resource->isRunning() ? $browser->containers() : [];
            $container = $containers[0] ?? null;
            if ($container === null) {
                return response()->json(['state' => ['containerRunning' => false, 'containers' => [], 'container' => null, ...$this->emptyListing()]]);
            }

            return response()->json(['state' => $this->state($browser, $containers, $container, $browser->filesystem($container, false)->defaultRoot(), false)]);
        } catch (\Throwable $e) {
            return response()->json(['loadFailed' => true, ...$this->errorBody($e)]);
        }
    }

    /**
     * FileBrowser::selectContainer(), open(), goTo(), and refresh(): lists a folder of a running container. Without a
     * path, the default folder of the container.
     */
    public function list(Request $request): JsonResponse
    {
        $request->validate(['name' => ['nullable', 'string', 'max:255']]);

        return $this->run($request, function (ResourceFileBrowser $browser, array $containers, string $container, ?string $path, bool $useHelper) use ($request) {
            if ($path === null) {
                $useHelper = false;
                $path = $browser->filesystem($container, false)->defaultRoot();
            } elseif ($request->filled('name')) {
                if ($this->isHelperSymlink($browser, $container, $path, $useHelper, (string) $request->input('name'))) {
                    return $this->symlinkError();
                }
                $path = ResourceFileBrowser::childPath($path, (string) $request->input('name'));
            }

            return $this->state($browser, $containers, $container, $path, $useHelper);
        }, pathRequired: false);
    }

    /**
     * FileBrowser::createFile() and createDirectory().
     */
    public function create(Request $request): JsonResponse
    {
        $request->validate([
            'name' => ['required', 'string', 'max:255'],
            'kind' => ['required', 'string', 'in:file,directory'],
        ]);

        return $this->run($request, function (ResourceFileBrowser $browser, array $containers, string $container, string $path, bool $useHelper) use ($request) {
            $target = ResourceFileBrowser::childPath($path, (string) $request->input('name'));
            $filesystem = $browser->filesystem($container, $useHelper);
            if ($request->input('kind') === 'directory') {
                $filesystem->makeDirectory($target);
            } else {
                $filesystem->createFile($target);
            }

            return [$this->state($browser, $containers, $container, $path, $useHelper), $request->input('kind') === 'directory' ? 'Folder created.' : 'File created.'];
        });
    }

    /**
     * FileBrowser::chmodEntry(). ContainerFilesystemService accepts only an octal mode.
     */
    public function chmod(Request $request): JsonResponse
    {
        $request->validate([
            'name' => ['required', 'string', 'max:255'],
            'mode' => ['required', 'string', 'max:8'],
        ]);

        return $this->run($request, function (ResourceFileBrowser $browser, array $containers, string $container, string $path, bool $useHelper) use ($request) {
            $browser->filesystem($container, $useHelper)->chmod(ResourceFileBrowser::childPath($path, (string) $request->input('name')), (string) $request->input('mode'));

            return [$this->state($browser, $containers, $container, $path, $useHelper), 'Permissions updated.'];
        });
    }

    /**
     * FileBrowser::renameEntry().
     */
    public function rename(Request $request): JsonResponse
    {
        $request->validate([
            'name' => ['required', 'string', 'max:255'],
            'newName' => ['required', 'string', 'max:255'],
        ]);

        return $this->run($request, function (ResourceFileBrowser $browser, array $containers, string $container, string $path, bool $useHelper) use ($request) {
            $browser->filesystem($container, $useHelper)->rename(
                ResourceFileBrowser::childPath($path, (string) $request->input('name')),
                ResourceFileBrowser::childPath($path, (string) $request->input('newName')),
            );

            return [$this->state($browser, $containers, $container, $path, $useHelper), 'Renamed.'];
        });
    }

    /**
     * FileBrowser::deleteEntry().
     */
    public function delete(Request $request): JsonResponse
    {
        $request->validate(['name' => ['required', 'string', 'max:255']]);

        return $this->run($request, function (ResourceFileBrowser $browser, array $containers, string $container, string $path, bool $useHelper) use ($request) {
            $browser->filesystem($container, $useHelper)->delete(ResourceFileBrowser::childPath($path, (string) $request->input('name')));

            return [$this->state($browser, $containers, $container, $path, $useHelper), 'Deleted.'];
        });
    }

    /**
     * FileBrowser::openEditor(): the content and the Monaco language of a text file.
     */
    public function read(Request $request): JsonResponse
    {
        $request->validate(['name' => ['required', 'string', 'max:255']]);

        return $this->run($request, function (ResourceFileBrowser $browser, array $containers, string $container, string $path, bool $useHelper) use ($request) {
            $name = (string) $request->input('name');
            if ($this->isHelperSymlink($browser, $container, $path, $useHelper, $name)) {
                return $this->symlinkError();
            }
            $target = ResourceFileBrowser::childPath($path, $name);
            $filesystem = $browser->filesystem($container, $useHelper);
            try {
                // read() guards binary/oversized files internally and throws.
                $content = $filesystem->read($target);
            } catch (\RuntimeException) {
                return SectionResponse::error("Can't edit this file - it's binary or larger than ".formatBytes($filesystem->editableSize()).'. Download it instead.');
            }

            return response()->json(['editor' => ['path' => $target, 'name' => $name, 'content' => $content, 'language' => ResourceFileBrowser::guessLanguage($name)]]);
        });
    }

    /**
     * FileBrowser::saveEditor(): writes the file of the editor, a file of the current folder.
     */
    public function write(Request $request): JsonResponse
    {
        $request->validate([
            'name' => ['required', 'string', 'max:255'],
            'content' => ['present', 'nullable', 'string'],
        ]);

        // The JSON body as the browser sent it: TrimStrings and ConvertEmptyStringsToNull change $request->input().
        $body = json_decode($request->getContent(), true);
        $content = is_array($body) ? ($body['content'] ?? '') : (string) $request->input('content');
        if (! is_string($content)) {
            throw ValidationException::withMessages(['content' => 'This field must be a text.']);
        }

        return $this->run($request, function (ResourceFileBrowser $browser, array $containers, string $container, string $path, bool $useHelper) use ($request, $content) {
            $browser->filesystem($container, $useHelper)->write(ResourceFileBrowser::childPath($path, (string) $request->input('name')), $content);

            return [$this->state($browser, $containers, $container, $path, $useHelper), 'Saved.'];
        });
    }

    /**
     * FileBrowser::uploadFile(): a multipart upload into the current folder.
     */
    public function upload(Request $request): JsonResponse
    {
        $request->validate(['upload' => ['required', 'file', 'max:'.ResourceFileBrowser::MAX_UPLOAD_KILOBYTES]]);

        return $this->run($request, function (ResourceFileBrowser $browser, array $containers, string $container, string $path, bool $useHelper) use ($request) {
            $upload = $request->file('upload');
            $filename = ResourceFileBrowser::sanitizeUploadName($upload->getClientOriginalName());
            $browser->filesystem($container, $useHelper)->upload($upload->getRealPath(), ResourceFileBrowser::childPath($path, $filename));

            return [$this->state($browser, $containers, $container, $path, $useHelper), 'Uploaded.'];
        });
    }

    /**
     * FileBrowser::download(): a URL of the streaming route, or the id of an S3 download that downloads() reports.
     */
    public function download(Request $request): JsonResponse
    {
        $request->validate(['name' => ['required', 'string', 'max:255']]);

        return $this->run($request, function (ResourceFileBrowser $browser, array $containers, string $container, string $path, bool $useHelper) use ($request) {
            $name = (string) $request->input('name');
            if ($this->isHelperSymlink($browser, $container, $path, $useHelper, $name)) {
                return $this->symlinkError();
            }
            $result = $browser->prepareDownload($container, $useHelper, ResourceFileBrowser::childPath($path, $name), $name, (int) $request->user()->id);

            return match ($result['type']) {
                'redirect' => response()->json(['redirect' => $result['url']]),
                // At most ContainerFilesystemService::MAX_NODE_DOWNLOAD_SIZE.
                'content' => response()->json(['file' => ['name' => $result['name'], 'content' => base64_encode($result['content'])]]),
                'pending' => SectionResponse::toasts([['info', 'Info', e($result['message'])]], ['pending' => $result['id']]),
                default => SectionResponse::error(e($result['message'])),
            };
        });
    }

    /**
     * FileBrowser::checkDownloads(), polled while S3 downloads are prepared (POST: SwitchToResourceTeam switches only on
     * GET). Answers the finished downloads of this user.
     */
    public function downloads(Request $request): JsonResponse
    {
        $this->authorizeFileAccess($request);
        $request->validate(['ids' => ['required', 'array', 'max:20'], 'ids.*' => ['required', 'string', 'uuid']]);

        $finished = [];
        foreach ($request->input('ids') as $downloadId) {
            $result = ResourceFileBrowser::pullDownload($downloadId, (int) $request->user()->id);
            if ($result !== null) {
                $finished[] = ['id' => $downloadId, 'url' => $result['status'] === 'ready' ? ($result['url'] ?? null) : null, 'message' => $result['status'] === 'ready' ? null : ($result['message'] ?? null)];
            }
        }

        return response()->json(['finished' => $finished]);
    }

    /**
     * FileBrowser::guard() around an action: access, a running container that the client named, and the folder.
     * The action returns a JsonResponse, the new state, or [state, success message]. Errors answer an error toast
     * (handleError()).
     *
     * @param  callable(ResourceFileBrowser, list<string>, string, ?string, bool): (JsonResponse|array<int|string, mixed>)  $action
     */
    private function run(Request $request, callable $action, bool $pathRequired = true): JsonResponse
    {
        $resolved = $this->authorizeFileAccess($request);
        $request->validate([
            'container' => ['required', 'string', 'max:255'],
            'path' => [$pathRequired ? 'required' : 'nullable', 'string', 'starts_with:/', 'max:4096', 'not_regex:/\x00/'],
            'useHelper' => ['boolean'],
        ]);
        $browser = new ResourceFileBrowser($resolved->resource);
        $path = $request->input('path');
        $path = $path === null ? null : ($path === '/' ? '/' : rtrim((string) $path, '/'));

        try {
            $containers = $resolved->resource->isRunning() ? $browser->containers() : [];
            $container = (string) $request->input('container');
            if (! in_array($container, $containers, true)) {
                return SectionResponse::toasts([['error', 'Error', 'Container is not running.']], ['state' => ['containerRunning' => false, 'containers' => [], 'container' => null, ...$this->emptyListing()]], 409);
            }

            $result = $action($browser, $containers, $container, $path, $request->boolean('useHelper'));
        } catch (\Throwable $e) {
            return response()->json($this->errorBody($e), 200);
        }

        if ($result instanceof JsonResponse) {
            return $result;
        }
        if (array_is_list($result)) {
            return SectionResponse::toasts([['success', 'Success', e($result[1])]], ['state' => $result[0]]);
        }

        return response()->json(['state' => $result]);
    }

    /**
     * The state of the page after a listing.
     *
     * @param  list<string>  $containers
     * @return array<string, mixed>
     */
    private function state(ResourceFileBrowser $browser, array $containers, string $container, string $path, bool $useHelper): array
    {
        $listing = $browser->list($container, $path, $useHelper);

        return [
            'containerRunning' => true,
            'containers' => $containers,
            'containerLabels' => (object) $browser->containerLabels(),
            'container' => $container,
            'path' => $path,
            'breadcrumbs' => ResourceFileBrowser::breadcrumbs($path),
            'useHelper' => $listing['useHelper'],
            'shellUnavailable' => $listing['shellUnavailable'],
            'helperError' => $listing['helperError'],
            // The size and time as the Blade view formats them.
            'entries' => array_map(fn (array $entry): array => [
                ...$entry,
                'sizeLabel' => $entry['type'] === 'dir' ? '-' : formatBytes($entry['size']),
                'mtimeLabel' => $entry['mtime'] ? Carbon::createFromTimestamp($entry['mtime'])->toDateTimeString() : '-',
            ], $listing['entries']),
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private function emptyListing(): array
    {
        return ['containerLabels' => (object) [], 'path' => '', 'breadcrumbs' => [], 'useHelper' => false, 'shellUnavailable' => false, 'helperError' => null, 'entries' => []];
    }

    /**
     * FileBrowser::isHelperSymlink(): the helper resolves absolute symlinks in its own file system.
     */
    private function isHelperSymlink(ResourceFileBrowser $browser, string $container, string $path, bool $useHelper, string $name): bool
    {
        if (! $useHelper) {
            return false;
        }

        return collect($browser->list($container, $path, true)['entries'])->contains(fn (array $entry) => $entry['name'] === $name && $entry['type'] === 'symlink');
    }

    private function symlinkError(): JsonResponse
    {
        return SectionResponse::error('Symlinks cannot be opened in a container without a shell. Open the target path instead.');
    }

    /**
     * handleError() of Livewire: an error toast with the message.
     *
     * @return array<string, mixed>
     */
    private function errorBody(\Throwable $e): array
    {
        if ($e instanceof ModelNotFoundException) {
            throw $e;
        }
        try {
            $message = handleError($e);
        } catch (\Exception $handled) {
            $message = $handled->getMessage();
        }

        return ['toasts' => [['type' => 'error', 'title' => 'Error', 'description' => e((string) $message)]]];
    }

    /**
     * FileBrowser::mount() and authorizeFileAccess(): the terminal gate, the view policy, and the team of the resource.
     */
    private function authorizeFileAccess(Request $request): ConfigurationResource
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $this->authorize('canAccessTerminal');
        $this->authorize('view', $resolved->resource);
        if ($resolved->resource instanceof NodeWorkload) {
            abort_unless(nodesEnabled(), 404);
            $this->authorize('update', $resolved->resource);
        }
        abort_unless((int) $resolved->project->team_id === (int) $request->user()->currentTeam()->id, 403);

        return $resolved;
    }
}
