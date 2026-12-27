<?php

namespace App\Http\Controllers\Web\Subscription;

use App\Actions\Stripe\CancelSubscriptionAtPeriodEnd;
use App\Actions\Stripe\RefundSubscription;
use App\Actions\Stripe\ResumeSubscription;
use App\Actions\Stripe\UpdateSubscriptionQuantity;
use App\Actions\Subscription\AuditSubscriptionChange;
use App\Actions\Subscription\CancelTeamSubscriptionNow;
use App\Actions\Subscription\ChangeTeamServerLimit;
use App\Actions\Subscription\LoadRefundEligibility;
use App\Actions\Subscription\StartTeamCheckout;
use App\Actions\Subscription\SyncTeamStripeStatus;
use App\Actions\Team\DeleteTeam;
use App\Actions\User\DeleteUserAccount;
use App\Http\Controllers\Controller;
use App\Models\Team;
use App\Providers\RouteServiceProvider;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of Subscription (Livewire\Subscription\Show with Livewire\Subscription\Actions) and
 * Subscribe (Livewire\Subscription\Index with Livewire\Subscription\PricingPlans), Coolify Cloud only.
 *
 * Like the Livewire components, only an admin or owner of the current team reads the subscription or changes it:
 * each endpoint checks isAdminOfTeam() of the session team, and the Subscription endpoints also that the session
 * team is still the team of the page (`teamId`, Actions::authorizedTeam()). Cancel and refund ask for the password.
 * The answers are JSON: `{redirect}` (a Stripe URL, or a page), `{toast}`, or 422 `{errors: {password}}`.
 */
class SubscriptionController extends Controller
{
    /** Subscribe (Index::mount()). */
    public function index(Request $request): Response|RedirectResponse
    {
        if (! isCloud()) {
            return redirect(RouteServiceProvider::HOME);
        }
        $team = currentTeam();
        if (data_get($team, 'subscription') && isSubscriptionActive()) {
            return redirect()->route('subscription.show');
        }

        return Inertia::render('Subscription/Index', [
            'title' => 'Subscribe | Coolify',
            'tabs' => $this->tabs($request),
            'isAdmin' => (bool) $request->user()->isAdminFromSession(),
            'alreadySubscribed' => $team->subscription()->exists(),
            'hasSubscription' => (bool) data_get($team, 'subscription'),
            'contactUrl' => config('constants.urls.contact'),
        ]);
    }

    /** The status check of Subscribe (Index::getStripeStatus()). */
    public function status(Request $request): JsonResponse
    {
        $team = currentTeam();
        abort_unless($team && $request->user()?->isAdminOfTeam($team->id), 403);
        $status = SyncTeamStripeStatus::run($team, $request->user());
        if ($status['active']) {
            return response()->json(['redirect' => route('subscription.show', absolute: false)]);
        }

        return response()->json($status);
    }

    /** Subscribe monthly / yearly (PricingPlans::subscribeStripe()): the Stripe checkout URL. */
    public function checkout(Request $request): JsonResponse
    {
        $team = currentTeam();
        $user = $request->user();
        if (! $team || ! $user?->isAdminOfTeam($team->id)) {
            abort(403);
        }
        $type = $request->input('type');
        $result = StartTeamCheckout::run($team, $user, is_string($type) ? $type : '');
        if ($result['error'] !== null) {
            // HTML: the message can link the billing portal (Livewire dispatches it the same way).
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $result['error']]]);
        }

        return response()->json(['redirect' => $result['url']]);
    }

    /** Open billing portal (Index::stripeCustomerPortal() and Actions::stripeCustomerPortal()). */
    public function portal(Request $request): JsonResponse
    {
        $team = currentTeam();
        abort_unless($team && $request->user()?->isAdminOfTeam($team->id), 403);
        if ($request->filled('teamId')) {
            $team = $this->authorizedTeam($request);
        }
        $session = getStripeCustomerPortalSession($team);

        return response()->json($session === null ? [] : ['redirect' => $session->url]);
    }

    /** Subscription (Show::mount() and Actions::mount()). */
    public function show(Request $request): Response|RedirectResponse
    {
        if (! isCloud()) {
            return redirect()->route('dashboard');
        }
        $user = $request->user();
        if ($user?->isMember()) {
            return redirect()->route('dashboard');
        }
        $team = currentTeam();
        if (! data_get($team, 'subscription')) {
            return redirect()->route('subscription.index');
        }
        abort_unless($team && $user->isAdminOfTeam($team->id), 403);

        $subscription = $team->subscription;
        $serverLimit = (int) Team::serverLimit();
        $deleteUserAccount = app(DeleteUserAccount::class);
        $deleteAccountBlockers = $deleteUserAccount->blockers($user, $team);
        $canDeleteAccount = $deleteAccountBlockers === [];

        return Inertia::render('Subscription/Show', [
            'title' => 'Subscription | Coolify',
            'tabs' => $this->tabs($request),
            'team' => ['id' => $team->id, 'name' => $team->name],
            'isStripe' => subscriptionProvider() === 'stripe',
            'isCloud' => isCloud(),
            'plan' => $subscription->type() == 'dynamic' ? 'Pay-as-you-go' : $subscription->type(),
            'billingInterval' => $subscription->billingInterval() ?? 'monthly',
            'cancelAtPeriodEnd' => (bool) $subscription->stripe_cancel_at_period_end,
            'serverCount' => $team->servers->count(),
            'activeServers' => $team->managedServers()->count(),
            'serverOverflow' => (bool) $team->serverOverflow(),
            'serverLimit' => $serverLimit,
            'minServerLimit' => UpdateSubscriptionQuantity::MIN_SERVER_LIMIT,
            'maxServerLimit' => UpdateSubscriptionQuantity::MAX_SERVER_LIMIT,
            'canDeleteAccount' => $canDeleteAccount,
            'deleteAccountBlockers' => $deleteAccountBlockers,
            'deleteAccountActions' => $canDeleteAccount && isCloud() ? $deleteUserAccount->confirmationActions($user, $team) : [],
            'contactUrl' => config('constants.urls.contact'),
        ]);
    }

    /** The refund eligibility and next billing date (Actions::loadRefundEligibility()). */
    public function refundEligibility(Request $request): JsonResponse
    {
        return response()->json(LoadRefundEligibility::run($this->authorizedTeam($request)));
    }

    /** Calculate Price (Actions::loadPricePreview()). */
    public function pricePreview(Request $request): JsonResponse
    {
        $team = $this->authorizedTeam($request);
        $request->validate(['quantity' => ['required', 'integer']]);
        $result = (new UpdateSubscriptionQuantity)->fetchPricePreview($team, $request->integer('quantity'));

        return response()->json(['preview' => $result['preview'], 'error' => $result['error']]);
    }

    /** Update Server Limit (Actions::updateQuantity()). */
    public function updateQuantity(Request $request): JsonResponse
    {
        $team = $this->authorizedTeam($request);
        $request->validate(['quantity' => ['required', 'integer']]);
        $result = ChangeTeamServerLimit::run($team, (int) Team::serverLimit($team), $request->integer('quantity'));

        return response()->json([
            'serverLimit' => $result['serverLimit'],
            'quantity' => $result['quantity'],
            ...($result['toast'] === null ? [] : ['toast' => $this->toastOf($result['toast'][0], $result['toast'][1])]),
        ]);
    }

    /** Request Full Refund (Actions::refundSubscription()). */
    public function refund(Request $request): JsonResponse
    {
        $team = $this->authorizedTeam($request);
        if ($error = $this->passwordError($request)) {
            return $error;
        }

        $result = app(RefundSubscription::class)->execute($team);
        if ($result['success']) {
            AuditSubscriptionChange::run($team, 'refunded');

            return response()->json(['toast' => $this->toastOf('success', 'Subscription refunded successfully.'), 'redirect' => route('subscription.index', absolute: false)]);
        }

        return response()->json(['toast' => $this->toastOf('error', $this->contactMessage('Something went wrong with the refund.'))]);
    }

    /** Cancel Immediately (Actions::cancelImmediately()), with the optional refund and account deletion. */
    public function cancelNow(Request $request): JsonResponse
    {
        $team = $this->authorizedTeam($request);
        if ($error = $this->passwordError($request)) {
            return $error;
        }
        $selectedActions = array_values(array_filter((array) $request->input('selectedActions', []), 'is_string'));

        $deleteAccount = in_array('deleteAccount', $selectedActions, true);
        if ($deleteAccount && ($blockers = app(DeleteUserAccount::class)->blockers(Auth::user(), $team))) {
            return response()->json(['message' => implode(' ', $blockers), 'errors' => ['password' => [implode(' ', $blockers)]]], 422);
        }

        $refund = in_array('refundLatestPayment', $selectedActions, true);
        if (! CancelTeamSubscriptionNow::run($team, $refund)) {
            return response()->json(['toast' => $this->toastOf('error', $this->contactMessage('Something went wrong with the '.($refund ? 'refund' : 'cancellation').'.'))]);
        }

        if ($deleteAccount) {
            try {
                app(DeleteUserAccount::class)->handle(Auth::user(), $team);
            } catch (\Throwable $e) {
                report($e);

                return response()->json([
                    'toast' => $this->toastOf('error', 'Your subscription was cancelled, but your account could not be deleted. Delete it from your profile page or <a href="'.config('constants.urls.contact').'" target="_blank" class="underline">contact us</a>.'),
                    'redirect' => route('subscription.index', absolute: false),
                ]);
            }

            auditLog('ui.user.account_deleted', ['resource' => 'user']);

            Auth::guard('web')->logout();
            $request->session()->invalidate();
            $request->session()->regenerateToken();

            return response()->json(['redirect' => route('login', absolute: false)]);
        }

        return response()->json([
            'toast' => $this->toastOf('success', $refund ? 'Subscription refunded and cancelled successfully.' : 'Subscription cancelled successfully.'),
            'redirect' => route('subscription.index', absolute: false),
        ]);
    }

    /** Cancel at Period End (Actions::cancelAtPeriodEnd()). */
    public function cancelAtPeriodEnd(Request $request): JsonResponse
    {
        $team = $this->authorizedTeam($request);
        if ($error = $this->passwordError($request)) {
            return $error;
        }

        $result = (new CancelSubscriptionAtPeriodEnd)->execute($team);
        if ($result['success']) {
            AuditSubscriptionChange::run($team, 'cancellation_scheduled', ['cancel_at_period_end' => true]);

            return response()->json(['toast' => $this->toastOf('success', 'Subscription will be cancelled at the end of the billing period.')]);
        }

        return response()->json(['toast' => $this->toastOf('error', $this->contactMessage('Something went wrong with the cancellation.'))]);
    }

    /** Resume Subscription (Actions::resumeSubscription()). */
    public function resume(Request $request): JsonResponse
    {
        $team = $this->authorizedTeam($request);
        $result = (new ResumeSubscription)->execute($team);
        if ($result['success']) {
            AuditSubscriptionChange::run($team, 'resumed');

            return response()->json(['toast' => $this->toastOf('success', 'Subscription resumed successfully.')]);
        }

        return response()->json(['toast' => $this->toastOf('error', $this->contactMessage('Something went wrong resuming the subscription.'))]);
    }

    /**
     * Delete Team in the sidebar of an unsubscribed team (Livewire\NavbarDeleteTeam::delete()): JSON `{redirect}` or
     * `{toast}` for the confirmation dialog, 422 for a wrong password.
     */
    public function deleteTeam(Request $request): JsonResponse
    {
        ensurePasswordConfirmation($request->input('password'));
        try {
            $team = currentTeam();
            $this->authorize('delete', $team);
            $newTeam = app(DeleteTeam::class)->handle($team, $request->user());
            refreshSession($newTeam);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json(['redirect' => route('team.index', absolute: false)]);
    }

    /**
     * Actions::authorizedTeam(): the session team, when it is still the team of the page and the user is an admin of
     * it; else 403.
     */
    private function authorizedTeam(Request $request): Team
    {
        $team = currentTeam();
        $teamId = $request->input('teamId');

        abort_unless(
            is_numeric($teamId)
                && $team?->id === (int) $teamId
                && $request->user()->isAdminOfTeam((int) $teamId),
            403
        );

        return $team;
    }

    /**
     * The password check of the cancel and refund dialogs: the message of the Livewire methods under the field.
     */
    private function passwordError(Request $request): ?JsonResponse
    {
        if (! shouldSkipPasswordConfirmation() && ! checkCurrentUserPassword($request->input('password'))) {
            $message = currentUserPasswordThrottleMessage() ?? 'Invalid password.';

            return response()->json(['message' => $message, 'errors' => ['password' => [$message]]], 422);
        }

        return null;
    }

    private function contactMessage(string $message): string
    {
        return $message.' Please <a href="'.config('constants.urls.contact').'" target="_blank" class="underline">contact us</a>.';
    }

    /**
     * @return array{type: string, title: string, description: string}
     */
    private function toastOf(string $type, string $message): array
    {
        return ['type' => $type, 'title' => $type === 'success' ? 'Success' : 'Error', 'description' => $message];
    }

    /**
     * The tabs of <x-dashboard.navbar section="subscription">.
     *
     * @return list<array{label: string, href: string, icon: string, active: bool}>
     */
    private function tabs(Request $request): array
    {
        return array_values(array_filter([
            isSubscriptionActive() || isSubscriptionOnGracePeriod()
                ? ['label' => 'Plan', 'href' => route('subscription.show', absolute: false), 'icon' => 'subscription', 'active' => $request->routeIs('subscription.show')]
                : null,
            ! isSubscriptionActive()
                ? ['label' => 'Pricing', 'href' => route('subscription.index', absolute: false), 'icon' => 'dashboard', 'active' => $request->routeIs('subscription.index')]
                : null,
        ]));
    }
}
