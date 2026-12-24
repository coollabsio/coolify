<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\CloudProviderToken\CreateCloudProviderToken;
use App\Actions\PrivateKey\CreatePrivateKey;
use App\Actions\Server\NewServer\CreateManualServer;
use App\Actions\Server\NewServer\GenerateNewServerPrivateKey;
use App\Actions\Server\NewServer\HostingerPurchaseNotSaved;
use App\Actions\Server\NewServer\ProvisionDigitalOceanServer;
use App\Actions\Server\NewServer\ProvisionHetznerServer;
use App\Actions\Server\NewServer\ProvisionHostingerServer;
use App\Actions\Server\NewServer\ProvisionVultrServer;
use App\Http\Controllers\Controller;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Services\HetznerService;
use DanHarrin\LivewireRateLimiting\Exceptions\TooManyRequestsException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "New server" pages (Livewire\Server\CreatePage, Livewire\Server\Create, and
 * its children Livewire\Server\New\ByIp, ByHetzner, ByVultr, ByDigitalOcean, ByHostinger, plus the "Add token"
 * (Livewire\Security\CloudProviderTokenForm) and "New private key" (Livewire\Security\PrivateKey\Create) dialogs).
 *
 * The routes have the `can:create,Server` middleware. The cloud provider endpoints also check what the `hydrate`
 * of AuthorizesCloudProviderAccess checks: the session is still on the team that the page was opened for, and the
 * user may see the cloud provider tokens of the team. API tokens never leave the server: the browser names a token
 * by its UUID. The forms post JSON and get `{redirect}`, `{errors}` (422, the field errors of Livewire validate()),
 * or `{toasts}` (the Livewire `success` / `error` events).
 */
class ServerCreateController extends Controller
{
    /** The provider of each provider route type. */
    private const PROVIDERS = [
        'hetzner' => ['provider' => 'hetzner', 'label' => 'Hetzner'],
        'vultr' => ['provider' => 'vultr', 'label' => 'Vultr'],
        'digital-ocean' => ['provider' => 'digitalocean', 'label' => 'DigitalOcean'],
        'hostinger' => ['provider' => 'hostinger', 'label' => 'Hostinger'],
    ];

    /**
     * @param  array<string, string>  $errors  the field errors of the "Add token" form
     */
    public function show(Request $request, ?string $type = null, ?string $token_uuid = null, array $errors = []): Response
    {
        // Livewire\Server\Create::mount()
        $type = in_array($type, ['hetzner', 'vultr', 'digital-ocean', 'hostinger', 'manual'], true) ? $type : null;
        $tokenUuid = $type && $type !== 'manual' ? $token_uuid : null;
        $props = [
            // The Livewire page shows the title of its child (livewire/server/create.blade.php) on every route.
            'title' => 'Add Docker server | Coolify',
            'type' => $type,
            'limitReached' => isCloud() ? Team::serverLimitReached() : false,
            'canViewProviders' => Gate::allows('viewAny', CloudProviderToken::class),
            'hetznerLogo' => asset('svgs/hetzner.svg'),
            'subscriptionUrl' => route('subscription.show', absolute: false),
            'urls' => [
                'create' => route('server.create', absolute: false),
                'servers' => route('server.index', absolute: false),
                ...collect(['manual', 'hetzner', 'vultr', 'digital-ocean', 'hostinger'])
                    ->mapWithKeys(fn (string $method): array => [$method => route('server.create.type', ['type' => $method], absolute: false)])
                    ->all(),
            ],
            'manual' => $type === 'manual' ? $this->manualProps() : null,
            'cloud' => $type !== null && $type !== 'manual' ? $this->cloudProps($type, $tokenUuid) : null,
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/Create', $props);
    }

    /**
     * Livewire ByIp::generatePrivateKey(): "New key" > "Generate ED25519 / RSA".
     */
    public function generatePrivateKey(Request $request): JsonResponse
    {
        try {
            $this->authorize('create', PrivateKey::class);
            $type = $request->input('type');
            $privateKey = GenerateNewServerPrivateKey::run(is_string($type) ? $type : '', currentTeam()->id);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json([
            ...$this->privateKeysAfterCreate($privateKey),
            'toasts' => [['success', null, 'Private key created successfully.']],
        ]);
    }

    /**
     * Livewire\Security\PrivateKey\Create::updated('value'): the public key of the pasted private key, or its error.
     */
    public function inspectPrivateKey(Request $request): JsonResponse
    {
        $this->authorize('create', PrivateKey::class);

        return response()->json(CreatePrivateKey::inspect($request->input('value')));
    }

    /**
     * Livewire\Security\PrivateKey\Create::createPrivateKey() in modal mode: the parent form selects the new key
     * (`privateKeyCreated`). The key is created in the team that the page was opened for (CreatesInMountedTeam).
     */
    public function storePrivateKey(Request $request): JsonResponse
    {
        $input = [
            'name' => $request->input('name'),
            'description' => $request->input('description'),
            'value' => $request->input('value'),
        ];
        $validator = Validator::make($input, CreatePrivateKey::rules(), CreatePrivateKey::messages());
        if ($validator->fails()) {
            return $this->fieldErrors($validator->errors()->messages());
        }

        try {
            $this->authorize('create', PrivateKey::class);
            $this->ensureMountedTeam($request);
            $privateKey = CreatePrivateKey::run($input, currentTeam()->id);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json([
            ...$this->privateKeysAfterCreate($privateKey),
            'toasts' => [['success', null, 'Private key created successfully.']],
        ]);
    }

    /**
     * Livewire ByIp::submit(): "Connect a server".
     */
    public function storeManual(Request $request): JsonResponse
    {
        $teamId = currentTeam()->id;
        $input = $request->only(['private_key_id', 'name', 'description', 'ip', 'user', 'port', 'server_role']);
        $validator = Validator::make($input, CreateManualServer::rules($teamId), CreateManualServer::messages());
        if ($validator->fails()) {
            return $this->fieldErrors($validator->errors()->messages());
        }

        $ip = Server::normalizeIp($input['ip']);
        try {
            $this->authorize('create', Server::class);
            $server = CreateManualServer::run([
                'name' => $input['name'],
                'description' => $input['description'] ?? null,
                'ip' => $ip,
                'user' => $input['user'],
                'port' => (int) $input['port'],
                'private_key_id' => isset($input['private_key_id']) ? (int) $input['private_key_id'] : null,
                'server_role' => $input['server_role'],
            ], $teamId, $request->input('scan_images') === 'on');
        } catch (\Throwable $e) {
            return $this->errorToast($e, ['ip' => $ip]);
        }

        return response()->json(['redirect' => route('server.show', ['server_uuid' => $server->uuid], absolute: false)]);
    }

    /**
     * Livewire\Security\CloudProviderTokenForm::addToken() with the provider of the page. A saved token opens the
     * server form of the token (ByX::handleTokenAdded()); a failure answers with the page itself.
     */
    public function storeToken(Request $request, string $type): Response|RedirectResponse
    {
        $this->authorize('create', CloudProviderToken::class);
        $provider = self::PROVIDERS[$type]['provider'];

        $input = [
            'provider' => $provider,
            'token' => $request->input('token'),
            'name' => $request->input('name'),
            'description' => $request->input('description'),
        ];
        try {
            Validator::make($input, CreateCloudProviderToken::rules(), CreateCloudProviderToken::messages())->validate();
        } catch (ValidationException $e) {
            // Livewire validate(): the field errors only, without a toast.
            return $this->answer($request, $type, collect($e->errors())->map(fn (array $messages): string => $messages[0])->all());
        }

        try {
            $this->ensureMountedTeam($request);
            $savedToken = CreateCloudProviderToken::run($input, currentTeam()->id);
            if ($savedToken === null) {
                $this->flashToast('error', 'Invalid API token. Please check your token and try again.');

                return $this->answer($request, $type);
            }
        } catch (\Throwable $e) {
            $this->flashToast('error', e($e->getMessage()));

            return $this->answer($request, $type);
        }

        Inertia::flash('tokenAdded', $savedToken->id);
        $this->flashToast('success', 'Cloud provider token added successfully.');

        return redirect()->route('server.create.token', ['type' => $type, 'token_uuid' => $savedToken->uuid]);
    }

    /**
     * Livewire ByX::loadXData() (wire:init): the lists of the provider account for the server form.
     */
    public function providerData(Request $request, string $type, string $token_uuid): JsonResponse
    {
        $token = $this->cloudToken($request, $type, $token_uuid);
        $providerName = self::PROVIDERS[$type]['label'];

        try {
            $data = match ($type) {
                'hetzner' => ProvisionHetznerServer::providerData($token->token),
                'vultr' => ProvisionVultrServer::providerData($token->token),
                'digital-ocean' => ProvisionDigitalOceanServer::providerData($token->token),
                'hostinger' => $this->hostingerData($token->token),
            };
        } catch (\Throwable $e) {
            $message = match ($type) {
                'hetzner' => ProvisionHetznerServer::providerDataError($e),
                'vultr' => ProvisionVultrServer::providerDataError($e),
                'digital-ocean' => ProvisionDigitalOceanServer::providerDataError($e),
                'hostinger' => $e->getMessage(),
            };

            return response()->json(['error' => $message, 'toasts' => [['error', null, e($message)]]]);
        }

        return response()->json(['provider' => $providerName, 'data' => $data]);
    }

    /**
     * Livewire ByX::updatedSelectedCloudInitScriptId(): the saved script that the form loads.
     */
    public function cloudInitScript(Request $request, string $type, string $token_uuid, int $id): JsonResponse
    {
        $this->cloudToken($request, $type, $token_uuid);
        $script = CloudInitScript::ownedByCurrentTeam()->findOrFail($id);
        $this->authorize('view', $script);

        return response()->json(['name' => $script->name, 'script' => $script->script]);
    }

    /**
     * Livewire ByX::submit(): "Buy and create".
     */
    public function storeCloud(Request $request, string $type, string $token_uuid): JsonResponse
    {
        $token = $this->cloudToken($request, $type, $token_uuid);
        $teamId = currentTeam()->id;
        $action = match ($type) {
            'hetzner' => ProvisionHetznerServer::class,
            'vultr' => ProvisionVultrServer::class,
            'digital-ocean' => ProvisionDigitalOceanServer::class,
            'hostinger' => ProvisionHostingerServer::class,
        };
        $rules = $action::rules($teamId);
        $fields = collect(array_keys($rules))->reject(fn (string $field): bool => str_contains($field, '.'))->all();
        $input = $request->only($fields);
        $validator = Validator::make($input, $rules);
        if ($validator->fails()) {
            return $this->fieldErrors($validator->errors()->messages());
        }
        $input = $this->typedInput($validator->validated() + array_fill_keys($fields, null), $rules);

        try {
            $fieldErrors = $this->providerFieldErrors($type, $input, $token);
            if ($fieldErrors !== []) {
                return response()->json(['errors' => $fieldErrors], 422);
            }

            $this->authorize('create', Server::class);

            if (Team::serverLimitReached()) {
                return response()->json(['toasts' => [['error', null, 'You have reached the server limit for your subscription.']]]);
            }

            if ($type !== 'hostinger' && $action::savesCloudInitScript($input)) {
                $this->authorize('create', CloudInitScript::class);
            }

            try {
                $server = $action::run($input, $token->id, $token->token, $teamId, $request->input('scan_images') === 'on');
            } catch (ValidationException $e) {
                if (isset($e->errors()['server'])) {
                    // ByHetzner: the server limit was reached while the server was bought (it is deleted again).
                    return response()->json(['toasts' => [['error', null, $type === 'hetzner'
                        ? 'You have reached the server limit for your subscription.'
                        : e($e->getMessage())]]]);
                }

                // ByHostinger: a selection that Hostinger no longer offers.
                return $this->fieldErrors($e->errors());
            }
        } catch (HostingerPurchaseNotSaved $e) {
            $previous = $e->getPrevious() ?? $e;
            if ($previous instanceof ModelNotFoundException) {
                abort(404);
            }

            return response()->json(['toasts' => [
                ['error', null, e($e->getMessage())],
                ['error', null, e($this->errorMessage($previous))],
            ]]);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json(['redirect' => route('server.show', ['server_uuid' => $server->uuid], absolute: false)]);
    }

    /**
     * Livewire ByIp: the SSH keys of the team, a private key creation form, and the default values.
     *
     * @return array<string, mixed>
     */
    private function manualProps(): array
    {
        return [
            // Livewire\Server\Create passes PrivateKey::ownedByCurrentTeamCached() to ByIp.
            'privateKeys' => $this->privateKeyOptions(PrivateKey::ownedByCurrentTeamCached()),
            'defaults' => [
                'name' => generate_random_name(),
                'scanImages' => currentTeam()?->scan_images_on_new_servers ? 'on' : 'off',
            ],
            'canCreatePrivateKey' => Gate::allows('create', PrivateKey::class),
            'teamId' => currentTeam()?->id,
            'urls' => [
                'store' => route('server.create.manual.store', absolute: false),
                ...$this->privateKeyUrls(),
            ],
        ];
    }

    /**
     * Livewire ByX::mount(): the tokens of the provider (step 1), or the server form of the token of the URL (step 2).
     *
     * @return array<string, mixed>
     */
    private function cloudProps(string $type, ?string $tokenUuid): array
    {
        $this->authorize('viewAny', CloudProviderToken::class);
        ['provider' => $provider, 'label' => $label] = self::PROVIDERS[$type];

        $tokens = CloudProviderToken::ownedByCurrentTeam()->where('provider', $provider)->get();
        $selectedToken = $tokenUuid ? $tokens->firstWhere('uuid', $tokenUuid) : null;
        $team = currentTeam();
        $urlParameters = ['type' => $type, 'token_uuid' => $selectedToken?->uuid];

        return [
            'type' => $type,
            'provider' => $provider,
            'providerLabel' => $label,
            'teamId' => $team?->id,
            'tokens' => $tokens->map(fn (CloudProviderToken $token): array => [
                'uuid' => $token->uuid,
                'name' => $token->name,
                'description' => $token->description,
                'url' => route('server.create.token', ['type' => $type, 'token_uuid' => $token->uuid], absolute: false),
            ])->values()->all(),
            'tokenStoreUrl' => route('server.create.token.store', ['type' => $type], absolute: false),
            'selectAnotherTokenUrl' => route('server.create.type', ['type' => $type], absolute: false),
            'form' => $selectedToken ? [
                'serverName' => generate_random_name(),
                'scanImages' => $team?->scan_images_on_new_servers ? 'on' : 'off',
                'privateKeys' => $this->privateKeyOptions(PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->get()),
                'cloudInitScripts' => $type === 'hostinger' ? [] : CloudInitScript::ownedByCurrentTeam()->get()
                    ->map(fn (CloudInitScript $script): array => ['id' => $script->id, 'name' => $script->name])
                    ->values()
                    ->all(),
                'urls' => [
                    'data' => route('server.create.provider-data', $urlParameters, absolute: false),
                    'store' => route('server.create.cloud.store', $urlParameters, absolute: false),
                    'cloudInitScript' => route('server.create.cloud-init-script', [...$urlParameters, 'id' => '__id__'], absolute: false),
                    ...$this->privateKeyUrls(),
                ],
            ] : null,
        ];
    }

    /**
     * Hostinger's lists, with the derived lists of ByHostinger (template groups, prices, the default template).
     *
     * @return array<string, mixed>
     */
    private function hostingerData(string $token): array
    {
        $data = ProvisionHostingerServer::providerData($token);

        return [
            'dataCenters' => $data['dataCenters'],
            'osTemplates' => ProvisionHostingerServer::osTemplates($data['templates']),
            'appTemplates' => ProvisionHostingerServer::appTemplates($data['templates']),
            'defaultTemplateId' => ProvisionHostingerServer::defaultTemplateId($data['templates']),
            'prices' => collect(ProvisionHostingerServer::priceOptions($data['catalogItems']))
                ->map(fn (array $price): array => ['value' => $price['id'], 'label' => ProvisionHostingerServer::priceLabel($price)])
                ->values()
                ->all(),
            'publicKeys' => $data['publicKeys'],
            'postInstallScripts' => $data['postInstallScripts'],
        ];
    }

    /**
     * The validated input with the types of the Livewire properties: booleans and integers.
     *
     * @param  array<string, mixed>  $input
     * @param  array<string, mixed>  $rules
     * @return array<string, mixed>
     */
    private function typedInput(array $input, array $rules): array
    {
        foreach ($rules as $field => $fieldRules) {
            if (! array_key_exists($field, $input) || $input[$field] === null || ! is_string($fieldRules)) {
                continue;
            }
            $ruleNames = explode('|', $fieldRules);
            if (in_array('boolean', $ruleNames, true)) {
                $input[$field] = filter_var($input[$field], FILTER_VALIDATE_BOOLEAN);
            } elseif (in_array('integer', $ruleNames, true)) {
                $input[$field] = (int) $input[$field];
            }
        }
        foreach ($rules as $field => $fieldRules) {
            if (str_ends_with($field, '.*') && $fieldRules === 'integer' && is_array($input[substr($field, 0, -2)] ?? null)) {
                $input[substr($field, 0, -2)] = array_map('intval', $input[substr($field, 0, -2)]);
            }
        }

        return $input;
    }

    /**
     * The checks of ByHetzner::submit() and ByVultr::submit() after validate().
     *
     * @param  array<string, mixed>  $input
     * @return array<string, string>
     */
    private function providerFieldErrors(string $type, array $input, CloudProviderToken $token): array
    {
        if ($type === 'hetzner') {
            // Livewire checks the server types that the form loaded. They are not kept here, so they are loaded again.
            $selectedServerType = collect((new HetznerService($token->token))->getServerTypes(includeOutOfStock: true))
                ->firstWhere('name', $input['selected_server_type']);
            if ($selectedServerType && ProvisionHetznerServer::isServerTypeOutOfStock($selectedServerType, $input['selected_location'])) {
                return ['selected_server_type' => 'This server type is out of stock in the selected location. Select a different server type or location.'];
            }

            if (! $input['enable_ipv4'] && ! $input['enable_ipv6']) {
                return ['enable_ipv4' => 'Enable at least one public IP protocol.', 'enable_ipv6' => 'Enable at least one public IP protocol.'];
            }
        }

        if ($type === 'vultr') {
            $error = ProvisionVultrServer::publicNetworkError((bool) $input['disable_public_ipv4'], (bool) $input['enable_ipv6']);
            if ($error !== null) {
                return ['enable_ipv6' => $error];
            }
        }

        return [];
    }

    /**
     * The token of the URL, after the checks of AuthorizesCloudProviderAccess::hydrate(): 403 when the session is
     * on another team than the page or the user may not see cloud provider tokens; 404 for a token of another team.
     */
    private function cloudToken(Request $request, string $type, string $tokenUuid): CloudProviderToken
    {
        abort_unless(
            currentTeam() !== null
                && (int) $request->input('teamId') === currentTeam()->id
                && $request->user()?->can('viewAny', CloudProviderToken::class),
            403
        );

        return CloudProviderToken::ownedByCurrentTeam()
            ->where('provider', self::PROVIDERS[$type]['provider'])
            ->where('uuid', $tokenUuid)
            ->firstOrFail();
    }

    /**
     * CreatesInMountedTeam: the dialog creates only in the team that the page was opened for.
     */
    private function ensureMountedTeam(Request $request): void
    {
        $teamId = currentTeam()?->id;
        if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
            throw new \RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
        }
    }

    /**
     * ByX::handlePrivateKeyCreated(): the SSH keys of the team, with the new key selected.
     *
     * @return array{privateKeys: list<array{value: int, label: string}>, selectedId: int}
     */
    private function privateKeysAfterCreate(PrivateKey $privateKey): array
    {
        return [
            'privateKeys' => $this->privateKeyOptions(PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->get()),
            'selectedId' => $privateKey->id,
        ];
    }

    /**
     * @param  Collection<int, PrivateKey>  $privateKeys
     * @return list<array{value: int, label: string}>
     */
    private function privateKeyOptions(Collection $privateKeys): array
    {
        return $privateKeys->map(fn (PrivateKey $key): array => ['value' => $key->id, 'label' => $key->name])->values()->all();
    }

    /**
     * @return array{privateKeyStore: string, privateKeyInspect: string, privateKeyGenerate: string}
     */
    private function privateKeyUrls(): array
    {
        return [
            'privateKeyStore' => route('server.create.private-key.store', absolute: false),
            'privateKeyInspect' => route('server.create.private-key.inspect', absolute: false),
            'privateKeyGenerate' => route('server.create.private-key.generate', absolute: false),
        ];
    }

    /**
     * Livewire validate(): the first error of each field, without a toast.
     *
     * @param  array<string, array<int, string>>  $messages
     */
    private function fieldErrors(array $messages): JsonResponse
    {
        $errors = [];
        foreach ($messages as $field => $fieldMessages) {
            // A multiple listbox shows the errors of its items (`ids.*`) too.
            $errors[preg_replace('/\.\d+$/', '', $field)] ??= $fieldMessages[0];
        }

        return response()->json(['errors' => $errors], 422);
    }

    /**
     * handleError() of the Livewire component: a missing record is a 404, anything else an error toast.
     *
     * @param  array<string, mixed>  $extra
     */
    private function errorToast(\Throwable $e, array $extra = []): JsonResponse
    {
        if ($e instanceof ModelNotFoundException) {
            abort(404);
        }

        return response()->json([...$extra, 'toasts' => [['error', null, e($this->errorMessage($e))]]]);
    }

    /**
     * The message of handleError() for an exception.
     */
    private function errorMessage(\Throwable $e): string
    {
        return match (true) {
            $e instanceof TooManyRequestsException => "Too many requests. Please try again in {$e->secondsUntilAvailable} seconds.",
            $e instanceof UniqueConstraintViolationException => 'Duplicate entry found. Please use a different name.',
            default => $e->getMessage(),
        };
    }

    /**
     * The page of the provider again (the token list), under its own URL with the query of the page that sent the
     * request (for example ?ui=svelte).
     *
     * @param  array<string, string>  $errors
     */
    private function answer(Request $request, string $type, array $errors = []): Response
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;
        $url = route('server.create.type', ['type' => $type], absolute: false).($query ? '?'.$query : '');
        Inertia::resolveUrlUsing(fn (): string => $url);

        return $this->show($request, $type, null, $errors);
    }

    /**
     * The toast of the Livewire `success` and `error` events. The description is HTML.
     */
    private function flashToast(string $type, string $description): void
    {
        Inertia::flash('toast', ['type' => $type, 'title' => $type === 'success' ? 'Success' : 'Error', 'description' => $description]);
    }
}
