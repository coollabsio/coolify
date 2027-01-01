<?php

namespace App\Livewire\Subscription;

use App\Actions\Stripe\CancelSubscriptionAtPeriodEnd;
use App\Actions\Stripe\RefundSubscription;
use App\Actions\Stripe\ResumeSubscription;
use App\Actions\Stripe\UpdateSubscriptionQuantity;
use App\Actions\Subscription\AuditSubscriptionChange;
use App\Actions\Subscription\CancelTeamSubscriptionNow;
use App\Actions\Subscription\ChangeTeamServerLimit;
use App\Actions\Subscription\LoadRefundEligibility;
use App\Actions\User\DeleteUserAccount;
use App\Models\Team;
use Illuminate\Support\Facades\Auth;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Actions extends Component
{
    #[Locked]
    public ?int $teamId = null;

    public $server_limits = 0;

    public int $quantity = UpdateSubscriptionQuantity::MIN_SERVER_LIMIT;

    public int $minServerLimit = UpdateSubscriptionQuantity::MIN_SERVER_LIMIT;

    public int $maxServerLimit = UpdateSubscriptionQuantity::MAX_SERVER_LIMIT;

    public ?array $pricePreview = null;

    public bool $isRefundEligible = false;

    public int $refundDaysRemaining = 0;

    public bool $refundCheckLoading = true;

    public bool $refundAlreadyUsed = false;

    public bool $refundLatestPayment = false;

    public bool $deleteAccount = false;

    public bool $canDeleteAccount = false;

    /** @var list<string> */
    public array $deleteAccountBlockers = [];

    /** @var list<string> */
    public array $deleteAccountActions = [];

    public string $billingInterval = 'monthly';

    public ?string $nextBillingDate = null;

    public function mount(): void
    {
        $team = currentTeam();
        abort_unless($team && auth()->user()->isAdminOfTeam($team->id), 403);
        $this->teamId = $team->id;

        $this->server_limits = Team::serverLimit();
        $this->quantity = (int) $this->server_limits;
        $this->billingInterval = $team->subscription?->billingInterval() ?? 'monthly';
        $deleteUserAccount = app(DeleteUserAccount::class);
        $this->deleteAccountBlockers = $deleteUserAccount->blockers(Auth::user(), $team);
        $this->canDeleteAccount = $this->deleteAccountBlockers === [];
        $this->deleteAccountActions = $this->canDeleteAccount && isCloud()
            ? $deleteUserAccount->confirmationActions(Auth::user(), $team)
            : [];
    }

    /**
     * Load the price preview into $pricePreview.
     *
     * @return string|null The error to show, or null when the preview is loaded.
     */
    public function loadPricePreview(int $quantity): ?string
    {
        $team = $this->authorizedTeam();
        $this->quantity = $quantity;
        $result = (new UpdateSubscriptionQuantity)->fetchPricePreview($team, $quantity);
        $this->pricePreview = $result['success'] ? $result['preview'] : null;

        return $result['error'];
    }

    // Password validation is intentionally skipped for quantity updates.
    // Unlike refunds/cancellations, changing the server limit is a
    // non-destructive, reversible billing adjustment (prorated by Stripe).
    public function updateQuantity(string $password = ''): bool
    {
        $team = $this->authorizedTeam();

        $result = ChangeTeamServerLimit::run($team, (int) $this->server_limits, $this->quantity);
        $this->quantity = $result['quantity'];
        if ($result['serverLimit'] !== (int) $this->server_limits) {
            $this->server_limits = $result['serverLimit'];
            $this->pricePreview = null;
        }
        if ($result['toast'] !== null) {
            $this->dispatch($result['toast'][0], $result['toast'][1]);
        }

        return true;
    }

    public function loadRefundEligibility(): void
    {
        $this->authorizedTeam();
        $this->checkRefundEligibility();
        $this->refundCheckLoading = false;
    }

    public function stripeCustomerPortal(): void
    {
        $session = getStripeCustomerPortalSession($this->authorizedTeam());
        redirect($session->url);
    }

    public function refundSubscription(string $password): bool|string
    {
        $team = $this->authorizedTeam();

        if (! shouldSkipPasswordConfirmation() && ! checkCurrentUserPassword($password)) {
            return currentUserPasswordThrottleMessage() ?? 'Invalid password.';
        }

        $result = app(RefundSubscription::class)->execute($team);

        if ($result['success']) {
            $this->auditSubscriptionChange('refunded');
            $this->dispatch('success', 'Subscription refunded successfully.');
            $this->redirect(route('subscription.index'), navigate: true);

            return true;
        }

        $this->dispatch('error', 'Something went wrong with the refund. Please <a href="'.config('constants.urls.contact').'" target="_blank" class="underline">contact us</a>.');

        return true;
    }

    public function cancelImmediately(string $password, array $selectedActions = []): bool|string
    {
        $team = $this->authorizedTeam();

        if (! shouldSkipPasswordConfirmation() && ! checkCurrentUserPassword($password)) {
            return currentUserPasswordThrottleMessage() ?? 'Invalid password.';
        }

        $deleteAccount = in_array('deleteAccount', $selectedActions, true);
        if ($deleteAccount && ($blockers = app(DeleteUserAccount::class)->blockers(Auth::user(), $team))) {
            return implode(' ', $blockers);
        }

        $refund = in_array('refundLatestPayment', $selectedActions, true);
        if (! $this->cancelSubscriptionNow($team, $refund)) {
            $this->dispatch('error', 'Something went wrong with the '.($refund ? 'refund' : 'cancellation').'. Please <a href="'.config('constants.urls.contact').'" target="_blank" class="underline">contact us</a>.');

            return true;
        }

        if ($deleteAccount) {
            return $this->deleteAccountAfterCancellation($team);
        }

        $this->dispatch('success', $refund ? 'Subscription refunded and cancelled successfully.' : 'Subscription cancelled successfully.');
        $this->redirect(route('subscription.index'), navigate: true);

        return true;
    }

    public function cancelAtPeriodEnd(string $password): bool|string
    {
        $team = $this->authorizedTeam();

        if (! shouldSkipPasswordConfirmation() && ! checkCurrentUserPassword($password)) {
            return currentUserPasswordThrottleMessage() ?? 'Invalid password.';
        }

        $result = (new CancelSubscriptionAtPeriodEnd)->execute($team);

        if ($result['success']) {
            $this->auditSubscriptionChange('cancellation_scheduled', ['cancel_at_period_end' => true]);
            $this->dispatch('success', 'Subscription will be cancelled at the end of the billing period.');

            return true;
        }

        $this->dispatch('error', 'Something went wrong with the cancellation. Please <a href="'.config('constants.urls.contact').'" target="_blank" class="underline">contact us</a>.');

        return true;
    }

    public function resumeSubscription(): bool
    {
        $team = $this->authorizedTeam();
        $result = (new ResumeSubscription)->execute($team);

        if ($result['success']) {
            $this->auditSubscriptionChange('resumed');
            $this->dispatch('success', 'Subscription resumed successfully.');

            return true;
        }

        $this->dispatch('error', 'Something went wrong resuming the subscription. Please <a href="'.config('constants.urls.contact').'" target="_blank" class="underline">contact us</a>.');

        return true;
    }

    private function cancelSubscriptionNow(Team $team, bool $refund): bool
    {
        return CancelTeamSubscriptionNow::run($team, $refund);
    }

    private function deleteAccountAfterCancellation(Team $team): bool
    {
        try {
            app(DeleteUserAccount::class)->handle(Auth::user(), $team);
        } catch (\Throwable $e) {
            report($e);
            $this->dispatch('error', 'Your subscription was cancelled, but your account could not be deleted. Delete it from your profile page or <a href="'.config('constants.urls.contact').'" target="_blank" class="underline">contact us</a>.');
            $this->redirect(route('subscription.index'), navigate: true);

            return true;
        }

        auditLog('ui.user.account_deleted', ['resource' => 'user']);

        Auth::guard('web')->logout();
        session()->invalidate();
        session()->regenerateToken();

        $this->redirect(route('login'));

        return true;
    }

    /**
     * Resolve the team locked at mount, rejecting the request when the session
     * switched to another team or the user is no longer an admin of that team.
     */
    private function authorizedTeam(): Team
    {
        $team = currentTeam();

        abort_unless(
            $this->teamId !== null
                && $team?->id === $this->teamId
                && auth()->user()->isAdminOfTeam($this->teamId),
            403
        );

        return $team;
    }

    /**
     * Record a user-triggered subscription change for the current team.
     *
     * @param  array<string, mixed>  $context
     */
    private function auditSubscriptionChange(string $action, array $context = []): void
    {
        AuditSubscriptionChange::run($this->authorizedTeam(), $action, $context);
    }

    private function checkRefundEligibility(): void
    {
        $result = LoadRefundEligibility::run($this->authorizedTeam());
        $this->refundAlreadyUsed = $result['refundAlreadyUsed'];
        $this->isRefundEligible = $result['isRefundEligible'];
        $this->refundDaysRemaining = $result['refundDaysRemaining'];
        if ($result['nextBillingDate'] !== null) {
            $this->nextBillingDate = $result['nextBillingDate'];
        }
    }
}
