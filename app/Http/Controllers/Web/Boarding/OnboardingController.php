<?php

namespace App\Http\Controllers\Web\Boarding;

use App\Actions\Boarding\DockerNotFound;
use App\Actions\Boarding\FinishBoarding;
use App\Actions\Boarding\ValidateBoardingServer;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\ServerLayoutController;
use App\Http\Controllers\Web\Server\ServerShowController;
use App\Models\CloudProviderToken;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Rules\ValidServerIp;
use App\Support\ValidationPatterns;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\Response as SymfonyResponse;

/**
 * The Svelte (Inertia) version of the onboarding (Livewire\Boarding\Index). The state of the Livewire component's
 * #[Url] properties is the query of /onboarding; each action posts the current state, and answers with a redirect
 * to the next state, or with the page itself and an error toast or field errors. The Livewire component keeps the
 * created private key, server, and project in memory; here they are in the query (selectedExistingPrivateKey,
 * selectedExistingServer, selectedProject), so a reload keeps them too.
 *
 * Every path starts with onboarding/, which DecideWhatToDoWithUser lets through while the team is in onboarding.
 */
class OnboardingController extends Controller
{
    public const STEPS = ['welcome', 'explanation', 'select-server-type', 'private-key', 'create-private-key', 'create-server', 'validate-server', 'create-project', 'create-resource'];

    /** The cloud provider cards of "Choose Server Type" (Livewire\Server\New\By*). */
    private const PROVIDERS = [
        'hetzner' => ['provider' => 'hetzner', 'label' => 'Hetzner'],
        'vultr' => ['provider' => 'vultr', 'label' => 'Vultr'],
        'digital-ocean' => ['provider' => 'digitalocean', 'label' => 'DigitalOcean'],
        'hostinger' => ['provider' => 'hostinger', 'label' => 'Hostinger'],
    ];

    /**
     * @param  array<string, mixed>|null  $state  the state of a failed action; null reads the query
     * @param  array{errors?: array<string, string>, validation?: array<string, mixed>, keepPrivateKeyFields?: bool}  $extra  props of a failed action
     */
    public function show(Request $request, ?array $state = null, array $extra = []): Response|RedirectResponse
    {
        if ($request->user()->isMember()) {
            return redirect()->route('dashboard');
        }

        $state ??= $this->state($request->query());
        $createdServer = $this->createdServer($state);
        $remote = $state['selectedServerType'] === 'remote';

        $createdPrivateKey = null;
        if ($remote && $state['selectedExistingPrivateKey']) {
            $createdPrivateKey = PrivateKey::ownedByCurrentTeam(['team_id'])->find($state['selectedExistingPrivateKey']);
            if ($createdPrivateKey) {
                $this->authorize('update', $createdPrivateKey);
            }
        }

        // "Generate with Coolify": a new key pair on each load, like Livewire mount(). A failed save keeps the fields
        // of the user instead, like the Livewire component state.
        $generatedKey = null;
        if ($remote && $state['privateKeyType'] === 'create' && ! ($extra['keepPrivateKeyFields'] ?? false)) {
            ['private' => $private, 'public' => $public] = generateSSHKey();
            $generatedKey = ['name' => generate_random_name(), 'description' => 'Created by Coolify', 'private' => $private, 'public' => $public];
        }

        $createdProject = $state['selectedProject'] ? Project::ownedByCurrentTeam()->find($state['selectedProject']) : null;
        $needsProjects = ($state['selectedProject'] && ! $createdProject) || $state['step'] === 'create-project';
        $canViewProviders = Gate::allows('viewAny', CloudProviderToken::class);

        return Inertia::render('Boarding/Index', [
            'title' => 'Onboarding | Coolify',
            'state' => $state,
            'isCloud' => isCloud(),
            'minDockerVersion' => (string) str(config('constants.docker.minimum_required_version'))->before('.'),
            'defaults' => [
                'privateKeyName' => generate_random_name(),
                'remoteServerName' => generate_random_name(),
            ],
            'privateKeys' => $remote
                ? PrivateKey::ownedAndOnlySShKeys(['name'])->where('id', '!=', 0)->get()
                    ->map(fn (PrivateKey $privateKey): array => ['value' => $privateKey->id, 'label' => $privateKey->name])
                    ->values()
                : [],
            'generatedKey' => $generatedKey,
            'createdPrivateKeyId' => $createdPrivateKey?->id,
            'createdServer' => $createdServer ? [
                'id' => $createdServer->id,
                'uuid' => $createdServer->uuid,
                'name' => $createdServer->name,
                'ip' => $createdServer->ip,
                'port' => $createdServer->port,
                'user' => $createdServer->user,
                'publicKey' => $createdServer->privateKey?->getPublicKey(),
                'stepUrl' => route('onboarding.validation-step', ['uuid' => $createdServer->uuid], absolute: false),
                // ValidateAndInstall.svelte appends /{activity}.
                'activityUrl' => Str::beforeLast(route('onboarding.activity', ['uuid' => $createdServer->uuid, 'activity' => 0], absolute: false), '/'),
            ] : null,
            'projects' => $needsProjects
                ? Project::ownedByCurrentTeam(['name'])->get()
                    ->map(fn (Project $project): array => ['value' => $project->id, 'label' => $project->name])
                    ->values()
                : [],
            'createdProject' => $createdProject ? ['id' => $createdProject->id, 'name' => $createdProject->name] : null,
            'providers' => $canViewProviders && $state['step'] === 'select-server-type' ? $this->providers() : null,
            'teamId' => currentTeam()->id,
            'validation' => $extra['validation'] ?? ['serverReachable' => true, 'attempts' => 0, 'activityUrl' => null],
            'errors' => (object) ($extra['errors'] ?? []),
            'urls' => [
                'onboarding' => route('onboarding', absolute: false),
                'dashboard' => route('dashboard', absolute: false),
                'actions' => route('onboarding.action', ['action' => '__action__'], absolute: false),
                'hetznerLogo' => asset('svgs/hetzner.svg'),
            ],
        ]);
    }

    /**
     * One action of the onboarding (a method of Livewire\Boarding\Index).
     */
    public function action(Request $request, string $action): Response|RedirectResponse|SymfonyResponse
    {
        // Livewire Boarding\Index::mount() sends members to the dashboard, so no step of the onboarding runs for them.
        if ($request->user()->isMember()) {
            return redirect()->route('dashboard');
        }
        $state = $this->state((array) $request->input('state', []));

        return match ($action) {
            'explanation' => isCloud() ? $this->setServerType($request, $state, 'remote') : $this->next($state, ['step' => 'select-server-type']),
            'skip' => $this->skip(),
            'server-type' => $this->setServerType($request, $state, (string) $request->input('type')),
            'existing-private-key' => $this->selectExistingPrivateKey($request, $state),
            'private-key-type' => $this->next($state, [
                'step' => 'create-private-key',
                'privateKeyType' => $request->input('type') === 'create' ? 'create' : 'own',
                'selectedExistingPrivateKey' => null,
            ]),
            'private-key' => $this->savePrivateKey($request, $state),
            'server' => $this->saveServer($request, $state),
            'validate' => $this->validateServer($request, $state),
            'prerequisites-installed' => $this->prerequisitesInstalled($request, $state),
            'check-again' => $this->saveAndValidateServer($request, $state),
            'existing-project' => $this->selectExistingProject($request, $state),
            'project' => $this->createNewProject($state),
            'new-resource' => $this->showNewResource($request, $state),
            default => abort(404),
        };
    }

    /**
     * ServerShowController::validationStep() for the server of the onboarding (Livewire\Server\ValidateAndInstall in
     * the "Server validation" dialog). Under onboarding/, so it works while the team is in onboarding.
     */
    public function validationStep(Request $request, string $uuid): JsonResponse
    {
        return app(ServerShowController::class)->validationStep($request, $uuid);
    }

    /**
     * ServerLayoutController::activity(): the installation logs of the validation dialog.
     */
    public function activity(Request $request, string $uuid, int $activity): JsonResponse
    {
        return app(ServerLayoutController::class)->activity($request, $uuid, $activity);
    }

    private function skip(): RedirectResponse
    {
        FinishBoarding::run(currentTeam());

        return redirect()->route('dashboard');
    }

    /**
     * @param  array<string, mixed>  $state
     */
    private function setServerType(Request $request, array $state, string $type): Response|RedirectResponse
    {
        if ($type === 'localhost') {
            $state = [...$state, 'selectedServerType' => 'localhost', 'selectedExistingServer' => 0];
            $server = Server::find(0);
            if (! $server) {
                return $this->failed($request, $state, 'Localhost server is not found. Something went wrong during installation. Please try to reinstall or contact support.');
            }
            $this->authorize('update', $server);

            return $this->validateServer($request, $state);
        }
        if ($type === 'remote') {
            $this->authorize('create', Server::class);
            // Auto-select the first key; the onboarding always creates a new server.
            $firstKey = PrivateKey::ownedAndOnlySShKeys(['name'])->where('id', '!=', 0)->first();

            return $this->next($state, ['step' => 'private-key', 'selectedServerType' => 'remote', 'selectedExistingPrivateKey' => $firstKey?->id]);
        }

        return $this->next($state, ['selectedServerType' => $type ?: null]);
    }

    /**
     * @param  array<string, mixed>  $state
     */
    private function selectExistingPrivateKey(Request $request, array $state): Response|RedirectResponse
    {
        $id = filter_var($request->input('privateKeyId'), FILTER_VALIDATE_INT);
        if ($id === false) {
            return $this->failed($request, $state, 'Please select a private key.');
        }
        $privateKey = PrivateKey::ownedByCurrentTeam(['team_id'])->findOrFail($id);
        $this->authorize('update', $privateKey);

        return $this->next($state, ['step' => 'create-server', 'selectedExistingPrivateKey' => $privateKey->id]);
    }

    /**
     * @param  array<string, mixed>  $state
     */
    private function savePrivateKey(Request $request, array $state): Response|RedirectResponse
    {
        $this->authorize('create', PrivateKey::class);

        $input = [
            'privateKeyName' => $request->input('privateKeyName'),
            'privateKeyDescription' => $request->input('privateKeyDescription'),
            'privateKey' => $request->input('privateKey'),
        ];
        $validator = Validator::make($input, [
            'privateKeyName' => 'required|string|max:255',
            'privateKeyDescription' => 'nullable|string|max:255',
            'privateKey' => 'required|string',
        ]);
        if ($validator->fails()) {
            return $this->failed($request, $state, null, $validator->errors()->toArray(), keepPrivateKeyFields: true);
        }

        try {
            $privateKey = PrivateKey::createAndStore([
                'name' => $input['privateKeyName'],
                'description' => $input['privateKeyDescription'],
                'private_key' => $input['privateKey'],
                'team_id' => currentTeam()->id,
            ]);
        } catch (\Exception $e) {
            return $this->failed($request, $state, null, ['privateKey' => ['Failed to save private key: '.$e->getMessage()]], keepPrivateKeyFields: true);
        }

        return $this->next($state, ['step' => 'create-server', 'selectedExistingPrivateKey' => $privateKey->id]);
    }

    /**
     * @param  array<string, mixed>  $state
     */
    private function saveServer(Request $request, array $state): Response|RedirectResponse
    {
        $this->authorize('create', Server::class);

        $input = [
            'remoteServerName' => $request->input('remoteServerName'),
            'remoteServerHost' => $request->input('remoteServerHost'),
            'remoteServerPort' => $request->input('remoteServerPort'),
            'remoteServerUser' => $request->input('remoteServerUser'),
        ];
        $validator = Validator::make($input, [
            'remoteServerName' => 'required|string',
            'remoteServerHost' => ['required', 'string', new ValidServerIp],
            'remoteServerPort' => 'required|integer|min:1|max:65535',
            'remoteServerUser' => ValidationPatterns::serverUsernameRules(),
        ], ValidationPatterns::serverUsernameMessages('remoteServerUser', 'SSH User'));
        if ($validator->fails()) {
            return $this->failed($request, $state, null, $validator->errors()->toArray());
        }
        $description = $request->input('remoteServerDescription');
        $description = is_string($description) ? $description : null;

        if (Server::sshEndpointInUse($input['remoteServerHost'], (int) $input['remoteServerPort'])) {
            return $this->failed($request, $state, 'A server with this IP/Domain and SSH port already exists.');
        }
        $privateKey = PrivateKey::ownedByCurrentTeam(['team_id'])->findOrFail($state['selectedExistingPrivateKey']);
        $this->authorize('update', $privateKey);

        try {
            $server = Team::createServerWithinLimit(currentTeam()->id, [
                'name' => $input['remoteServerName'],
                'ip' => $input['remoteServerHost'],
                'port' => (int) $input['remoteServerPort'],
                'user' => $input['remoteServerUser'],
                'description' => $description,
                'private_key_id' => $privateKey->id,
                'team_id' => currentTeam()->id,
            ]);
        } catch (ValidationException) {
            return $this->failed($request, $state, 'You have reached the server limit for your subscription.');
        }
        // The Livewire form has no Cloudflare Tunnel field, so it is always off.
        $server->settings->is_cloudflare_tunnel = false;
        $server->settings->save();

        return $this->next($state, ['step' => 'validate-server', 'selectedExistingServer' => $server->id]);
    }

    /**
     * Livewire: validateServer(). The connection, the prerequisites, and Docker; then the project step.
     *
     * @param  array<string, mixed>  $state
     */
    private function validateServer(Request $request, array $state): Response|RedirectResponse
    {
        $server = $this->authorizedServer($state);
        $attempts = $this->attempts($request);
        $actions = ValidateBoardingServer::make();

        try {
            $actions->connect($server);
        } catch (\Throwable $e) {
            return $this->failed($request, $state, $this->errorMessage($e), [], ['serverReachable' => false, 'attempts' => $attempts, 'activityUrl' => null]);
        }

        return $this->afterConnection($request, $state, $server, $attempts);
    }

    /**
     * Livewire: handlePrerequisitesInstalled(), when the installation logs of the prerequisites finished.
     *
     * @param  array<string, mixed>  $state
     */
    private function prerequisitesInstalled(Request $request, array $state): Response|RedirectResponse
    {
        $server = $this->authorizedServer($state);
        // Only after validateServer() reached the server: this runs SSH commands without the validation limit.
        if (! $server->settings->is_reachable) {
            return $this->show($request, $state);
        }

        return $this->afterConnection($request, $state, $server, $this->attempts($request));
    }

    /**
     * @param  array<string, mixed>  $state
     */
    private function afterConnection(Request $request, array $state, Server $server, int $attempts): Response|RedirectResponse
    {
        $actions = ValidateBoardingServer::make();
        $reachable = ['serverReachable' => true, 'attempts' => $attempts, 'activityUrl' => null];

        try {
            $activityId = $actions->prerequisites($server, $attempts);
            if ($activityId !== null) {
                Inertia::resolveUrlUsing(fn (): string => $this->url($state));

                return $this->show($request, $state, ['validation' => [
                    'serverReachable' => true,
                    'attempts' => $attempts + 1,
                    'activityUrl' => route('onboarding.activity', ['uuid' => $server->uuid, 'activity' => $activityId], absolute: false),
                ]]);
            }
            $actions->docker($server);
        } catch (DockerNotFound $e) {
            return $this->failed($request, [...$state, 'step' => 'validate-server'], $this->errorMessage($e), [], $reachable);
        } catch (\Throwable $e) {
            return $this->failed($request, $state, $this->errorMessage($e), [], $reachable);
        }

        // Livewire getProjects(): the first project is selected.
        return $this->next($state, ['step' => 'create-project', 'selectedProject' => Project::ownedByCurrentTeam(['name'])->first()?->id]);
    }

    /**
     * Livewire: saveAndValidateServer() ("Check again" of an unreachable server).
     *
     * @param  array<string, mixed>  $state
     */
    private function saveAndValidateServer(Request $request, array $state): Response|RedirectResponse
    {
        $server = $this->authorizedServer($state);
        $input = ['remoteServerPort' => $request->input('remoteServerPort'), 'remoteServerUser' => $request->input('remoteServerUser')];
        $validator = Validator::make($input, [
            'remoteServerPort' => 'required|integer|min:1|max:65535',
            'remoteServerUser' => ValidationPatterns::serverUsernameRules(),
        ], ValidationPatterns::serverUsernameMessages('remoteServerUser', 'SSH User'));
        if ($validator->fails()) {
            return $this->failed($request, $state, null, $validator->errors()->toArray(), ['serverReachable' => false, 'attempts' => $this->attempts($request), 'activityUrl' => null]);
        }

        $server->update([
            'port' => (int) $input['remoteServerPort'],
            'user' => $input['remoteServerUser'],
            'timezone' => 'UTC',
        ]);

        return $this->validateServer($request, $state);
    }

    /**
     * @param  array<string, mixed>  $state
     */
    private function selectExistingProject(Request $request, array $state): Response|RedirectResponse
    {
        $id = filter_var($request->input('projectId'), FILTER_VALIDATE_INT);
        $project = $id === false ? null : Project::ownedByCurrentTeam()->find($id);
        if (! $project) {
            return $this->failed($request, $state, 'Project not found.');
        }

        return $this->next($state, ['step' => 'create-resource', 'selectedProject' => $project->id]);
    }

    /**
     * @param  array<string, mixed>  $state
     */
    private function createNewProject(array $state): RedirectResponse
    {
        $this->authorize('create', Project::class);

        $project = Project::create([
            'name' => 'My first project',
            'team_id' => currentTeam()->id,
            'uuid' => new_public_id(),
        ]);

        return $this->next($state, ['step' => 'create-resource', 'selectedProject' => $project->id]);
    }

    /**
     * Livewire: showNewResource(). Ends the onboarding and opens "New resource" with the server of the onboarding.
     *
     * @param  array<string, mixed>  $state
     */
    private function showNewResource(Request $request, array $state): RedirectResponse|SymfonyResponse
    {
        $server = $this->authorizedServer($state);
        $project = Project::ownedByCurrentTeam()->findOrFail($state['selectedProject']);
        $this->authorize('view', $project);

        FinishBoarding::run(currentTeam());

        $url = route('project.resource.create', [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $project->environments->first()->uuid,
            'server' => $server->id,
        ]);

        return $request->header('X-Inertia') ? Inertia::location($url) : redirect()->to($url);
    }

    /**
     * Livewire: the createdServer of mount(): the localhost server (id 0), or a server of the team.
     *
     * @param  array<string, mixed>  $state
     */
    private function createdServer(array $state): ?Server
    {
        if ($state['selectedServerType'] === 'localhost' && $state['selectedExistingServer'] === 0) {
            $server = Server::find(0);
            if ($server) {
                $this->authorize('update', $server);
            }

            return $server;
        }
        if ($state['selectedServerType'] === 'remote' && $state['selectedExistingServer']) {
            return Server::ownedByCurrentTeam()->find($state['selectedExistingServer']);
        }

        return null;
    }

    /**
     * Livewire: authorizeCreatedServer().
     *
     * @param  array<string, mixed>  $state
     */
    private function authorizedServer(array $state): Server
    {
        $server = $this->createdServer($state);
        abort_unless($server, 404);
        $this->authorize('update', $server);

        return $server;
    }

    private function attempts(Request $request): int
    {
        return max(0, min((int) $request->input('attempts', 0), ValidateBoardingServer::MAX_PREREQUISITE_INSTALL_ATTEMPTS));
    }

    /**
     * The state of the Livewire #[Url] properties, with their types.
     *
     * @param  array<string, mixed>  $input
     * @return array{step: string, selectedServerType: string|null, selectedExistingPrivateKey: int|null, privateKeyType: string|null, selectedExistingServer: int|null, selectedProject: int|null}
     */
    private function state(array $input): array
    {
        $integer = function (mixed $value): ?int {
            $value = filter_var($value, FILTER_VALIDATE_INT);

            return $value === false ? null : $value;
        };
        $string = fn (mixed $value): ?string => is_string($value) && $value !== '' ? $value : null;

        return [
            'step' => in_array($input['step'] ?? null, self::STEPS, true) ? $input['step'] : 'welcome',
            'selectedServerType' => $string($input['selectedServerType'] ?? null),
            'selectedExistingPrivateKey' => $integer($input['selectedExistingPrivateKey'] ?? null),
            'privateKeyType' => $string($input['privateKeyType'] ?? null),
            'selectedExistingServer' => $integer($input['selectedExistingServer'] ?? null),
            'selectedProject' => $integer($input['selectedProject'] ?? null),
        ];
    }

    /**
     * @param  array<string, mixed>  $state
     */
    private function url(array $state): string
    {
        $query = array_filter($state, fn ($value, string $key) => $value !== null && ! ($key === 'step' && $value === 'welcome'), ARRAY_FILTER_USE_BOTH);

        return route('onboarding', $query, absolute: false);
    }

    /**
     * @param  array<string, mixed>  $state
     * @param  array<string, mixed>  $changes
     */
    private function next(array $state, array $changes): RedirectResponse
    {
        return redirect()->to($this->url([...$state, ...$changes]));
    }

    /**
     * The page again with the error toast of the Livewire 'error' event, or with field errors (Livewire validate()).
     *
     * @param  array<string, mixed>  $state
     * @param  array<string, list<string>>  $errors
     * @param  array{serverReachable: bool, attempts: int, activityUrl: string|null}|null  $validation
     */
    private function failed(Request $request, array $state, ?string $message, array $errors = [], ?array $validation = null, bool $keepPrivateKeyFields = false): Response|RedirectResponse
    {
        if ($message !== null) {
            Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => e($message)]);
        }
        Inertia::resolveUrlUsing(fn (): string => $this->url($state));

        return $this->show($request, $state, [
            'errors' => array_map(fn (array $messages): string => $messages[0], $errors),
            ...($validation ? ['validation' => $validation] : []),
            'keepPrivateKeyFields' => $keepPrivateKeyFields,
        ]);
    }

    /**
     * handleError(): the toast text of an exception (a rate limit names the seconds to wait).
     */
    private function errorMessage(\Throwable $e): string
    {
        try {
            return handleError($e);
        } catch (\Throwable $thrown) {
            return $thrown->getMessage();
        }
    }

    /**
     * The cloud provider cards: the tokens of each provider for its token picker.
     *
     * @return array<string, array{provider: string, label: string, tokens: list<array{uuid: string, name: string|null, description: string|null, url: string}>, tokenStoreUrl: string}>
     */
    private function providers(): array
    {
        $tokens = CloudProviderToken::ownedByCurrentTeam()->get();
        $providers = [];
        foreach (self::PROVIDERS as $type => ['provider' => $provider, 'label' => $label]) {
            $providers[$type] = [
                'provider' => $provider,
                'label' => $label,
                'tokens' => $tokens->where('provider', $provider)->map(fn (CloudProviderToken $token): array => [
                    'uuid' => $token->uuid,
                    'name' => $token->name,
                    'description' => $token->description,
                    'url' => route('server.create.token', ['type' => $type, 'token_uuid' => $token->uuid], absolute: false),
                ])->values()->all(),
                'tokenStoreUrl' => route('server.create.token.store', ['type' => $type], absolute: false),
            ];
        }

        return $providers;
    }
}
