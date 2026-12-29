<?php

namespace App\Http\Middleware;

use App\Actions\Application\ListActiveDeployments;
use App\Actions\Server\CheckCoolifyUpgrade;
use App\Actions\Team\LoadLayoutPopups;
use App\Models\Team;
use App\Models\UserChangelogRead;
use App\Support\Navigation;
use App\Support\Reicons;
use App\Support\ShellBreadcrumbs;
use App\Support\UiStack;
use Closure;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Middleware;
use Symfony\Component\HttpFoundation\Response;

/**
 * Runs on every web request. It acts only on Inertia visits and on pages that Inertia::render() returns,
 * so the shared props are closures that run only for Svelte pages.
 */
class HandleInertiaRequests extends Middleware
{
    /**
     * @var string
     */
    protected $rootView = 'inertia';

    public function handle(Request $request, Closure $next): Response
    {
        $response = parent::handle($request, $next);

        // An Inertia visit that reaches a Livewire (or other Blade) page gets a 409 with
        // X-Inertia-Location, so the browser loads that page in full.
        if ($request->header('X-Inertia')
            && $request->isMethod('GET')
            && $response->isSuccessful()
            && ! $response->headers->has('X-Inertia')
            && ! $response instanceof JsonResponse) {
            return Inertia::location($request->fullUrl());
        }

        // A full load that a Svelte page asks for keeps the Svelte UI (UiStack picks the stack for each request).
        $location = $response->headers->get('X-Inertia-Location');
        if ($request->header('X-Inertia') && is_string($location)) {
            $response->headers->set('X-Inertia-Location', UiStack::keepSvelte($request, $location));
        }

        return $response;
    }

    /**
     * @return array<string, mixed>
     */
    public function share(Request $request): array
    {
        return [
            ...parent::share($request),
            'auth' => fn () => $this->auth($request),
            // The page shell (layouts/AppLayout.svelte). A page can replace `breadcrumbs` with its own prop.
            'nav' => fn () => $request->user() ? Navigation::forRequest($request)->toArray() : null,
            'navContext' => fn () => [],
            'instance' => fn () => $this->instance(),
            'teams' => fn () => $this->teams($request),
            'breadcrumbs' => fn () => $request->user() ? ShellBreadcrumbs::forRequest($request) : null,
            // The first list of the deployments indicator, so it shows with the page like Livewire\DeploymentsIndicator. The poll refreshes it.
            'activeDeployments' => fn () => $request->user() && currentTeam() ? ListActiveDeployments::rows(currentTeam()->id) : [],
            // The upgrade button of the shell (components/shell/Upgrade/UpgradeButton.svelte): instance admins of a self-hosted instance only.
            'upgrade' => fn () => $request->user() && isInstanceAdmin() && ! isCloud() ? [
                ...CheckCoolifyUpgrade::run(),
                'statusUrl' => route('shell.upgrade.status', absolute: false),
                'startUrl' => route('shell.upgrade.start', absolute: false),
                'settingsUrl' => route('settings.updates', absolute: false),
            ] : null,
            'popups' => fn () => $this->popups($request),
            // The "Alpha" pill of the new interface next to the version (components/shell/AlphaIndicator.svelte). Local
            // installs show the Livewire/Svelte dev pill (components/ui-stack-hint.blade.php) instead.
            'uiAlphaBadge' => fn () => ! app()->isLocal(),
            // The badge of What's new in the account menu (components/shell/WhatsNew/), like Livewire\SettingsDropdown on every page.
            'changelogUnreadCount' => fn () => $request->user()?->getUnreadChangelogCount() ?? 0,
            // The steps of components/ui/ModalConfirmation.svelte, as modal-confirmation.blade.php computes them on each render.
            'confirmation' => fn () => $request->user() ? [
                'disableTwoStepConfirmation' => (bool) data_get(instanceSettings(), 'disable_two_step_confirmation'),
                'skipPassword' => shouldSkipPasswordConfirmation(),
                'skipPasswordForAccountSecurity' => shouldSkipPasswordConfirmation(false),
            ] : null,
        ];
    }

    /**
     * @return array{user: array{id: int, name: string, email: string, avatarUrl: string|null}|null, team: array{id: int, name: string}|null}
     */
    private function auth(Request $request): array
    {
        $user = $request->user();
        $team = $user ? currentTeam() : null;

        return [
            'user' => $user ? [
                'id' => $user->id,
                'name' => $user->name,
                'email' => $user->email,
                'avatarUrl' => $user->avatar_path ? profile_avatar_url($user) : null,
            ] : null,
            'team' => $team ? ['id' => $team->id, 'name' => $team->name] : null,
        ];
    }

    /**
     * @return array{version: string, isCloud: bool, isSubscribed: bool, isInstanceAdmin: bool, titleDisplayName: string, iconSprite: string}
     */
    private function instance(): array
    {
        return [
            'version' => auth()->check() ? (string) config('constants.coolify.version') : '',
            'isCloud' => isCloud(),
            'isSubscribed' => auth()->check() && isSubscribed(),
            'isInstanceAdmin' => auth()->check() && isInstanceAdmin(),
            'titleDisplayName' => instanceSettings()->getTitleDisplayName(),
            'iconSprite' => Reicons::spriteUrl(),
        ];
    }

    /**
     * The banners and popups of the shell (components/shell/LayoutPopups/LayoutPopups.svelte), as livewire:layout-popups
     * in layouts/app.blade.php: only when the instance is not cloud or the team has a subscription.
     *
     * @return array<string, mixed>|null
     */
    private function popups(Request $request): ?array
    {
        $team = $request->user() ? currentTeam() : null;
        if (! $team || ! (isSubscribed() || ! isCloud())) {
            return null;
        }

        return [
            ...LoadLayoutPopups::run($team),
            // The return URLs of Stripe Checkout (App\Actions\Stripe\CreateCheckoutSession).
            'subscriptionCancelled' => (bool) $request->query('cancelled'),
            'subscriptionActivated' => (bool) $request->query('success'),
            'subscriptionUrl' => route('subscription.show', absolute: false),
            'notificationsUrl' => route('notifications.email', absolute: false),
            'contactUrl' => (string) config('constants.urls.contact'),
            // The release highlights after an upgrade (livewire:settings-dropdown :announcement), until the user dismisses them.
            'announcement' => UserChangelogRead::unreadAnnouncementFor($request->user()),
            'currentVersion' => 'v'.config('constants.coolify.version'),
        ];
    }

    /**
     * The teams of the team switcher.
     *
     * @return list<array{id: int, name: string, avatarUrl: string|null, current: bool}>
     */
    private function teams(Request $request): array
    {
        $user = $request->user();
        if (! $user) {
            return [];
        }
        $currentTeamId = currentTeam()?->id;

        return $user->teams()->get()->map(fn (Team $team): array => [
            'id' => $team->id,
            'name' => $team->name,
            'avatarUrl' => $team->avatar_path ? team_avatar_url($team) : null,
            'current' => $team->id === $currentTeamId,
        ])->values()->all();
    }
}
