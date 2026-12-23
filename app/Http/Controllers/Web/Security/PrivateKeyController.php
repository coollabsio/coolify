<?php

namespace App\Http\Controllers\Web\Security;

use App\Actions\PrivateKey\CreatePrivateKey;
use App\Actions\PrivateKey\GeneratePrivateKey;
use App\Actions\PrivateKey\ListPrivateKeyUsages;
use App\Actions\PrivateKey\RevealPrivateKey;
use App\Actions\PrivateKey\RotatePrivateKey;
use App\Actions\PrivateKey\UpdatePrivateKey;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Security\Concerns\AnswersWithSecurityPage;
use App\Models\PrivateKey;
use App\Support\SecurityLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the private key list (Livewire\Security\PrivateKey\Index) with its "Add manually"
 * form (Livewire\Security\PrivateKey\Create), the editor dialog (Livewire\Security\PrivateKey\Show), and its rotate
 * dialog (Livewire\Security\PrivateKey\Rotate).
 *
 * The list and the editor send the name, description, public key, and fingerprint of a key. The private key itself is
 * sent only as the answer of "Reveal key", after the password confirmation of RevealPrivateKey.
 */
class PrivateKeyController extends Controller
{
    use AnswersWithSecurityPage;

    /**
     * @param  array<string, string>  $errors  the field errors of the form that was sent
     */
    public function index(array $errors = []): Response
    {
        $canCreate = Gate::allows('create', PrivateKey::class);
        $props = [
            'title' => 'Keys & Tokens | Coolify',
            ...SecurityLayout::props(),
            'privateKeys' => PrivateKey::ownedByCurrentTeam(['name', 'uuid', 'is_git_related', 'description', 'team_id', 'private_key'])
                ->withExists(PrivateKey::GITHUB_APP_KEY_RELATIONS)
                ->get()
                ->map(fn (PrivateKey $key): array => [
                    'uuid' => $key->uuid,
                    'name' => $key->name,
                    'description' => $key->description,
                    'canView' => Gate::allows('view', $key),
                    'isWeak' => $isWeak = $key->isWeak(),
                    'isOnlyGithubAppKey' => $isWeak && $key->isOnlyGithubAppKey(),
                    'isInUse' => (bool) $key->isInUse(),
                    'editorUrl' => route('security.private-key.editor', ['key_uuid' => $key->uuid], absolute: false),
                ])
                ->values()
                ->all(),
            'create' => $canCreate ? self::createProps() : null,
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Security/PrivateKeys', $props);
    }

    /**
     * The props of the "Add manually" form (components/security/PrivateKeyCreateForm.svelte), also of the "New
     * private key" dialog of the global search (Web\SearchController::createForm()).
     *
     * @return array{teamId: int|null, url: string, inspectUrl: string, generateUrl: string, cleanupUrl: string}
     */
    public static function createProps(): array
    {
        return [
            // CreatesInMountedTeam: the manual form creates the key only in the team that it was opened for.
            'teamId' => currentTeam()?->id,
            'url' => route('security.private-key.store', absolute: false),
            'inspectUrl' => route('security.private-key.inspect', absolute: false),
            'generateUrl' => route('security.private-key.generate', absolute: false),
            'cleanupUrl' => route('security.private-key.cleanup', absolute: false),
        ];
    }

    /**
     * Livewire Index::generatePrivateKey().
     */
    public function generate(Request $request): Response
    {
        $this->keepPageUrl($request, 'security.private-key.index');
        try {
            $this->authorize('create', PrivateKey::class);
            if (GeneratePrivateKey::run($request->input('type'), currentTeam()->id) === null) {
                $this->flashToast('error', 'Invalid private key type.');

                return $this->index();
            }
        } catch (\Throwable $e) {
            $this->flashToast('error', e($this->errorMessage($e)));

            return $this->index();
        }

        $this->flashToast('success', 'Private key generated successfully.');

        return $this->index();
    }

    /**
     * Livewire Index::cleanupUnusedKeys() (components/ui/ModalConfirmation.svelte contract).
     */
    public function cleanup(): JsonResponse
    {
        $this->authorize('create', PrivateKey::class);
        PrivateKey::cleanupUnusedKeys();

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Unused keys have been cleaned up.']]);
    }

    /**
     * Livewire Create::updated('value'): the public key of the pasted private key, or its error.
     *
     * @return JsonResponse {publicKey: string, error: string|null}
     */
    public function inspect(Request $request): JsonResponse
    {
        $this->authorize('create', PrivateKey::class);

        return response()->json(CreatePrivateKey::inspect($request->input('value')));
    }

    /**
     * Livewire Create::createPrivateKey() in modal mode: validation errors show below their fields, other errors as a
     * toast, and a created key closes the dialog (`privateKeyCreated` flash).
     *
     * The dialog of the global search (Livewire Create outside modal mode) sends JSON and gets JSON: `{errors}`,
     * `{toast}`, or `{redirect}` to the private key list.
     */
    public function store(Request $request): Response|JsonResponse
    {
        $this->keepPageUrl($request, 'security.private-key.index');
        $input = [
            'name' => $request->input('name'),
            'description' => $request->input('description'),
            'value' => $request->input('value'),
        ];
        $validator = Validator::make($input, CreatePrivateKey::rules(), CreatePrivateKey::messages());
        if ($validator->fails()) {
            $errors = $this->firstErrors($validator->errors()->messages());

            return $request->wantsJson() ? response()->json(['errors' => $errors], 422) : $this->index($errors);
        }

        try {
            $this->authorize('create', PrivateKey::class);
            $teamId = currentTeam()?->id;
            if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
                throw new \RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
            }
            CreatePrivateKey::run($input, $teamId);
        } catch (\Throwable $e) {
            if ($request->wantsJson()) {
                return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($this->errorMessage($e))]], 400);
            }
            $this->flashToast('error', e($this->errorMessage($e)));

            return $this->index();
        }

        if ($request->wantsJson()) {
            return response()->json(['redirect' => route('security.private-key.index', absolute: false)]);
        }

        Inertia::flash('privateKeyCreated', true);
        $this->flashToast('success', 'Private key created successfully.');

        return $this->index();
    }

    /**
     * The data of the editor dialog (Livewire Show::mount() and render(), with Rotate::render()). The dialog fetches it
     * when it opens, again for each search of the "Used by" list, and every 3 seconds while a rotation runs
     * (wire:poll.3s of the rotate dialog).
     */
    public function editor(Request $request, string $key_uuid): JsonResponse
    {
        $privateKey = $this->privateKey($key_uuid);
        $search = $request->query('search');
        $usages = ListPrivateKeyUsages::run($privateKey, is_string($search) ? $search : '');
        $keyInfo = $privateKey->keyInfo();
        $canUpdate = Gate::allows('update', $privateKey);

        return response()->json([
            'uuid' => $privateKey->uuid,
            'name' => $privateKey->name,
            'description' => $privateKey->description,
            'publicKey' => $privateKey->getPublicKey(),
            'fingerprint' => $privateKey->fingerprint,
            'isGitRelated' => (bool) $privateKey->is_git_related,
            'isInUse' => (bool) $privateKey->isInUse(),
            'weak' => $privateKey->isWeak($keyInfo) ? [
                'type' => strtoupper((string) $keyInfo['type']),
                'bits' => $keyInfo['bits'],
                'minStrongRsaBits' => PrivateKey::MIN_STRONG_RSA_BITS,
                'isOnlyGithubAppKey' => $privateKey->isOnlyGithubAppKey(),
            ] : null,
            'usages' => [
                'counts' => (object) $usages['counts'],
                'matches' => $usages['matches'],
                'rows' => $usages['rows']->all(),
            ],
            'canUpdate' => $canUpdate,
            'canDelete' => Gate::allows('delete', $privateKey),
            'skipPassword' => shouldSkipPasswordConfirmation(),
            'rotation' => $canUpdate ? self::rotation($privateKey) : null,
            'urls' => [
                'update' => route('security.private-key.update', ['key_uuid' => $privateKey->uuid], absolute: false),
                'delete' => route('security.private-key.destroy', ['key_uuid' => $privateKey->uuid], absolute: false),
                'reveal' => route('security.private-key.reveal', ['key_uuid' => $privateKey->uuid], absolute: false),
                'rotate' => route('security.private-key.rotate', ['key_uuid' => $privateKey->uuid], absolute: false),
            ],
        ]);
    }

    /**
     * Livewire Show::changePrivateKey(): field errors show below their fields; a saved key closes the dialog and
     * reloads the list (`privateKeyUpdated` flash).
     */
    public function update(Request $request, string $key_uuid): Response
    {
        $privateKey = $this->privateKey($key_uuid);
        $this->keepPageUrl($request, 'security.private-key.index');
        try {
            $this->authorize('update', $privateKey);
            $input = [
                'name' => $request->input('name'),
                'description' => $request->input('description'),
                'newPrivateKey' => $request->input('newPrivateKey'),
                'isGitRelated' => $request->input('isGitRelated'),
            ];
            $validator = Validator::make($input, UpdatePrivateKey::rules(), UpdatePrivateKey::messages(), UpdatePrivateKey::ATTRIBUTES);
            if ($validator->fails()) {
                return $this->index($this->firstErrors($validator->errors()->messages()));
            }

            UpdatePrivateKey::run($privateKey, (string) $input['name'], $input['description'], $input['newPrivateKey'], filter_var($input['isGitRelated'], FILTER_VALIDATE_BOOLEAN));
        } catch (\Throwable $e) {
            $this->flashToast('error', e($this->errorMessage($e)));

            return $this->index();
        }

        Inertia::flash('privateKeyUpdated', true);
        $this->flashToast('success', 'Private key updated.');

        return $this->index();
    }

    /**
     * Livewire Show::delete() (components/ui/ModalConfirmation.svelte contract): a key in use is an error toast, a
     * deleted key closes the dialog and reloads the list.
     */
    public function destroy(string $key_uuid): JsonResponse
    {
        $privateKey = $this->privateKey($key_uuid);
        $this->authorize('delete', $privateKey);

        if ($privateKey->isInUse()) {
            return response()->json(['deleted' => false, 'toast' => ['type' => 'error', 'title' => 'Error', 'description' => 'This private key is currently used by a server, application, or Git app and cannot be deleted.']]);
        }

        $privateKey->delete();

        return response()->json(['deleted' => true]);
    }

    /**
     * Livewire Show::revealPrivateKey(): the stored key as the answer of this request only, or an error toast.
     *
     * @return JsonResponse {key: string|null, toast?: array}
     */
    public function reveal(Request $request, string $key_uuid): JsonResponse
    {
        $privateKey = $this->privateKey($key_uuid);
        $this->authorize('update', $privateKey);

        $passwordError = null;
        ['key' => $key, 'error' => $error] = RevealPrivateKey::run(
            $privateKey,
            $request->input('password'),
            function (mixed $password) use (&$passwordError): bool {
                if (shouldSkipPasswordConfirmation() || checkCurrentUserPassword($password)) {
                    return true;
                }
                $passwordError = currentUserPasswordThrottleMessage() ?? 'The provided password is incorrect.';

                return false;
            },
        );

        return response()->json($error === null
            ? ['key' => $key]
            : ['key' => null, 'passwordError' => $passwordError, 'toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($error)]])
            ->header('Cache-Control', 'no-store');
    }

    /**
     * Livewire Rotate::rotate(): starts the rotation; the dialog then polls the editor data.
     */
    public function rotate(Request $request, string $key_uuid): JsonResponse
    {
        $privateKey = $this->privateKey($key_uuid);
        Validator::make($request->only('keyType'), ['keyType' => 'required|in:'.implode(',', PrivateKey::GENERATABLE_TYPES)])->validate();
        $this->authorize('update', $privateKey);

        $error = RotatePrivateKey::run($privateKey, $request->input('keyType'), auth()->id());

        return response()->json(['toast' => $error === null
            ? ['type' => 'success', 'title' => 'Success', 'description' => 'Key rotation started.']
            : ['type' => 'error', 'title' => 'Error', 'description' => e($error)]]);
    }

    /**
     * Livewire Show::mount(): 404 for a key of another team, 403 without `view`.
     */
    private function privateKey(string $uuid): PrivateKey
    {
        $privateKey = PrivateKey::ownedByCurrentTeam(['name', 'description', 'private_key', 'is_git_related', 'team_id', 'fingerprint', 'uuid'])
            ->whereUuid($uuid)
            ->first();
        abort_if($privateKey === null, 404);
        abort_unless(Gate::allows('view', $privateKey), 403, 'You do not have permission to view this private key.');

        return $privateKey;
    }

    /**
     * The rotate dialog (livewire/security/private-key/rotate.blade.php). Also used by the "Post quantum readiness"
     * section of the server security page (Web\Server\ServerSecurityController).
     *
     * @return array<string, mixed>
     */
    public static function rotation(PrivateKey $privateKey): array
    {
        $status = RotatePrivateKey::status($privateKey);

        return [
            'rows' => $status['rows']->map(fn (array $row, string $uuid): array => [
                'uuid' => $uuid,
                'name' => (string) data_get($row, 'name'),
                'status' => data_get($row, 'status'),
                'message' => data_get($row, 'message'),
                'reachable' => (bool) data_get($row, 'reachable'),
                'transferred' => (bool) data_get($row, 'transferred'),
            ])->values()->all(),
            'hasServers' => $status['hasServers'],
            'usedByOthers' => $status['usedByOthers'],
            'hasState' => (bool) $status['state'],
            'failed' => data_get($status['state'], 'status') === 'failed',
            'error' => data_get($status['state'], 'error'),
            'newKeyName' => $status['newKey']?->name,
            'isRunning' => $status['isRunning'],
        ];
    }
}
