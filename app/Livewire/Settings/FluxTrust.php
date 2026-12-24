<?php

namespace App\Livewire\Settings;

use App\Actions\Sentinel\RotateFluxCertificateAuthority;
use App\Actions\Sentinel\RunFluxTrustStep;
use App\Support\FluxTrustPage;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Component;

/**
 * Instance-wide Flux CA rotation. Only instance admins (root team owners and admins) can see or change it.
 */
class FluxTrust extends Component
{
    use AuthorizesRequests;

    /** @var array{bundle_version: int, rotation: array<string, mixed>|null, next_step: string|null, nodes: list<array<string, mixed>>, blocking: int} */
    #[Locked]
    public array $status = [];

    public function mount(): void
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorize('update', instanceSettings());
        $this->loadStatus();
    }

    public function startRotation(): void
    {
        $this->runStep('start');
    }

    public function continueRotation(): void
    {
        $this->runStep('continue');
    }

    public function forceContinueRotation(): void
    {
        $this->runStep('force-continue');
    }

    public function cancelRotation(): void
    {
        $this->runStep('cancel');
    }

    public function retryDistribution(): void
    {
        $this->runStep('retry-distribution');
    }

    public function refreshStatus(): void
    {
        $this->authorize('update', instanceSettings());
        $this->loadStatus();
    }

    public function render(): View
    {
        return view('livewire.settings.flux-trust', FluxTrustPage::data($this->status));
    }

    private function runStep(string $step): void
    {
        $this->authorize('update', instanceSettings());
        try {
            $this->dispatch('success', RunFluxTrustStep::run($step, auth()->user()));
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
        $this->loadStatus();
    }

    private function loadStatus(): void
    {
        $this->status = RotateFluxCertificateAuthority::make()->status();
    }
}
