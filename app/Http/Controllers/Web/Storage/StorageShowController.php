<?php

namespace App\Http\Controllers\Web\Storage;

use App\Actions\Storage\ReplaceBackupS3Storage;
use App\Actions\Storage\ResetS3StorageHostKey;
use App\Actions\Storage\TestS3StorageConnection;
use App\Actions\Storage\UpdateS3Storage;
use App\Enums\BackupStorageType;
use App\Http\Controllers\Controller;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\ServiceDatabase;
use App\Models\StandalonePostgresql;
use App\Support\DomainUrlParts;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the storage pages (Livewire\Storage\Show): "General" (Livewire\Storage\Form),
 * "Resources" (Livewire\Storage\Resources), and "Danger Zone".
 *
 * The saved secret key or password never goes to the browser, and the access key or username only to users who may
 * update the storage, like the Livewire form.
 */
class StorageShowController extends Controller
{
    private const SECTIONS = ['storage.show' => 'general', 'storage.resources' => 'resources', 'storage.danger' => 'danger'];

    /**
     * Same lookup and authorization as Livewire\Storage\Show::mount(): 404 for a storage of another team, and a
     * redirect to the list for a user who may not view it.
     */
    public function show(Request $request, string $storage_uuid): Response|RedirectResponse
    {
        $storage = $this->storage($storage_uuid);
        try {
            $this->authorize('view', $storage);
        } catch (AuthorizationException) {
            return redirect()->route('storage.index');
        }
        $user = $request->user();
        $routeName = (string) $request->route()?->getName();
        $section = self::SECTIONS[$routeName] ?? 'general';
        $canUpdate = $user?->can('update', $storage) ?? false;
        $parameters = ['storage_uuid' => $storage->uuid];

        $menuItems = [
            ['label' => 'General', 'route' => 'storage.show', 'icon' => 'settings'],
            ['label' => 'Resources', 'route' => 'storage.resources', 'icon' => 'grid'],
            ['label' => 'Danger Zone', 'route' => 'storage.danger', 'icon' => 'danger'],
        ];

        $props = [
            'title' => Str::limit((string) $storage->name, 20).' | Storage | Coolify',
            'section' => $section,
            'layout' => [
                'name' => $storage->name,
                'subtitle' => filled($storage->description) ? $storage->description : 'S3-compatible backup destination',
                'menu' => collect($menuItems)->map(fn (array $item): array => [
                    'label' => $item['label'],
                    'href' => route($item['route'], $parameters),
                    'icon' => $item['icon'],
                    'active' => $item['route'] === $routeName,
                ])->all(),
                'searchItems' => settingsSearchItems(['S3 storage' => $menuItems], $parameters),
            ],
            // registerMainNavContext(0, ...) of components/main-nav-menu.blade.php.
            'navContext' => [['depth' => 0, 'label' => 'Storage', 'backTitle' => 'Back to Integrations', 'name' => $storage->name]],
            'storage' => [
                'uuid' => $storage->uuid,
                'name' => $storage->name,
                'type' => $storage->type->value,
                'typeLabel' => $storage->type->label(),
                'isS3' => $storage->isS3(),
                'defaultPort' => $storage->type->defaultPort(),
            ],
            'can' => [
                'update' => $canUpdate,
                'delete' => $user?->can('delete', $storage) ?? false,
                'validateConnection' => $user?->can('validateConnection', $storage) ?? false,
            ],
            'urls' => [
                'update' => route('storage.update', $parameters, absolute: false),
                'testConnection' => route('storage.test-connection', $parameters, absolute: false),
                'resetHostKey' => route('storage.reset-host-key', $parameters, absolute: false),
                'moveBackup' => route('storage.backups.move', $parameters, absolute: false),
                'removeBackup' => route('storage.backups.remove', $parameters, absolute: false),
                'delete' => route('storage.destroy', $parameters, absolute: false),
            ],
        ];

        if ($section === 'general') {
            $props['form'] = $this->formState($storage, $canUpdate);
            $props['hostKey'] = $this->hostKeyState($storage);
            $props['virtualHostedStyleHostSuffixes'] = S3Storage::VIRTUAL_HOSTED_STYLE_HOST_SUFFIXES;
            $props['privateKeys'] = $canUpdate && $storage->type === BackupStorageType::Sftp ? $this->privateKeyOptions($storage->team_id) : [];
        } elseif ($section === 'resources') {
            $props['resources'] = $this->resources($storage);
        } else {
            $props['backupCount'] = collect([ScheduledDatabaseBackup::class, ScheduledVolumeBackup::class])
                ->sum(fn (string $backupModel): int => $backupModel::query()->usingS3Storage($storage->id)->count());
        }

        return Inertia::render('Storage/Show', $props);
    }

    /**
     * Livewire\Storage\Form::submit(). Like Livewire (handleError), every failure is an error toast, and the form
     * goes back to the saved values.
     */
    public function update(Request $request, string $storage_uuid): JsonResponse
    {
        $storage = $this->storage($storage_uuid);

        try {
            $this->authorize('update', $storage);
            $values = $this->submittedValues($request, $storage);
            $usesKey = $this->string($request, 'sftpAuth') === 'key';
            Validator::make(
                [...$values, 'sftpAuth' => $this->string($request, 'sftpAuth'), 'privateKeyId' => $this->payload($request)['privateKeyId'] ?? null],
                UpdateS3Storage::rules($storage, $this->hasSavedSecret($request, $storage), $usesKey),
                UpdateS3Storage::messages($storage),
                UpdateS3Storage::attributes($storage),
            )->validate();
            UpdateS3Storage::run($storage, $values);
        } catch (\Throwable $e) {
            $storage->refresh();

            return response()->json([
                'ok' => false,
                'form' => $this->formState($storage, $request->user()?->can('update', $storage) ?? false),
                'hostKey' => $this->hostKeyState($storage),
                'toasts' => [['error', null, e($e->getMessage())]],
            ]);
        }

        return response()->json([
            'ok' => true,
            'name' => $storage->name,
            'isUsable' => true,
            'hasSavedSecret' => filled($storage->secret),
            'usePathStyleEndpoint' => $storage->usesPathStyleEndpoint(),
            'hostKey' => $this->hostKeyState($storage),
            'toasts' => [['success', null, 'Storage settings updated and connection verified.']],
        ]);
    }

    /**
     * Livewire\Storage\Form::testConnection(): tests the values of the form without saving them.
     */
    public function testConnection(Request $request, string $storage_uuid): JsonResponse
    {
        $storage = $this->storage($storage_uuid);
        $isUsable = $storage->is_usable;

        try {
            $this->authorize('validateConnection', $storage);
            $result = TestS3StorageConnection::run($storage, $this->submittedValues($request, $storage));
        } catch (\Throwable $e) {
            return response()->json(['isUsable' => $isUsable, 'usePathStyleEndpoint' => null, 'toasts' => [['error', 'Failed to test connection.', e($e->getMessage())]]]);
        }

        return response()->json([
            'isUsable' => $result['isUsable'],
            'usePathStyleEndpoint' => $result['usePathStyleEndpoint'],
            'hostKey' => $this->hostKeyState($storage),
            'toasts' => [$result['ok']
                ? ['success', 'Connection is working.', e($result['description'])]
                : ['error', 'Failed to test connection.', e($result['description'])]],
        ]);
    }

    /**
     * Livewire\Storage\Form::resetHostKey().
     */
    public function resetHostKey(string $storage_uuid): JsonResponse
    {
        $storage = $this->storage($storage_uuid);
        $this->authorize('update', $storage);

        ResetS3StorageHostKey::run($storage);

        return response()->json([
            'isUsable' => false,
            'hostKey' => $this->hostKeyState($storage),
            'toasts' => [['success', 'Host key removed.', 'Validate the connection to save the current host key of the server.']],
        ]);
    }

    /**
     * Livewire\Storage\Show::delete(), in the contract of components/ui/ModalConfirmation.svelte (no password).
     */
    public function destroy(string $storage_uuid): JsonResponse
    {
        $storage = $this->storage($storage_uuid);

        try {
            $this->authorize('delete', $storage);
            $storage->delete();
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json(['redirect' => route('storage.index', absolute: false)]);
    }

    /**
     * Livewire\Storage\Resources::moveBackup() and moveVolumeBackup().
     */
    public function moveBackup(Request $request, string $storage_uuid): JsonResponse
    {
        $storage = $this->storage($storage_uuid);
        $this->authorize('update', $storage);
        $validated = $request->validate([
            'kind' => ['required', 'in:database,volume'],
            'backupId' => ['required', 'integer'],
            'newStorageId' => ['nullable', 'integer'],
        ]);

        $backup = $this->backup($storage, $validated['kind'], (int) $validated['backupId']);
        $newStorageId = $validated['newStorageId'] ?? null;
        if (! $newStorageId || (int) $newStorageId === $storage->id) {
            return response()->json(['toasts' => [['error', 'No change.', 'The backup is already using this storage.']]]);
        }

        $newStorage = S3Storage::query()
            ->where('id', $newStorageId)
            ->where('team_id', $storage->team_id)
            ->first();
        if (! $newStorage) {
            return response()->json(['toasts' => [['error', null, 'Storage not found.']]]);
        }
        $this->authorize('update', $newStorage);

        ReplaceBackupS3Storage::run($storage, $backup, $newStorage);

        return response()->json(['toasts' => [['success', 'Backup moved.', 'Moved to '.e($newStorage->name).'.']]]);
    }

    /**
     * Livewire\Storage\Resources::disableS3() and disableVolumeS3(), in the contract of
     * components/ui/ModalConfirmation.svelte (no password).
     */
    public function removeBackup(Request $request, string $storage_uuid): JsonResponse
    {
        $storage = $this->storage($storage_uuid);
        $this->authorize('update', $storage);
        $validated = $request->validate([
            'kind' => ['required', 'in:database,volume'],
            'backupId' => ['required', 'integer'],
        ]);

        $backup = $this->backup($storage, $validated['kind'], (int) $validated['backupId']);
        ReplaceBackupS3Storage::run($storage, $backup, null);

        return response()->json(['toast' => [
            'type' => 'success',
            'title' => 'Storage removed.',
            'description' => $backup->save_s3
                ? 'This storage was removed from the schedule destinations.'
                : 'S3 backup has been disabled for this schedule.',
        ]]);
    }

    private function storage(string $uuid): S3Storage
    {
        $storage = S3Storage::ownedByCurrentTeam()->whereUuid($uuid)->first();
        abort_unless($storage, 404);

        return $storage;
    }

    private function backup(S3Storage $storage, string $kind, int $backupId): ScheduledDatabaseBackup|ScheduledVolumeBackup
    {
        $query = $kind === 'database' ? ScheduledDatabaseBackup::query() : ScheduledVolumeBackup::query();

        return ReplaceBackupS3Storage::backupsUsingStorage($storage, $query)->whereKey($backupId)->firstOrFail();
    }

    /**
     * The form values of the request for UpdateS3Storage and TestS3StorageConnection, like the Livewire properties:
     * the endpoint from the parts of the storage type (endpointParts is null while the user did not change it).
     *
     * @return array{name: string|null, description: string|null, endpoint: string, bucket: string|null, region: string, usePathStyleEndpoint: bool, skipTlsVerification: bool, key: string, secret: string, privateKeyId: int|null, isUsable: bool|null}
     */
    private function submittedValues(Request $request, S3Storage $storage): array
    {
        $payload = $this->payload($request);
        $endpointParts = $payload['endpointParts'] ?? null;
        $privateKeyId = $payload['privateKeyId'] ?? null;

        return [
            'name' => $this->nullableString($request, 'name'),
            'description' => $this->nullableString($request, 'description'),
            'endpoint' => UpdateS3Storage::composeEndpoint(
                $storage,
                (string) $storage->endpoint,
                is_array($endpointParts) ? $this->parts($endpointParts, ['scheme', 'host', 'port', 'path']) : null,
                $this->parts((array) ($payload['serverParts'] ?? []), ['host', 'port', 'path']),
            ),
            'bucket' => $this->nullableString($request, 'bucket'),
            'region' => $this->string($request, 'region'),
            'usePathStyleEndpoint' => filter_var($payload['usePathStyleEndpoint'] ?? false, FILTER_VALIDATE_BOOLEAN),
            'skipTlsVerification' => filter_var($payload['skipTlsVerification'] ?? false, FILTER_VALIDATE_BOOLEAN),
            'key' => $this->string($request, 'key'),
            'secret' => $this->string($request, 'secret'),
            'privateKeyId' => $this->string($request, 'sftpAuth') === 'key' && is_numeric($privateKeyId) ? (int) $privateKeyId : null,
            'isUsable' => $storage->is_usable,
        ];
    }

    /**
     * Livewire\Storage\Form::$hasSavedSecret: a saved secret makes the secret field optional.
     */
    private function hasSavedSecret(Request $request, S3Storage $storage): bool
    {
        return ($request->user()?->can('update', $storage) ?? false) && filled($storage->secret);
    }

    /**
     * Livewire\Storage\Form::syncData(): the form from the saved storage.
     *
     * @return array<string, mixed>
     */
    private function formState(S3Storage $storage, bool $canSeeCredentials): array
    {
        $usePathStyleEndpoint = $storage->usesPathStyleEndpoint();

        return [
            'name' => $storage->name,
            'description' => $storage->description,
            'endpoint' => $storage->endpoint,
            'endpointParts' => DomainUrlParts::split($storage->endpoint),
            'serverParts' => S3Storage::splitServerEndpoint($storage->endpoint),
            'bucket' => $storage->bucket,
            'region' => $storage->region,
            'usePathStyleEndpoint' => $usePathStyleEndpoint,
            // A saved style that detection would not pick is a user choice, so keep it when the endpoint changes.
            'usePathStyleEndpointChanged' => $usePathStyleEndpoint !== S3Storage::detectPathStyleEndpoint($storage->endpoint),
            'skipTlsVerification' => (bool) $storage->skip_tls_verification,
            'key' => $canSeeCredentials ? $storage->key : '',
            'secret' => '',
            'hasSavedSecret' => $canSeeCredentials && filled($storage->secret),
            'privateKeyId' => $storage->private_key_id,
            'sftpAuth' => $storage->private_key_id ? 'key' : 'password',
            'isUsable' => $storage->is_usable,
        ];
    }

    /**
     * @return array{fingerprint: string|null, saved: bool}
     */
    private function hostKeyState(S3Storage $storage): array
    {
        return ['fingerprint' => $storage->sftpHostKeyFingerprint(), 'saved' => (bool) $storage->sftp_host_key];
    }

    /**
     * SelectsSftpLogin::privateKeyOptions() with the public key of each key (selectedPublicKey()).
     *
     * @return array<int, array{value: int, label: string, publicKey: string|null}>
     */
    private function privateKeyOptions(int $teamId): array
    {
        return PrivateKey::query()
            ->where('team_id', $teamId)
            ->where('is_git_related', false)
            ->orderBy('name')
            ->get()
            ->map(fn (PrivateKey $key): array => ['value' => $key->id, 'label' => $key->name, 'publicKey' => $key->getPublicKey()])
            ->all();
    }

    /**
     * Livewire\Storage\Resources::render() and livewire/storage/resources.blade.php: the schedules that write to this storage.
     *
     * @return array{rows: list<array<string, mixed>>, storageOptions: list<array{value: int, label: string, disabled: bool}>, storageId: int}
     */
    private function resources(S3Storage $storage): array
    {
        $rows = [];
        $databaseBackups = ReplaceBackupS3Storage::backupsUsingStorage($storage, ScheduledDatabaseBackup::query())
            ->where('save_s3', true)
            ->with('database')
            ->get()
            ->groupBy(fn ($backup) => $backup->database_type.'-'.$backup->database_id);

        foreach ($databaseBackups as $backups) {
            $database = $backups->first()->database;
            $databaseName = $database?->name ?? 'Deleted database';
            $resourceLink = null;
            $backupParams = null;
            if ($database instanceof ServiceDatabase && $database->isOfApplication()) {
                $application = $database->application;
                $environment = $application?->environment;
                $project = $environment?->project;
                if ($project && $environment) {
                    $resourceLink = route('project.application.backup.index', [
                        'project_uuid' => $project->uuid,
                        'environment_uuid' => $environment->uuid,
                        'application_uuid' => $application->uuid,
                    ]);
                }
            } elseif ($database instanceof ServiceDatabase) {
                $service = $database->service;
                $environment = $service?->environment;
                $project = $environment?->project;
                if ($service && $project && $environment) {
                    $resourceLink = route('project.service.configuration', [
                        'project_uuid' => $project->uuid,
                        'environment_uuid' => $environment->uuid,
                        'service_uuid' => $service->uuid,
                    ]);
                }
            } elseif ($database instanceof StandalonePostgresql && $database->id === 0) {
                $resourceLink = route('settings.backup');
            } elseif ($database) {
                $environment = $database->environment;
                $project = $environment?->project;
                if ($project && $environment) {
                    $backupParams = [
                        'project_uuid' => $project->uuid,
                        'environment_uuid' => $environment->uuid,
                        'database_uuid' => $database->uuid,
                    ];
                    $resourceLink = route('project.database.backup.index', $backupParams);
                }
            }
            foreach ($backups as $backup) {
                $rows[] = [
                    'kind' => 'database',
                    'id' => $backup->id,
                    'name' => $databaseName,
                    'subtitle' => null,
                    'link' => $resourceLink,
                    'frequency' => $backup->frequency,
                    'frequencyLink' => $backupParams ? route('project.database.backup.index', [...$backupParams, 'schedule' => $backup->uuid]) : null,
                    'enabled' => (bool) $backup->enabled,
                    'search' => [strtolower($databaseName), strtolower((string) $backup->frequency)],
                ];
            }
        }

        $volumeBackups = ReplaceBackupS3Storage::backupsUsingStorage($storage, ScheduledVolumeBackup::query())
            ->where('save_s3', true)
            ->with('backupable.resource')
            ->get();
        foreach ($volumeBackups as $backup) {
            $targetName = $backup->targetName();
            $targetType = $backup->targetType();
            $resource = $backup->targetResource();
            $resourceName = $resource?->human_name ?? $resource?->name;
            $rows[] = [
                'kind' => 'volume',
                'id' => $backup->id,
                'name' => $targetName,
                'subtitle' => $targetType.($resourceName ? ' · '.$resourceName : ''),
                'link' => null,
                'frequency' => $backup->frequency,
                'frequencyLink' => null,
                'enabled' => (bool) $backup->enabled,
                'search' => [strtolower($targetName), strtolower($targetType), strtolower((string) ($resourceName ?? '')), strtolower((string) $backup->frequency)],
            ];
        }

        return [
            'rows' => $rows,
            'storageId' => $storage->id,
            'storageOptions' => S3Storage::query()->where('team_id', $storage->team_id)->orderBy('name')->get(['id', 'name', 'is_usable'])
                ->map(fn (S3Storage $s3): array => [
                    'value' => $s3->id,
                    'label' => $s3->name.($s3->is_usable ? '' : ' (unusable)'),
                    'disabled' => ! $s3->is_usable,
                ])->values()->all(),
        ];
    }

    /**
     * The JSON body as the browser sent it. Like a Livewire update, the form values are not trimmed and an empty
     * text stays '' (TrimStrings and ConvertEmptyStringsToNull skip Livewire requests).
     *
     * @return array<string, mixed>
     */
    private function payload(Request $request): array
    {
        $payload = json_decode($request->getContent(), true);

        return is_array($payload) ? $payload : [];
    }

    private function string(Request $request, string $key): string
    {
        $value = $this->payload($request)[$key] ?? null;

        return is_scalar($value) ? (string) $value : '';
    }

    private function nullableString(Request $request, string $key): ?string
    {
        $value = $this->payload($request)[$key] ?? null;

        return is_scalar($value) ? (string) $value : null;
    }

    /**
     * @param  array<mixed>  $parts
     * @param  list<string>  $keys
     * @return array<string, string>
     */
    private function parts(array $parts, array $keys): array
    {
        return collect($keys)->mapWithKeys(fn (string $key): array => [$key => is_scalar($parts[$key] ?? null) ? (string) $parts[$key] : ''])->all();
    }
}
