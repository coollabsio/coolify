<?php

namespace App\Livewire\Server\DockerRegistries;

use App\Actions\Server\LoginDockerRegistry;
use App\Models\Server;
use App\Services\DockerRegistryLogins;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Login extends Component
{
    use AuthorizesRequests;

    /** @see LoginDockerRegistry::PROVIDERS */
    public const PROVIDERS = LoginDockerRegistry::PROVIDERS;

    /** The server of a card. Null on the overview page, where the user picks the servers. */
    #[Locked]
    public ?Server $server = null;

    /** @var array<int, string> uuids of the servers to log in to, when there is no card server */
    public array $selectedServers = [];

    public string $provider = 'custom';

    /** Registry of an existing login being edited; editing keeps the registry fixed. */
    #[Locked]
    public ?string $editRegistry = null;

    public string $registry = '';

    public string $username = '';

    public string $password = '';

    /**
     * The server parameter has no type hint on purpose: with one, Livewire would inject an empty Server model on the overview page.
     *
     * @param  Server|null  $server
     */
    public function mount($server = null, ?string $editRegistry = null, ?string $currentUsername = null, ?string $presetRegistry = null): void
    {
        if ($server instanceof Server) {
            $this->authorize('update', $server);
            $this->server = $server;
        } else {
            abort_unless(auth()->user()?->isAdmin(), 403);
        }

        if ($editRegistry !== null) {
            $this->editRegistry = DockerRegistryLogins::normalizeRegistry($editRegistry);
            $this->provider = self::providerFor($this->editRegistry);
            $this->registry = $this->editRegistry;
            $this->username = $currentUsername ?? '';
        } elseif ($presetRegistry !== null) {
            $this->registry = DockerRegistryLogins::normalizeRegistry($presetRegistry);
            $this->provider = self::providerFor($this->registry);
            $this->username = $this->preset()['username'];
        }
    }

    /**
     * Servers of the current team that the user may log in to from the overview page.
     *
     * @return Collection<int, Server>
     */
    private function availableServers(): Collection
    {
        return Server::ownedByCurrentTeamCached()
            ->filter(fn (Server $server) => $server->isFunctional() && auth()->user()->can('update', $server))
            ->values();
    }

    /**
     * @return Collection<int, Server>
     */
    private function targetServers(): Collection
    {
        if ($this->server !== null) {
            $this->authorize('update', $this->server);

            return collect([$this->server]);
        }

        $this->validate(['selectedServers' => ['required', 'array', 'min:1']], ['selectedServers.required' => 'Choose at least one server.']);
        $servers = Server::ownedByCurrentTeam()->whereIn('uuid', $this->selectedServers)->get();
        abort_if($servers->count() !== count(array_unique($this->selectedServers)), 403);
        $servers->each(fn (Server $server) => $this->authorize('update', $server));

        return $servers;
    }

    public static function providerFor(string $registry): string
    {
        return LoginDockerRegistry::providerFor($registry);
    }

    /**
     * @return array{label: string, registry: string, username: string, placeholder: string, hint: string, host_pattern?: string}
     */
    private function preset(): array
    {
        return LoginDockerRegistry::preset($this->provider);
    }

    public function updatedProvider(): void
    {
        $preset = $this->preset();
        $this->registry = $this->editRegistry ?? $preset['registry'];
        $this->username = $preset['username'];
        $this->password = '';
    }

    public function login(): void
    {
        $servers = $this->targetServers();
        $this->registry = LoginDockerRegistry::resolveRegistry($this->provider, $this->editRegistry, $this->registry);
        $this->validate(
            LoginDockerRegistry::rules($this->provider, $this->editRegistry),
            LoginDockerRegistry::messages($this->provider, $this->editRegistry),
        );

        $result = LoginDockerRegistry::run($servers, $this->registry, $this->username, $this->password, $this->editRegistry !== null);
        foreach ($result['succeeded'] as $server) {
            $this->dispatch('registryLoginsChanged', serverId: $server->id);
        }
        $this->password = '';

        [$type, $title, $details] = LoginDockerRegistry::toast(count($servers), $result['failures'], $this->registry, $this->editRegistry !== null);
        if ($type === 'error') {
            $this->dispatch('error', $title, $details);

            return;
        }

        $this->dispatch('success', $title);
        if ($this->editRegistry === null) {
            $this->reset('provider', 'registry', 'username', 'selectedServers');
        }
        $this->dispatch('close-modal');
    }

    public function render()
    {
        return view('livewire.server.docker-registries.login', [
            'serverOptions' => $this->server === null ? $this->availableServers() : collect(),
            'preset' => $this->preset(),
            'providerOptions' => collect(self::PROVIDERS)
                ->map(fn (array $preset, string $value) => ['value' => $value, 'label' => $preset['label']])
                ->values()
                ->all(),
        ]);
    }
}
