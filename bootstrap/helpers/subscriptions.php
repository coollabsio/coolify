<?php

use App\Models\Team;
use Stripe\BillingPortal\Session;
use Stripe\Customer;
use Stripe\Stripe;

function isSubscriptionActive()
{
    return once(function () {
        if (! isCloud()) {
            return false;
        }
        $team = currentTeam();
        if (! $team) {
            return false;
        }
        // Root team (id=0) doesn't require subscription
        if ($team->id === 0) {
            return true;
        }
        $subscription = $team?->subscription;

        if (is_null($subscription)) {
            return false;
        }
        if (isStripe()) {
            return $subscription->stripe_invoice_paid === true;
        }

        return false;
    });
}

function isSubscriptionOnGracePeriod()
{
    return once(function () {
        $team = currentTeam();
        if (! $team) {
            return false;
        }
        $subscription = $team?->subscription;
        if (! $subscription) {
            return false;
        }
        if (isStripe()) {
            return $subscription->stripe_cancel_at_period_end;
        }

        return false;
    });
}
function subscriptionProvider()
{
    return config('subscription.provider');
}
function isStripe()
{
    return config('subscription.provider') === 'stripe';
}
function getStripeCustomerPortalSession(Team $team)
{
    Stripe::setApiKey(config('subscription.stripe_api_key'));
    $return_url = route('subscription.show');
    $stripe_customer_id = data_get($team, 'subscription.stripe_customer_id');
    if (! $stripe_customer_id) {
        return null;
    }

    return Session::create([
        'customer' => $stripe_customer_id,
        'return_url' => $return_url,
    ]);
}
/**
 * The paths that a team without an active plan reaches. DecideWhatToDoWithUser matches each entry with
 * `$request->is()`, so `*` stands for any characters, also `/`.
 *
 * @return array<int, string>
 */
function allowedPathsForUnsubscribedAccounts()
{
    return [
        'subscription/new',
        // The endpoints of the Svelte version of subscription/new and admin (Web\Subscription\SubscriptionController,
        // Web\Admin\AdminController), like livewire/update for the Livewire version.
        'subscription/status',
        'subscription/checkout',
        'subscription/portal', 'subscription/delete-team',
        'admin/search',
        'admin/switch-user',
        'admin/back',
        'login',
        'logout',
        'force-password-reset',
        'two-factor-challenge',
        'livewire/update',
        ...allowedPathsForPageShell(),
        'admin',
        // Account basics stay available without a paid plan. profile/* are the endpoints of the Svelte profile and
        // appearance pages (routes/web.php), like livewire/update for the Livewire versions. Each works on the
        // signed-in user only.
        'profile',
        'profile/*',
        'profile/appearance',
        'profile/passkeys/confirm',
        'user/confirm-password',
        'user/passkeys',
        'user/passkeys/options',
        'passkeys/confirm',
        'passkeys/confirm/options',
        ...allowedPathsForTwoFactorSetup(),
    ];
}
/**
 * The paths that a team in onboarding reaches, matched like allowedPathsForUnsubscribedAccounts().
 *
 * @return array<int, string>
 */
function allowedPathsForBoardingAccounts()
{
    return [
        ...allowedPathsForUnsubscribedAccounts(),
        'onboarding',
        'livewire/update',
        // A cloud provider card of the onboarding opens the "New server" form of the chosen token: the token step,
        // the form, and the endpoints of the Svelte form. The server creation ends the onboarding
        // (PreparesNewServer::finishBoarding()). Each route keeps its `can:create` middleware and policy checks.
        'servers/new/hetzner',
        'servers/new/hetzner/*',
        'servers/new/vultr',
        'servers/new/vultr/*',
        'servers/new/digital-ocean',
        'servers/new/digital-ocean/*',
        'servers/new/hostinger',
        'servers/new/hostinger/*',
        'servers/new/private-keys',
        'servers/new/private-keys/*',
    ];
}
function allowedPathsForInvalidAccounts()
{
    return [
        'logout',
        'verify',
        'force-password-reset',
        'two-factor-challenge',
        'livewire/update',
        ...allowedPathsForPageShell(),
        ...allowedPathsForTwoFactorSetup(),
    ];
}
/**
 * The endpoints of the Svelte page shell (routes/web.php, shell/...) that a blocked account reaches, like the
 * Livewire shell components (SwitchTeam, GlobalSearch, SettingsDropdown, Help, DeploymentsIndicator) do through
 * livewire/update. Each endpoint authorizes the request itself.
 *
 * @return array<int, string>
 */
function allowedPathsForPageShell(): array
{
    return [
        'shell/team',
        'shell/deployments',
        'shell/whats-new',
        'shell/whats-new/read',
        'shell/whats-new/read-all',
        'shell/whats-new/fetch',
        'shell/whats-new/announcement/dismiss',
        'shell/feedback',
        'shell/search',
        'shell/search/servers',
        'shell/search/destinations',
        'shell/search/projects',
        'shell/search/environments',
        'shell/search/choose',
        'shell/search/project',
        'shell/search/team',
        'shell/search/create-form/source',
        'shell/search/create-form/storage',
        'shell/search/create-form/private-key',
        // The table/grid switch of list pages: only the pages of RemembersCanvasView::CANVAS_VIEW_PAGES.
        'shell/list-view/servers',
        'shell/list-view/server_resources',
        'shell/list-view/projects',
        'shell/list-view/project',
        'shell/list-view/environment',
        'shell/list-view/tags',
        'shell/list-view/team_variables',
        'shell/list-view/project_variables',
        'shell/list-view/environment_variables',
        'shell/list-view/server_variables',
        'shell/list-view/dashboard',
        'shell/list-view/dashboard_projects',
        'shell/list-view/dashboard_servers',
        // The upgrade button: UpgradeController allows only an instance admin.
        'shell/upgrade/status',
        'shell/upgrade/start',
    ];
}
/**
 * Paths a user needs to configure 2FA when their team requires it.
 *
 * @return array<int, string>
 */
function allowedPathsForTwoFactorSetup(): array
{
    return [
        'two-factor-required',
        'two-factor-required/switch-team',
        'two-factor-challenge',
        'logout',
        'user/confirm-password',
        'user/confirmed-password-status',
        'passkeys/confirm',
        'passkeys/confirm/options',
        'user/two-factor-authentication',
        'user/confirmed-two-factor-authentication',
        'user/two-factor-qr-code',
        'user/two-factor-secret-key',
        'user/two-factor-recovery-codes',
    ];
}

function updateStripeCustomerEmail(Team $team, string $newEmail): void
{
    if (! isStripe()) {
        return;
    }

    $stripe_customer_id = data_get($team, 'subscription.stripe_customer_id');
    if (! $stripe_customer_id) {
        return;
    }

    Stripe::setApiKey(config('subscription.stripe_api_key'));

    Customer::update(
        $stripe_customer_id,
        ['email' => $newEmail]
    );
}
