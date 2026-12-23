<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\SaveApplicationScaling;
use App\Enums\LoadBalancerStrategy;
use App\Livewire\Project\Shared\Destination;
use App\Models\Application;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Scaling extends Component
{
    use AuthorizesRequests;

    public Application $application;

    #[Validate(['required', 'integer', 'min:1', 'max:'.Application::MAX_REPLICAS])]
    public int|string $replicas = 1;

    public LoadBalancerStrategy $loadBalancerStrategy = LoadBalancerStrategy::RoundRobin;

    public bool $isStickySessionEnabled = false;

    #[Validate(['required', 'max:64', 'regex:'.Application::STICKY_SESSION_COOKIE_NAME_PATTERN], message: ['max' => 'Use at most 64 characters.', 'regex' => 'Use lowercase letters, digits, - and _, and start with a letter.'])]
    public string $stickySessionCookieName = '';

    #[Validate(['nullable', 'integer', 'min:'.Application::MIN_STICKY_SESSION_MAX_AGE, 'max:'.Application::MAX_STICKY_SESSION_MAX_AGE])]
    public string $stickySessionMaxAge = '';

    protected $listeners = ['refresh' => '$refresh'];

    public function mount(): void
    {
        $this->replicas = $this->application->replicas;
        $this->loadBalancerStrategy = $this->application->load_balancer_strategy;
        $this->isStickySessionEnabled = $this->application->is_sticky_session_enabled;
        $this->stickySessionCookieName = $this->application->sticky_session_cookie_name;
        $this->stickySessionMaxAge = (string) $this->application->sticky_session_max_age;
    }

    public function submit(): void
    {
        $this->authorize('update', $this->application);
        $this->stickySessionCookieName = SaveApplicationScaling::usedCookieName($this->application, $this->replicas, $this->loadBalancerStrategy, $this->isStickySessionEnabled, $this->stickySessionCookieName);
        $this->validate();
        $this->replicas = (int) $this->replicas;

        try {
            $error = SaveApplicationScaling::run(
                $this->application,
                $this->replicas,
                $this->loadBalancerStrategy,
                $this->isStickySessionEnabled,
                $this->stickySessionCookieName,
                filled($this->stickySessionMaxAge) ? (int) $this->stickySessionMaxAge : null,
            );
            if ($error) {
                $this->dispatch('error', ...$error);

                return;
            }
            $this->dispatch('success', 'Scaling updated.', 'Redeploy to apply the change.');
            $this->dispatch('configurationChanged');
            $this->dispatch('refresh')->to(Destination::class);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.project.application.scaling', SaveApplicationScaling::viewData($this->application, $this->stickySessionMaxAge));
    }
}
