<?php

namespace App\Livewire\Project\Application;

use App\Models\Application;
use App\Support\PostQuantum;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class PostQuantumReadiness extends Component
{
    use AuthorizesRequests;

    public Application $application;

    /** @var array<string, list<array<string, mixed>>|null>|null */
    public ?array $domains = null;

    public function checkDomains(): void
    {
        $this->authorize('view', $this->application);
        $this->domains = PostQuantum::checkApplicationDomains($this->application);
    }

    public function render(): View
    {
        $server = $this->application->destination?->server;

        return view('livewire.project.application.post-quantum-readiness', [
            'server' => $server,
            'proxy' => PostQuantum::proxyLabel($server),
        ]);
    }
}
