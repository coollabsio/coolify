<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\PrivateKey\CreatePrivateKey;
use App\Actions\Server\CheckServerConnection;
use App\Actions\Server\GenerateServerPrivateKey;
use App\Actions\Server\SetServerPrivateKey;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\Exceptions\ThrottleRequestsException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the private key page of a server (Livewire\Server\PrivateKey\Show) and of its
 * "Add Private Key Manually" form (Livewire\Security\PrivateKey\Create).
 *
 * The page shows the name, description, and public key of each SSH key of the team of the server, as the Livewire
 * page does. Private key material is never sent to the browser.
 */
class ServerPrivateKeyController extends Controller
{
    use AnswersWithServerPage;

    /**
     * @param  array<string, string>  $errors  the field errors of the "Add manually" form
     */
    public function show(Request $request, string $server_uuid, array $errors = []): Response
    {
        $server = $this->server($server_uuid);
        $activeUuid = data_get($server, 'privateKey.uuid');
        $canCreate = Gate::allows('createAnyResource');

        $props = [
            'title' => Str::limit($server->name, 10).' > Private Key | Coolify',
            ...ServerLayout::props($server, $request),
            'canUpdate' => Gate::allows('update', $server),
            'isTransferredAway' => $server->isTransferredAway(),
            'privateKeys' => PrivateKey::where('team_id', $server->team_id)->get()
                ->where('is_git_related', false)
                ->sortBy(fn (PrivateKey $privateKey) => $privateKey->id !== $server->private_key_id)
                ->map(fn (PrivateKey $privateKey): array => [
                    'id' => $privateKey->id,
                    'name' => $privateKey->name,
                    'description' => $privateKey->description,
                    'publicKey' => $privateKey->public_key,
                    'isActive' => $activeUuid === $privateKey->uuid,
                ])
                ->values()
                ->all(),
            // @can('createAnyResource'): the "Add" menu (generate, or add manually).
            'create' => $canCreate ? [
                // CreatesInMountedTeam: the manual form creates the key only in the team that it was opened for.
                'teamId' => currentTeam()?->id,
                'url' => route('server.private-key.store', ['server_uuid' => $server->uuid], absolute: false),
                'inspectUrl' => route('server.private-key.inspect', ['server_uuid' => $server->uuid], absolute: false),
                'generateUrl' => route('server.private-key.generate', ['server_uuid' => $server->uuid], absolute: false),
            ] : null,
            'urls' => [
                'use' => route('server.private-key.use', ['server_uuid' => $server->uuid], absolute: false),
                'check' => route('server.private-key.check', ['server_uuid' => $server->uuid], absolute: false),
            ],
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/PrivateKey', $props);
    }

    /**
     * Livewire Show::setPrivateKey(): "Use this key".
     */
    public function use(Request $request, string $server_uuid): Response
    {
        $server = $this->server($server_uuid);
        $privateKeyId = filter_var($request->input('privateKeyId'), FILTER_VALIDATE_INT, FILTER_NULL_ON_FAILURE);
        $ownedPrivateKey = $privateKeyId === null ? null : PrivateKey::where('team_id', $server->team_id)->find($privateKeyId);
        if (is_null($ownedPrivateKey)) {
            return $this->answer($request, $server_uuid, 'error', 'You are not allowed to use this private key.');
        }
        $this->authorize('update', $server);
        if ($server->isTransferredAway()) {
            return $this->answer($request, $server_uuid, 'error', 'The private key of a transferred server cannot be changed.');
        }
        try {
            Server::throttleValidation($server->team_id, $server->ip);
        } catch (ThrottleRequestsException $e) {
            return $this->answer($request, $server_uuid, 'error', e($e->getMessage()));
        }
        try {
            SetServerPrivateKey::run($server, $ownedPrivateKey);
        } catch (\Exception $e) {
            return $this->answer($request, $server_uuid, 'error', $this->errorMessage($e));
        }

        return $this->answer($request, $server_uuid, 'success', 'Private key updated successfully.');
    }

    /**
     * Livewire Show::checkConnection().
     */
    public function check(Request $request, string $server_uuid): Response
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            CheckServerConnection::run($server);
        } catch (\Throwable $e) {
            return $this->answer($request, $server_uuid, 'error', $this->errorMessage($e));
        }

        return $this->answer($request, $server_uuid, 'success', 'Server is reachable.');
    }

    /**
     * Livewire Show::generatePrivateKey(): the page copies the public key of the new key to the clipboard.
     */
    public function generate(Request $request, string $server_uuid): Response
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('create', PrivateKey::class);
            $this->authorize('update', $server);
            $type = $request->input('type');
            if (! is_string($type) || ! in_array($type, GenerateServerPrivateKey::TYPES, true)) {
                return $this->answer($request, $server_uuid, 'error', 'Invalid private key type.');
            }
            $privateKey = GenerateServerPrivateKey::run($server, $type);
        } catch (\Throwable $e) {
            return $this->answer($request, $server_uuid, 'error', $this->errorMessage($e));
        }

        Inertia::flash('copyPublicKey', $privateKey->public_key);

        return $this->answer($request, $server_uuid, 'success', 'Private key created successfully.');
    }

    /**
     * Livewire Create::updated('value'): the public key of the pasted private key, or its error.
     *
     * @return JsonResponse {publicKey: string, error: string|null}
     */
    public function inspect(Request $request, string $server_uuid): JsonResponse
    {
        $this->server($server_uuid);
        Gate::authorize('createAnyResource');

        return response()->json(CreatePrivateKey::inspect($request->input('value')));
    }

    /**
     * Livewire Create::createPrivateKey(): validation errors show below their fields, other errors as a toast.
     * Then the browser opens the private key list, as the Livewire form does on this page.
     */
    public function store(Request $request, string $server_uuid): Response|RedirectResponse
    {
        $this->server($server_uuid);
        Gate::authorize('createAnyResource');

        $input = [
            'name' => $request->input('name'),
            'description' => $request->input('description'),
            'value' => $request->input('value'),
        ];
        $validator = validator($input, CreatePrivateKey::rules(), CreatePrivateKey::messages());
        if ($validator->fails()) {
            return $this->show($this->pageRequest($request, 'server.private-key'), $server_uuid,
                collect($validator->errors()->messages())->map(fn (array $messages): string => $messages[0])->all());
        }

        try {
            $this->authorize('create', PrivateKey::class);
            $teamId = currentTeam()?->id;
            if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
                throw new \RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
            }
            CreatePrivateKey::run($input, $teamId);
        } catch (\Throwable $e) {
            return $this->answer($request, $server_uuid, 'error', $this->errorMessage($e));
        }

        return redirect()->route('security.private-key.index');
    }

    private function server(string $serverUuid): Server
    {
        return Server::ownedByCurrentTeam()->whereUuid($serverUuid)->firstOrFail();
    }

    /**
     * handleError(): the message of the exception, for an error toast.
     */
    private function errorMessage(\Throwable $e): string
    {
        // A connection error is HTML: SetServerPrivateKey::unreachableMessage() escapes the SSH error and links the documentation.
        if (str_starts_with($e->getMessage(), 'Server is not reachable.<br>')) {
            return $e->getMessage();
        }

        return e($e->getMessage());
    }

    /**
     * The page again, with a toast like the Livewire `success` / `error` events.
     */
    private function answer(Request $request, string $serverUuid, string $type, string $description): Response
    {
        $this->flashToast($type, $description);

        return $this->show($this->pageRequest($request, 'server.private-key'), $serverUuid);
    }
}
