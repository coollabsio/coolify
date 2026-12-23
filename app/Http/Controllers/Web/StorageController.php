<?php

namespace App\Http\Controllers\Web;

use App\Actions\Storage\CreateS3Storage;
use App\Enums\BackupStorageType;
use App\Http\Controllers\Controller;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Support\DomainUrlParts;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the storage list (Livewire\Storage\Index) and its "New storage" form
 * (Livewire\Storage\Create).
 */
class StorageController extends Controller
{
    public function index(): Response
    {
        return $this->renderIndex();
    }

    /**
     * @param  bool  $withPrivateKeys  Sends the private keys with the page. A failed submit does, so the SFTP form
     *                                 keeps its key list and public key, as Livewire\Storage\Create keeps them.
     */
    private function renderIndex(bool $withPrivateKeys = false): Response
    {
        $canCreate = Gate::allows('create', S3Storage::class);

        return Inertia::render('Storage/Index', [
            'title' => 'Storages | Coolify',
            'storages' => S3Storage::ownedByCurrentTeam()->get()
                ->map(fn (S3Storage $storage): array => [
                    'uuid' => $storage->uuid,
                    'name' => $storage->name,
                    'description' => $storage->description ?: ($storage->isS3() ? 'S3-compatible storage' : $storage->type->label().' storage'),
                    'isUsable' => (bool) $storage->is_usable,
                    'url' => route('storage.show', $storage->uuid, absolute: false),
                ])
                ->values(),
            'canCreate' => $canCreate,
            'create' => $canCreate ? $this->createProps() : null,
            // Loaded only when the form switches to SFTP: router.reload({ only: ['privateKeys'] }).
            'privateKeys' => $withPrivateKeys
                ? ($canCreate ? $this->privateKeyOptions(currentTeam()->id) : [])
                : Inertia::optional(fn (): array => $canCreate ? $this->privateKeyOptions(currentTeam()->id) : []),
        ]);
    }

    /**
     * The props of the "New storage" form (components/storage/CreateForm.svelte), also of the "New S3 storage"
     * dialog of the global search (Web\SearchController::createForm()).
     *
     * @return array{url: string, teamId: int, types: array<int, array<string, mixed>>, virtualHostedStyleHostSuffixes: array<int, string>}
     */
    public function createProps(): array
    {
        return [
            'url' => route('storage.store'),
            'teamId' => currentTeam()->id,
            'types' => BackupStorageType::options(),
            'virtualHostedStyleHostSuffixes' => S3Storage::VIRTUAL_HOSTED_STYLE_HOST_SUFFIXES,
        ];
    }

    /**
     * Same authorization and team guard as Livewire\Storage\Create::submit(). CreateS3Storage validates, tests,
     * and saves the storage for both forms.
     */
    public function store(Request $request): RedirectResponse|Response|JsonResponse
    {
        $this->authorize('create', S3Storage::class);

        // The form is kept on the team that it was opened for (see CreatesInMountedTeam).
        $teamId = currentTeam()?->id;
        if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
            return $this->failed($request, 'You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
        }

        $input = $request->only(['type', 'name', 'description', 'region', 'key', 'secret', 'bucket', 'sftpAuth', 'privateKeyId', 'usePathStyleEndpoint', 'skipTlsVerification']);
        $input['endpoint'] = DomainUrlParts::compose(...$this->parts($request, 'endpointParts', ['scheme', 'host', 'port', 'path']));
        $input['serverParts'] = $this->parts($request, 'serverParts', ['host', 'port', 'path']);

        try {
            $storage = CreateS3Storage::run($input, $teamId);
        } catch (\Throwable $e) {
            // Like Livewire\Storage\Create, a validation error is only a toast, without field errors. Any other
            // failure of a non-S3 form clears the S3-only fields (bucket, region, skip TLS), as there.
            $resetS3Fields = ! $e instanceof ValidationException
                && (BackupStorageType::tryFrom((string) $request->input('type')) ?? BackupStorageType::S3) !== BackupStorageType::S3;

            return $this->failed($request, CreateS3Storage::errorDescription($e), $resetS3Fields);
        }

        if ($request->wantsJson()) {
            return response()->json(['redirect' => route('storage.show', $storage->uuid, absolute: false)]);
        }

        return redirect()->route('storage.show', $storage->uuid);
    }

    /**
     * Answers the failed submit with the page itself (JSON for the dialog of the global search) instead of a
     * redirect back. A redirect carries the toast through the session to the next request, and another request of the same session that runs at the same
     * time (the deployments poll of the page shell, another tab) saves its older copy of the session over it.
     */
    private function failed(Request $request, string $description, bool $resetS3Fields = false): Response|JsonResponse
    {
        // The dialog of the global search stays open on the page that it was opened on.
        if ($request->wantsJson()) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Failed to create storage.', 'description' => $description], 'resetS3Fields' => $resetS3Fields], 422);
        }

        Inertia::flash('toast', ['type' => 'error', 'title' => 'Failed to create storage.', 'description' => $description]);
        if ($resetS3Fields) {
            Inertia::flash('resetS3Fields', true);
        }
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));

        return $this->renderIndex(withPrivateKeys: true);
    }

    /**
     * The storage list with the query of the page that sent the form (for example ?ui=svelte), so the browser keeps its URL.
     */
    private function pageUrl(Request $request): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route('storage.index', absolute: false).($query ? '?'.$query : '');
    }

    /**
     * @param  list<string>  $keys
     * @return array<string, string>
     */
    private function parts(Request $request, string $field, array $keys): array
    {
        $parts = (array) $request->input($field, []);

        return collect($keys)->mapWithKeys(fn (string $key): array => [$key => is_scalar($parts[$key] ?? null) ? (string) $parts[$key] : ''])->all();
    }

    /**
     * @return array<int, array{value: int, label: string, publicKey: string|null}>
     */
    public function privateKeyOptions(int $teamId): array
    {
        return PrivateKey::query()
            ->where('team_id', $teamId)
            ->where('is_git_related', false)
            ->orderBy('name')
            ->get()
            ->map(fn (PrivateKey $key): array => ['value' => $key->id, 'label' => $key->name, 'publicKey' => $key->getPublicKey()])
            ->all();
    }
}
