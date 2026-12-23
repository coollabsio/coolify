<?php

namespace App\Livewire\Subscription;

use App\Actions\Subscription\SyncTeamStripeStatus;
use App\Models\InstanceSettings;
use App\Providers\RouteServiceProvider;
use Livewire\Component;

class Index extends Component
{
    public InstanceSettings $settings;

    public bool $alreadySubscribed = false;

    public bool $isUnpaid = false;

    public bool $isCancelled = false;

    public bool $isMember = false;

    public bool $loading = true;

    public function mount()
    {
        if (! isCloud()) {
            return redirect(RouteServiceProvider::HOME);
        }
        if (auth()->user()?->isMember()) {
            $this->isMember = true;
        }
        if (data_get(currentTeam(), 'subscription') && isSubscriptionActive()) {
            return redirect()->route('subscription.show');
        }
        $this->settings = instanceSettings();
        $this->alreadySubscribed = currentTeam()->subscription()->exists();
        if (! $this->alreadySubscribed) {
            $this->loading = false;
        }
    }

    public function stripeCustomerPortal()
    {
        abort_unless(auth()->user()?->isAdminOfTeam(currentTeam()->id), 403);

        $session = getStripeCustomerPortalSession(currentTeam());
        if (is_null($session)) {
            return;
        }

        return redirect($session->url);
    }

    public function getStripeStatus(): mixed
    {
        $team = currentTeam();
        $user = auth()->user();
        abort_unless($team && $user?->isAdminOfTeam($team->id), 403);

        try {
            $status = SyncTeamStripeStatus::run($team, $user);
            if ($status['active']) {
                return redirect()->route('subscription.show');
            }
            $this->isUnpaid = $this->isUnpaid || $status['isUnpaid'];
            $this->isCancelled = $this->isCancelled || $status['isCancelled'];
            if ($status['error'] !== null) {
                $this->addError('stripe', $status['error']);
            }
        } finally {
            $this->loading = false;
        }

        return null;
    }

    public function render()
    {
        return view('livewire.subscription.index');
    }
}
