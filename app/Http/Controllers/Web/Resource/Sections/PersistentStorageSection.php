<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\ResourceStorage\AddDirectoryMount;
use App\Actions\ResourceStorage\AddFileMount;
use App\Actions\ResourceStorage\AddHostFileMount;
use App\Actions\ResourceStorage\AddVolumeMount;
use App\Actions\ResourceStorage\DeletePersistentVolume;
use App\Actions\ResourceStorage\FileStorageMount;
use App\Actions\ResourceStorage\ListResourceVolumes;
use App\Actions\ResourceStorage\UpdatePersistentVolume;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Resource\VolumeBackups\VolumeBackupController;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Service;
use App\Support\ResourceStorageMounts;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;

/**
 * The persistent storage of applications and databases (Livewire Project\Service\Storage with its children
 * Project\Shared\Storages\All and Project\Service\FileStorage), and the storages of services (one Storage per service
 * application and database): components/resource/sections/PersistentStorage.svelte.
 *
 * Each storage block is a "target": `self` (the application or database of the page) or `application:<id>` /
 * `database:<id>` (a service application or database of the service of the page). Every endpoint resolves the target
 * in the resource of the route and authorizes on it, like the Livewire component of that target.
 */
class PersistentStorageSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.persistent-storage', 'project.database.persistent-storage', 'project.service.storages'];
    }

    public static function component(): string
    {
        return 'PersistentStorage';
    }

    public static function props(Model $resource, Request $request): array
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $parameters = $resolved->routeParameters();
        $type = $resolved->type;

        if ($resource instanceof Service) {
            $targets = $resource->applications->sort()->map(fn ($application) => ['application:'.$application->id, $application])
                ->concat($resource->databases->sort()->map(fn ($database) => ['database:'.$database->id, $database]))
                ->values();
        } else {
            $targets = collect([['self', $resource]]);
        }

        $backupCreate = self::backupCreateProps($resolved);

        $urls = collect([
            'addVolume' => 'add-volume', 'addFile' => 'add-file', 'addHostFile' => 'add-host-file', 'addDirectory' => 'add-directory',
            'updateVolume' => 'volume-update', 'previewSuffix' => 'volume-preview-suffix', 'deleteVolume' => 'volume-delete',
            'existingVolumes' => 'existing-volumes',
            ...($type === 'database' ? [] : ['volumeUsage' => 'volume-usage']),
            'saveFile' => 'file-save', 'fileSettings' => 'file-settings', 'convertFile' => 'file-convert',
            'loadFile' => 'file-load', 'deleteFile' => 'file-delete', 'useVariablePath' => 'file-variable-path',
        ])->map(fn (string $name) => route("project.{$type}.persistent-storage.{$name}", $parameters, absolute: false))->all();

        return [
            'isService' => $resource instanceof Service,
            'blocks' => $targets->map(fn (array $target) => self::block($target[0], $target[1], $resolved, $backupCreate))->all(),
            'urls' => $urls,
        ];
    }

    /**
     * The "New scheduled backup" dialog of the volume and directory rows (VolumeBackupController::createProps()).
     *
     * @return array<string, mixed>|null
     */
    private static function backupCreateProps(ConfigurationResource $resolved): ?array
    {
        $resource = $resolved->resource;
        if (! ($resource instanceof Application || $resource instanceof Service) || ! Gate::allows('update', $resource)) {
            return null;
        }
        $routeName = $resource instanceof Application ? 'project.application.backup.create' : 'project.service.volume-backups.create';
        if (! Route::has($routeName)) {
            return null;
        }

        return app(VolumeBackupController::class)->createProps($resolved);
    }

    /**
     * One Livewire Storage component: the add menu, the counts, the volumes (All), the files and directories
     * (FileStorage), and the external volumes.
     *
     * @param  array<string, mixed>|null  $backupCreate
     * @return array<string, mixed>
     */
    private static function block(string $target, Model $resource, ConfigurationResource $resolved, ?array $backupCreate): array
    {
        $canUpdate = Gate::allows('update', $resource);
        $isStandalone = str($resource->getMorphClass())->contains('Standalone');
        $isApplicationOrDatabase = $resource instanceof Application || $isStandalone;

        $volumes = ListResourceVolumes::run($resource, $canUpdate, checkUsage: false);
        $fileMounts = $resource->fileStorages()->get();
        $files = $fileMounts->where('is_directory', false)->values();
        $directories = $fileMounts->where('is_directory', true)->values();
        $counts = ['volumes' => $resource->persistentStorages->count(), 'files' => $files->count(), 'directories' => $directories->count()];

        $isBackupSolutionAvailable = method_exists($resource, 'isBackupSolutionAvailable') && $resource->isBackupSolutionAvailable();
        $showBackupAction = ListResourceVolumes::showBackupAction($resource);
        $hasSourcePaths = $resource->persistentStorages->contains(fn ($storage) => filled($storage->host_path));

        return [
            'target' => $target,
            'key' => $target === 'self' ? $resolved->type.'-'.$resource->id : str_replace(':', '-', $target),
            'uuid' => $resource->uuid,
            'title' => $isApplicationOrDatabase ? 'Persistent storage' : Str::headline($resource->name),
            'sectionId' => $isApplicationOrDatabase ? 'storage-mounts-section' : 'storage-service-'.$resource->uuid,
            'isApplicationOrDatabase' => $isApplicationOrDatabase,
            'isApplication' => $resource instanceof Application,
            'isGitBased' => $resource instanceof Application && $resource->git_based(),
            'isCompose' => data_get($resource, 'build_pack') === 'dockercompose',
            // partials/storage-tab-panes.blade.php: the PR suffix column of the file and directory tables.
            'filePreviewSuffix' => $resource instanceof Application && $resource->git_based() && filled($resource->git_repository),
            'canUpdate' => $canUpdate,
            'canAdd' => $isApplicationOrDatabase && data_get($resource, 'build_pack') !== 'dockercompose' && $canUpdate,
            'volumeUnavailableReason' => $resource instanceof Application ? $resource->persistentStorageUnavailableReason() : null,
            'hostPath' => $isApplicationOrDatabase ? ResourceStorageMounts::hostPath($resource) : null,
            'defaultVolumeName' => ResourceStorageMounts::defaultVolumeName($resource),
            'defaultDirectorySource' => ResourceStorageMounts::defaultDirectorySource($resource),
            'directoryPlaceholder' => application_configuration_dir().'/'.$resource->uuid.'/etc/nginx',
            'counts' => $counts,
            'defaultTab' => match (true) {
                $counts['volumes'] > 0 => 'volumes',
                $counts['files'] > 0 => 'files',
                $counts['directories'] > 0 => 'directories',
                default => 'volumes',
            },
            'volumes' => [
                'supportsPreviewSuffix' => ListResourceVolumes::supportsPreviewSuffix($resource),
                'showActionsColumn' => $canUpdate,
                'showBackupAction' => $showBackupAction,
                'isComposeOrService' => ListResourceVolumes::isComposeOrService($resource),
                'hasSourcePaths' => $hasSourcePaths,
                'isBackupSolutionAvailable' => $isBackupSolutionAvailable,
                'databaseBackupUrl' => $isBackupSolutionAvailable && $canUpdate && Route::has('database.backups.schedules.create')
                    ? route('database.backups.schedules.create', ['uuid' => $resource->uuid], absolute: false)
                    : null,
                'rows' => $resource->persistentStorages->sortBy('id')
                    ->filter(fn (LocalPersistentVolume $storage) => isset($volumes['forms'][$storage->id]))
                    ->map(fn (LocalPersistentVolume $storage): array => [
                        'id' => $storage->id,
                        ...$volumes['forms'][$storage->id],
                        'hostPath' => $storage->host_path,
                        'sqlite' => $storage->standaloneSqlite ? ['name' => $storage->standaloneSqlite->name, 'href' => $storage->standaloneSqlite->link()] : null,
                        'backup' => $volumes['volumeBackupMeta'][$storage->id] ?? ['enabled' => false, 's3' => false, 'url' => null],
                    ])
                    ->values()
                    ->all(),
            ],
            'files' => $files->map(fn (LocalFileVolume $fs) => self::fileMount($resource, $fs, $canUpdate, true))->all(),
            'directories' => $directories->map(fn (LocalFileVolume $fs) => self::fileMount($resource, $fs, $canUpdate, false))->all(),
            'externalVolumes' => ResourceStorageMounts::externalVolumes($resource),
            'backupCreate' => $showBackupAction ? $backupCreate : null,
        ];
    }

    /**
     * One Livewire FileStorage component. The content is only for users who may update the resource, like syncData().
     *
     * @return array<string, mixed>
     */
    private static function fileMount(Model $resource, LocalFileVolume $fileStorage, bool $canUpdate, bool $withContent): array
    {
        // Before the content is replaced below: FileStorage::$loadedVersion of the saved fields.
        $loadedVersion = FileStorageMount::savedVersion($fileStorage);
        $isDetachedFromCompose = (bool) $fileStorage->is_detached_from_compose;
        // file-storage.blade.php $displaySourcePath: a path in a content directory of the resource starts with `.`.
        $displaySourcePath = $fileStorage->fs_path;
        foreach (rescue(fn () => $fileStorage->contentBaseDirectories(), [], false) as $directory) {
            if (str_starts_with($fileStorage->fs_path, rtrim($directory, '/').'/')) {
                $displaySourcePath = '.'.substr($fileStorage->fs_path, strlen(rtrim($directory, '/')));
                break;
            }
        }
        $keepsHostPath = ! $isDetachedFromCompose && filled($fileStorage->variable_fs_path);
        if ($withContent && strlen((string) $fileStorage->content) > LocalFileVolume::MAX_CONTENT_SIZE) {
            $fileStorage->content = LocalFileVolume::TOO_LARGE_PLACEHOLDER;
        }
        if (! $withContent) {
            $fileStorage->content = null;
        }
        $fsPath = str($fileStorage->fs_path)->startsWith('.') ? str($fileStorage->fs_path)->after('.')->value() : $fileStorage->fs_path;

        return [
            'id' => $fileStorage->id,
            'fsPath' => $fileStorage->fs_path,
            'confirmationPath' => $fsPath,
            'mountPath' => $fileStorage->mount_path,
            'isDirectory' => (bool) $fileStorage->is_directory,
            'isHostFile' => (bool) $fileStorage->is_host_file,
            'isTooLarge' => $fileStorage->is_too_large,
            'isBinary' => $fileStorage->is_binary,
            'isBasedOnGit' => (bool) $fileStorage->is_based_on_git,
            'isPreviewSuffixEnabled' => (bool) ($fileStorage->is_preview_suffix_enabled ?? true),
            'isReadOnly' => $fileStorage->shouldBeReadOnlyInUI() || $fileStorage->is_too_large || $fileStorage->is_detached_from_compose,
            'isDetachedFromCompose' => (bool) $fileStorage->is_detached_from_compose,
            'isPreserveRepository' => (bool) data_get($resource, 'settings.is_preserve_repository_enabled'),
            'content' => $canUpdate ? $fileStorage->content : null,
            'variableFsPath' => $fileStorage->variable_fs_path,
            'displaySourcePath' => $displaySourcePath,
            'keepsHostPath' => $keepsHostPath,
            'newHostPath' => $keepsHostPath ? $fileStorage->variableHostPath() : null,
            'loadedVersion' => $loadedVersion,
            ...FileStorageMount::make()->handle($resource, $fileStorage),
        ];
    }

    public static function routes(string $type): void
    {
        foreach ([
            'add-volume' => 'addVolume', 'add-file' => 'addFile', 'add-host-file' => 'addHostFile', 'add-directory' => 'addDirectory',
            'volume-update' => 'updateVolume', 'volume-preview-suffix' => 'savePreviewSuffix', 'volume-delete' => 'deleteVolume',
            'existing-volumes' => 'existingVolumes',
            ...($type === 'database' ? [] : ['volume-usage' => 'volumeUsage']),
            'file-save' => 'saveFile', 'file-settings' => 'fileSettings', 'file-convert' => 'convertFile',
            'file-load' => 'loadFile', 'file-delete' => 'deleteFile', 'file-variable-path' => 'useVariablePath',
        ] as $uri => $method) {
            Route::post("/persistent-storage/{$uri}", [self::class, $method])->name("project.{$type}.persistent-storage.{$uri}");
        }
    }

    /**
     * Storage::submitPersistentVolume().
     */
    public function addVolume(Request $request): JsonResponse
    {
        $resource = $this->target($request, 'update');
        $existingVolume = $request->filled('existing_volume') ? (string) $request->input('existing_volume') : null;
        try {
            // Rule::in() of the volumes that the server offers now, like Storage::submitPersistentVolume().
            $existingVolumes = $existingVolume !== null ? ResourceStorageMounts::existingVolumesOnServer($resource) : [];
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        if ($error = $this->validationToast($request, AddVolumeMount::rules($existingVolume, $existingVolumes), AddVolumeMount::messages())) {
            return $error;
        }
        if ($reason = $resource instanceof Application ? $resource->persistentStorageUnavailableReason() : null) {
            return SectionResponse::toasts([['error', 'Failed to add volume.', e($reason)]]);
        }
        if (! AddVolumeMount::run($resource, (string) $request->input('name'), (string) $request->input('mount_path'), $existingVolume)) {
            throw ValidationException::withMessages([$existingVolume !== null ? 'existing_volume' : 'name' => AddVolumeMount::DUPLICATE_NAME]);
        }

        return $this->added('Volume added successfully', 'volumes');
    }

    /** Only the stale entry confirmation needs a live Docker container list. */
    public function volumeUsage(Request $request): JsonResponse
    {
        $resource = $this->target($request, 'update');
        $volumes = ListResourceVolumes::run($resource, true);

        return response()->json(['usage' => collect($volumes['forms'])
            ->where('canDeleteStale', true)
            ->map(fn (array $form) => $form['usedByContainers'])]);
    }

    /**
     * Storage::loadExistingVolumes(): the Docker volumes of the server that the volume dialog offers.
     */
    public function existingVolumes(Request $request): JsonResponse
    {
        $resource = $this->target($request, 'update');

        try {
            return response()->json(['volumes' => ResourceStorageMounts::existingVolumesOnServer($resource)]);
        } catch (\Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['volumes' => []]);
        }
    }

    /**
     * Storage::submitFileStorage().
     */
    public function addFile(Request $request): JsonResponse
    {
        $resource = $this->target($request, 'update');
        if ($error = $this->validationToast($request, AddFileMount::rules())) {
            return $error;
        }

        return $this->attempt(function () use ($request, $resource) {
            AddFileMount::run($resource, (string) $request->input('file_storage_path'), $request->input('file_storage_source'), $request->input('file_storage_content'));

            return $this->added('File mount added successfully', 'files');
        });
    }

    /**
     * Storage::submitHostFileStorage().
     */
    public function addHostFile(Request $request): JsonResponse
    {
        $resource = $this->target($request, 'update');
        if ($error = $this->validationToast($request, AddHostFileMount::rules())) {
            return $error;
        }

        return $this->attempt(function () use ($request, $resource) {
            AddHostFileMount::run($resource, (string) $request->input('host_file_storage_source'), (string) $request->input('host_file_storage_destination'));

            return $this->added('Host file mount added successfully', 'files');
        });
    }

    /**
     * Storage::submitFileStorageDirectory().
     */
    public function addDirectory(Request $request): JsonResponse
    {
        $resource = $this->target($request, 'update');
        if ($error = $this->validationToast($request, AddDirectoryMount::rules())) {
            return $error;
        }

        return $this->attempt(function () use ($request, $resource) {
            AddDirectoryMount::run($resource, (string) $request->input('file_storage_directory_source'), (string) $request->input('file_storage_directory_destination'));

            return $this->added('Directory mount added successfully', 'directories');
        });
    }

    /**
     * All::submit(): saves the name and mount path of each storage in `forms` (one row on Enter, or every row with
     * unsaved changes from the unsaved changes bar), in order. A rename stops the save with `pendingRename` until the
     * client sends the same rename as `confirmedRename`. The PR suffix is saved on its own (savePreviewSuffix()).
     */
    public function updateVolume(Request $request): JsonResponse
    {
        $resource = $this->target($request, 'update');
        [$rules, $messages, $attributes] = UpdatePersistentVolume::rules('forms.*.');
        $request->validate([
            'forms' => ['required', 'array', 'min:1'],
            'forms.*.id' => ['required', 'integer'],
            ...$rules,
        ], $messages, $attributes);
        $confirmed = $request->input('confirmedRename');

        foreach ($request->input('forms') as $form) {
            $storage = $this->volume($resource, (int) $form['id']);
            $confirmedRename = is_array($confirmed) && (int) ($confirmed['storageId'] ?? 0) === $storage->id
                && is_string($confirmed['from'] ?? null) && is_string($confirmed['to'] ?? null)
                ? ['storageId' => $storage->id, 'from' => $confirmed['from'], 'to' => $confirmed['to']]
                : null;

            $result = UpdatePersistentVolume::run($resource, $storage, (string) $form['name'], (string) $form['mountPath'], null, $confirmedRename);
            if ($result['status'] === UpdatePersistentVolume::READ_ONLY) {
                return SectionResponse::error('This volume is read-only.');
            }
            if ($result['status'] === UpdatePersistentVolume::CONFIRM_RENAME) {
                return response()->json(['pendingRename' => $result['rename']]);
            }
        }

        return SectionResponse::success('Storage updated successfully');
    }

    /**
     * All::instantSave(): saves only the PR suffix of one storage, so unsaved name or mount path edits stay unsaved.
     */
    public function savePreviewSuffix(Request $request): JsonResponse
    {
        $resource = $this->target($request, 'update');
        $request->validate(['id' => ['required', 'integer'], 'isPreviewSuffixEnabled' => ['required', 'boolean']]);
        UpdatePersistentVolume::savePreviewSuffix($resource, $this->volume($resource, $request->integer('id')), $request->boolean('isPreviewSuffixEnabled'));

        return SectionResponse::success('Storage updated successfully');
    }

    /**
     * All::delete(), with the password confirmation (ModalConfirmation, lib/confirmation.ts).
     */
    public function deleteVolume(Request $request): JsonResponse
    {
        $resource = $this->target($request, 'delete');
        $request->validate(['id' => ['required', 'integer'], 'selectedActions' => ['array'], 'selectedActions.*' => ['string']]);
        ensurePasswordConfirmation($request->input('password'));
        $storage = $this->volume($resource, $request->integer('id'));

        if ($error = DeletePersistentVolume::run($resource, $storage, in_array('deleteDockerVolume', $request->input('selectedActions', []), true))) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($error)]]);
        }

        return response()->json([]);
    }

    /**
     * FileStorage::submit().
     */
    public function saveFile(Request $request): JsonResponse
    {
        [$resource, $fileStorage] = $this->fileStorage($request);
        $this->validateFileFields($request);
        if (! $fileStorage->is_detached_from_compose && ! $fileStorage->is_host_file && ! $fileStorage->is_too_large
            && $this->changedElsewhere($request, $fileStorage)) {
            return SectionResponse::error(FileStorageMount::CHANGED_ELSEWHERE_MESSAGE);
        }

        try {
            if ($error = FileStorageMount::make()->save($resource, $fileStorage, $request->input('content'), $request->boolean('isBasedOnGit'), $request->boolean('isPreviewSuffixEnabled'))) {
                return SectionResponse::error($error);
            }
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success('File updated.');
    }

    /**
     * FileStorage::instantSave() (the preview suffix and the Git checkbox).
     */
    public function fileSettings(Request $request): JsonResponse
    {
        [$resource, $fileStorage] = $this->fileStorage($request);
        $this->validateFileFields($request);
        if (! $fileStorage->is_host_file && ! $fileStorage->is_too_large && $this->changedElsewhere($request, $fileStorage)) {
            return SectionResponse::error(FileStorageMount::CHANGED_ELSEWHERE_MESSAGE);
        }
        // The content of the form, like syncData(true). A user without update never reaches this, so it is always sent.
        if ($error = FileStorageMount::make()->saveSettings($resource, $fileStorage, $request->input('content'), $request->boolean('isBasedOnGit'), $request->boolean('isPreviewSuffixEnabled'))) {
            return SectionResponse::error($error);
        }

        return SectionResponse::success('File updated.');
    }

    /**
     * FileStorage::convertToDirectory() / convertToFile().
     */
    public function convertFile(Request $request): JsonResponse
    {
        [$resource, $fileStorage] = $this->fileStorage($request);
        $request->validate(['toDirectory' => ['required', 'boolean']]);

        try {
            FileStorageMount::make()->convert($resource, $fileStorage, $request->boolean('toDirectory'));
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json([]);
    }

    /**
     * FileStorage::loadStorageOnServer().
     */
    public function loadFile(Request $request): JsonResponse
    {
        [, $fileStorage] = $this->fileStorage($request);

        try {
            FileStorageMount::make()->loadFromServer($fileStorage);
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success('File storage loaded from server.');
    }

    /**
     * FileStorage::delete(), with the password confirmation.
     */
    public function deleteFile(Request $request): JsonResponse
    {
        [$resource, $fileStorage] = $this->fileStorage($request, 'delete');
        $request->validate(['selectedActions' => ['array'], 'selectedActions.*' => ['string']]);
        ensurePasswordConfirmation($request->input('password'));

        $error = fn (string $message) => response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($message)]]);
        if ($fileStorage->scheduledBackups()->exists()) {
            return $error('Delete this directory backup schedule and its archives before deleting the directory.');
        }

        try {
            $message = FileStorageMount::make()->remove($resource, $fileStorage, $request->input('selectedActions', []));
        } catch (\Throwable $e) {
            return $error($e->getMessage());
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => $message]]);
    }

    /**
     * FileStorage::useVariablePath().
     */
    public function useVariablePath(Request $request): JsonResponse
    {
        [$resource, $fileStorage] = $this->fileStorage($request);

        if ($error = FileStorageMount::make()->useVariablePath($resource, $fileStorage)) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($error)]]);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'The storage uses the new path from the next deployment.']]);
    }

    /**
     * The storage block of the request (`target`) in the resource of the route, authorized with $ability.
     */
    private function target(Request $request, string $ability): Model
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $target = (string) $request->input('target', 'self');

        if ($resource instanceof Service) {
            [$kind, $id] = array_pad(explode(':', $target, 2), 2, '');
            abort_unless(ctype_digit($id), 404);
            $resource = match ($kind) {
                'application' => $resource->applications()->findOrFail((int) $id),
                'database' => $resource->databases()->findOrFail((int) $id),
                default => abort(404),
            };
        } else {
            abort_unless($target === 'self', 404);
        }

        $this->authorize($ability, $resource);

        return $resource;
    }

    private function volume(Model $resource, int $id): LocalPersistentVolume
    {
        $storage = LocalPersistentVolume::query()
            ->whereKey($id)
            ->where('resource_id', $resource->id)
            ->where('resource_type', $resource->getMorphClass())
            ->firstOrFail();
        $storage->setRelation('resource', $resource);

        return $storage;
    }

    /**
     * The file or directory mount `id` of the target, and the target authorized with $ability.
     *
     * @return array{0: Model, 1: LocalFileVolume}
     */
    private function fileStorage(Request $request, string $ability = 'update'): array
    {
        $resource = $this->target($request, $ability);
        $request->validate(['id' => ['required', 'integer']]);
        $fileStorage = $resource->fileStorages()->whereKey($request->integer('id'))->firstOrFail();

        return [$resource, $fileStorage];
    }

    /**
     * FileStorage::reloadIfChangedElsewhere(): the record changed after the form loaded `loadedVersion`. The answer
     * reloads the section props, so the form shows the saved version.
     */
    private function changedElsewhere(Request $request, LocalFileVolume $fileStorage): bool
    {
        return $request->input('loadedVersion') !== FileStorageMount::savedVersion($fileStorage);
    }

    /**
     * The $rules of FileStorage (content nullable, the flags required booleans, the version that the form loaded).
     */
    private function validateFileFields(Request $request): void
    {
        $request->validate([
            'loadedVersion' => ['required', 'string', 'max:64'],
            'content' => ['nullable', 'string'],
            'isBasedOnGit' => ['required', 'boolean'],
            'isPreviewSuffixEnabled' => ['required', 'boolean'],
        ]);
    }

    /**
     * The validate() inside the try of the Storage methods: handleError() shows the first message as an error toast.
     *
     * @param  array<string, mixed>  $rules
     * @param  array<string, string>  $messages
     */
    private function validationToast(Request $request, array $rules, array $messages = []): ?JsonResponse
    {
        $validator = Validator::make($request->all(), $rules, $messages);
        if ($validator->fails()) {
            return SectionResponse::error(e((new ValidationException($validator))->getMessage()));
        }

        return null;
    }

    /**
     * handleError() of the add methods: the message of a failure as an error toast.
     *
     * @param  callable(): JsonResponse  $action
     */
    private function attempt(callable $action): JsonResponse
    {
        try {
            return $action();
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
    }

    /**
     * The answer of an add method: the toast, and the tab that Livewire opens (activeTab).
     */
    private function added(string $message, string $tab): JsonResponse
    {
        return SectionResponse::toasts([['success', 'Success', $message]], ['tab' => $tab]);
    }
}
