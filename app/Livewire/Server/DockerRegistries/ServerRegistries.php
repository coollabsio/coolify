<?php

namespace App\Livewire\Server\DockerRegistries;

use App\Actions\Server\ManageDockerRegistryLogin;
use App\Models\Server;
use App\Services\DockerRegistryLogins;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Attributes\Lazy;
use Livewire\Attributes\Locked;
use Livewire\Attributes\On;
use Livewire\Component;

#[Lazy]
class ServerRegistries extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public Server $server;

    /** @var array<int, array{registry: string, logged_in: bool, source: ?string, username: ?string, used_by: array<int, array{type: string, name: string, link: ?string}>}> */
    public array $registries = [];

    public ?string $error = null;

    /** @var array<string, array{ok: bool, message: string}> result of the last login check, per registry */
    public array $loginChecks = [];

    public function mount(Server $server): void
    {
        $this->authorize('update', $server);
        $this->server = $server;
        $this->loadRegistries();
    }

    public function loadRegistries(): void
    {
        $this->authorize('update', $this->server);
        $this->loginChecks = [];
        ['registries' => $this->registries, 'error' => $this->error] = ManageDockerRegistryLogin::load($this->server);
    }

    #[On('registryLoginsChanged')]
    public function refreshAfterLogin(int $serverId): void
    {
        if ($serverId === $this->server->id) {
            $this->loadRegistries();
        }
    }

    public function testLogin(string $registry): void
    {
        $this->authorize('update', $this->server);
        $loggedIn = collect($this->registries)->where('logged_in', true)->pluck('registry')->all();
        $check = ManageDockerRegistryLogin::test($this->server, $registry, $loggedIn);
        if ($check === null) {
            return;
        }

        $registry = DockerRegistryLogins::normalizeRegistry($registry);
        $this->loginChecks[$registry] = $check;
        if ($check['ok']) {
            $this->dispatch('success', "The login for {$registry} works.");
        } else {
            $this->dispatch('error', "The login for {$registry} does not work.", e($check['message']));
        }
    }

    public function logout(string $registry): void
    {
        $this->authorize('update', $this->server);
        $error = ManageDockerRegistryLogin::logout($this->server, $registry);
        if ($error !== null) {
            $this->dispatch('error', 'Logout failed.', $error);

            return;
        }

        $registry = DockerRegistryLogins::normalizeRegistry($registry);
        $this->dispatch('success', "Deleted the login for {$registry}.");
        $this->loadRegistries();
    }

    public function placeholder(): View
    {
        return view('livewire.server.docker-registries.server-registries-placeholder');
    }

    public function render()
    {
        return view('livewire.server.docker-registries.server-registries');
    }
}
