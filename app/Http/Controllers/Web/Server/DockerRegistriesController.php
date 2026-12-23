<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\LoginDockerRegistry;
use App\Actions\Server\ManageDockerRegistryLogin;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Services\DockerRegistryLogins;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;
use Throwable;

/**
 * The Svelte (Inertia) versions of the "Docker Registries" page (Livewire\Server\DockerRegistries) and of the
 * "Registries" page of a server (Livewire\Server\Registries), with their children ServerRegistries (a card per server)
 * and Login (the login form).
 *
 * The card endpoints are not under server/{server_uuid}: SwitchToResourceTeam must not switch the session team.
 * Like the Livewire card, which keeps the server it mounted, the server is looked up in the teams of the user
 * (404 for another team), and each endpoint authorizes `update` on it, as each Livewire method does.
 */
class DockerRegistriesController extends Controller
{
    /**
     * Livewire DockerRegistries: admins of the current team only; the servers that the user may update.
     */
    public function index(Request $request): Response
    {
        abort_unless($request->user()?->isAdmin(), 403);

        $servers = Server::ownedByCurrentTeamCached()
            ->filter(fn (Server $server) => $request->user()->can('update', $server))
            ->values();

        return Inertia::render('Server/DockerRegistries', [
            'title' => 'Docker Registries | Coolify',
            'servers' => $servers->map(fn (Server $server) => $this->card($server))->all(),
            // Login::availableServers(): the servers that the multi-server login can choose.
            'serverOptions' => $servers->filter(fn (Server $server) => $server->isFunctional())
                ->map(fn (Server $server) => ['value' => $server->uuid, 'label' => $server->name])
                ->values()
                ->all(),
            'providers' => $this->providers(),
            'loginUrl' => route('registries.login', absolute: false),
        ]);
    }

    /**
     * Livewire Registries: a server of the current team that the user may update.
     */
    public function show(Request $request, string $server_uuid): Response|RedirectResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (! $server) {
            return redirect()->route('server.index');
        }
        $this->authorize('update', $server);

        return Inertia::render('Server/Registries', [
            'title' => Str::limit($server->name, 10).' > Registries | Coolify',
            ...ServerLayout::props($server, $request),
            'server' => $this->card($server),
            'providers' => $this->providers(),
        ]);
    }

    /**
     * ServerRegistries::loadRegistries() (lazy load and Refresh). Reads ~/.docker/config.json over SSH.
     */
    public function rows(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('update', $server);

        $loaded = ManageDockerRegistryLogin::load($server);
        // The provider of each row opens the Log in and Edit forms with its preset (Login::mount()).
        $loaded['registries'] = array_map(fn (array $row) => [...$row, 'provider' => LoginDockerRegistry::providerFor($row['registry'])], $loaded['registries']);

        return response()->json($loaded);
    }

    /**
     * ServerRegistries::testLogin(). The saved logins are read again, as the Livewire card checks its loaded rows.
     */
    public function test(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('update', $server);
        $request->validate(['registry' => ['required', 'string', 'max:255']]);
        $registry = DockerRegistryLogins::normalizeRegistry($request->string('registry')->toString());

        try {
            $loggedIn = $server->isFunctional() ? array_keys(DockerRegistryLogins::forServer($server)) : [];
        } catch (Throwable) {
            $loggedIn = [];
        }
        $check = ManageDockerRegistryLogin::test($server, $registry, $loggedIn);
        if ($check === null) {
            return response()->json(['registry' => $registry, 'check' => null]);
        }

        return response()->json([
            'registry' => $registry,
            'check' => $check,
            'toast' => $check['ok']
                ? $this->toast('success', 'Success', e("The login for {$registry} works."))
                : $this->toast('error', "The login for {$registry} does not work.", e($check['message'])),
        ]);
    }

    /**
     * ServerRegistries::logout(). Answers in the contract of components/ui/ModalConfirmation.svelte.
     */
    public function logout(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('update', $server);
        $request->validate(['registry' => ['required', 'string', 'max:255']]);
        $registry = $request->string('registry')->toString();

        $error = ManageDockerRegistryLogin::logout($server, $registry);
        if ($error !== null) {
            return response()->json(['toast' => $this->toast('error', 'Logout failed.', $error)]);
        }

        return response()->json(['toast' => $this->toast('success', 'Success', e('Deleted the login for '.DockerRegistryLogins::normalizeRegistry($registry).'.'))]);
    }

    /**
     * Login::login() of a server card (New, Log in, Edit).
     */
    public function loginOnServer(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('update', $server);
        $editRegistry = $request->filled('editRegistry') && is_string($request->input('editRegistry'))
            ? DockerRegistryLogins::normalizeRegistry($request->input('editRegistry'))
            : null;

        return $this->login($request, collect([$server]), $editRegistry);
    }

    /**
     * Login::login() of the overview page: the user picks the servers.
     */
    public function loginOnServers(Request $request): JsonResponse
    {
        abort_unless($request->user()?->isAdmin(), 403);
        $request->validate(
            ['selectedServers' => ['required', 'array', 'min:1'], 'selectedServers.*' => ['string']],
            ['selectedServers.required' => 'Choose at least one server.'],
        );
        $uuids = $request->input('selectedServers');
        $servers = Server::ownedByCurrentTeam()->whereIn('uuid', $uuids)->get();
        abort_if($servers->count() !== count(array_unique($uuids)), 403);
        $servers->each(fn (Server $server) => $this->authorize('update', $server));

        return $this->login($request, $servers, null);
    }

    /**
     * @param  Collection<int, Server>  $servers
     */
    private function login(Request $request, Collection $servers, ?string $editRegistry): JsonResponse
    {
        $provider = $editRegistry !== null
            ? LoginDockerRegistry::providerFor($editRegistry)
            : (array_key_exists((string) $request->input('provider'), LoginDockerRegistry::PROVIDERS) ? (string) $request->input('provider') : 'custom');
        $input = [
            'registry' => LoginDockerRegistry::resolveRegistry($provider, $editRegistry, is_string($request->input('registry')) ? $request->input('registry') : ''),
            'username' => $request->input('username'),
            'password' => $request->input('password'),
        ];
        Validator::make($input, LoginDockerRegistry::rules($provider, $editRegistry), LoginDockerRegistry::messages($provider, $editRegistry))->validate();

        $result = LoginDockerRegistry::run($servers, $input['registry'], $input['username'], $input['password'], $editRegistry !== null);
        [$type, $title, $details] = LoginDockerRegistry::toast($servers->count(), $result['failures'], $input['registry'], $editRegistry !== null);

        return response()->json([
            'ok' => $type === 'success',
            'registry' => $input['registry'],
            // The cards of these servers read their logins again (the Livewire event registryLoginsChanged).
            'changed' => collect($result['succeeded'])->map(fn (Server $server) => $server->uuid)->values()->all(),
            'toast' => $type === 'success' ? $this->toast('success', 'Success', e($title)) : $this->toast('error', $title, (string) $details),
        ]);
    }

    /**
     * The props of a ServerRegistries card.
     *
     * @return array<string, mixed>
     */
    private function card(Server $server): array
    {
        $parameters = ['uuid' => $server->uuid];

        return [
            'uuid' => $server->uuid,
            'name' => $server->name,
            'functional' => $server->isFunctional(),
            'href' => route('server.show', ['server_uuid' => $server->uuid], absolute: false),
            'urls' => [
                'rows' => route('registries.server.rows', $parameters, absolute: false),
                'test' => route('registries.server.test', $parameters, absolute: false),
                'logout' => route('registries.server.logout', $parameters, absolute: false),
                'login' => route('registries.server.login', $parameters, absolute: false),
            ],
        ];
    }

    /**
     * Login::PROVIDERS without the host patterns (the server checks them).
     *
     * @return list<array{value: string, label: string, registry: string, username: string, placeholder: string, hint: string}>
     */
    private function providers(): array
    {
        return collect(LoginDockerRegistry::PROVIDERS)
            ->map(fn (array $preset, string $value) => ['value' => $value, ...collect($preset)->except('host_pattern')->all()])
            ->values()
            ->all();
    }

    private function server(Request $request, string $uuid): Server
    {
        return Server::query()
            ->whereIn('team_id', $request->user()->teams()->pluck('teams.id'))
            ->where('uuid', $uuid)
            ->firstOrFail();
    }

    /**
     * @return array{type: string, title: string, description: string}
     */
    private function toast(string $type, string $title, string $description): array
    {
        return ['type' => $type, 'title' => $title, 'description' => $description];
    }
}
