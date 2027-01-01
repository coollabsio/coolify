<?php

namespace App\Support;

use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\RegistryCredential;
use App\Services\Access\AccessResolver;
use Illuminate\Http\Request;

/**
 * The main navigation of the authenticated shell: components/navbar.blade.php (Livewire pages) and the
 * Svelte shell (shared as the `nav` Inertia prop) both render it, so both stacks show the same items.
 *
 * @phpstan-type NavItem array{label: string, icon?: string, brandIcon?: string, href?: string|null, active?: bool, navigate?: bool, visible?: bool, warning?: bool, sectionStart?: bool, experimental?: bool, children?: list<array<string, mixed>>}
 */
final class Navigation
{
    /**
     * @param  array<string, list<NavItem>>  $sections  Visible items by section label; empty when the workspace is hidden.
     * @param  array{label: string, icon: string, href: string, active: bool}|null  $admin
     * @param  array{href: string, active: bool, canDeleteTeam: bool, isTeamOwner: bool}|null  $subscription  The Account entry of an unsubscribed cloud team.
     */
    private function __construct(
        public readonly bool $showWorkspace,
        public readonly array $sections,
        public readonly ?array $admin,
        public readonly ?array $subscription,
    ) {}

    /**
     * Built once per request: the Blade layout renders the navbar twice (sidebar and mobile drawer).
     */
    public static function forRequest(Request $request): self
    {
        $cached = $request->attributes->get(self::class);
        if ($cached instanceof self) {
            return $cached;
        }

        $navigation = self::build($request);
        $request->attributes->set(self::class, $navigation);

        return $navigation;
    }

    private static function build(Request $request): self
    {
        $user = $request->user();
        $showWorkspace = isSubscribed() || ! isCloud();

        $admin = $user?->id === 0 && (isCloud() || isDev())
            ? ['label' => 'Admin', 'icon' => 'fire', 'href' => route('admin.index'), 'active' => $request->is('admin')]
            : null;

        $subscription = $user && isCloud() && ! isSubscribed()
            ? [
                'href' => isSubscriptionOnGracePeriod() ? route('subscription.show') : route('subscription.index'),
                'active' => $request->is('subscription*'),
                'canDeleteTeam' => $user->teams()->get()->count() > 1,
                // livewire/navbar-delete-team.blade.php shows the button to owners of the current team only.
                'isTeamOwner' => currentTeam() !== null && $user->roleInTeam(currentTeam()->id) === 'owner',
            ]
            : null;

        // A password change invalidates the session in the same request, so the response can have no current team.
        return new self($showWorkspace, $showWorkspace && $user && currentTeam() ? self::sections($request) : [], $admin, $subscription);
    }

    /**
     * @return array<string, list<NavItem>>
     */
    private static function sections(Request $request): array
    {
        $user = $request->user();
        $team = currentTeam();
        // Members limited to some projects only see project pages; team-level pages return 403 for them.
        $teamWide = app(AccessResolver::class)->coversWholeTeam($user, $team->id);
        // Project and environment variables need read access there; opening a parent of a granted resource is not enough.
        $readableProjects = $teamWide ? null : Project::ownedByCurrentTeamCached();
        $canReadProjectVariables = $teamWide || $readableProjects->contains(fn ($project) => $user->can('viewSharedVariables', $project));
        $canReadEnvironmentVariables = $teamWide || $readableProjects->contains(fn ($project) => $project->environments->contains(fn ($environment) => $user->can('viewSharedVariables', $environment)));

        // An entry with children opens a submenu in place of the main menu (back button + its pages).
        $sections = [
            'Workspace' => [
                ['label' => 'Dashboard', 'icon' => 'dashboard', 'href' => '/', 'active' => $request->is('/', 'dashboard/*', 'canvas')],
                ['label' => 'Projects', 'icon' => 'projects', 'href' => route('project.index'), 'active' => $request->is('projects', 'projects/*', 'project/*')],
                ['label' => 'Monitoring', 'icon' => 'graph', 'children' => [
                    ['label' => 'Analytics', 'icon' => 'analytics', 'href' => route('analytics'), 'active' => $request->is('analytics'), 'visible' => $teamWide],
                    ['label' => 'Metrics', 'icon' => 'graph', 'href' => route('metrics'), 'active' => $request->is('metrics'), 'visible' => $teamWide],
                ]],
                ['label' => 'Deployments', 'icon' => 'time-back', 'href' => route('deployments.index'), 'active' => $request->is('deployments'), 'visible' => $teamWide],
                ['label' => 'Terminal', 'icon' => 'browser-terminal', 'href' => route('terminal'), 'active' => $request->is('terminal*'), 'navigate' => false, 'visible' => $teamWide && $user->can('canAccessTerminal')],
            ],
            'Infrastructure' => [
                ['label' => nodesEnabled() ? 'Servers & Clusters' : 'Servers', 'experimental' => nodesEnabled(), 'icon' => 'servers', 'href' => '/servers', 'active' => $request->is('server/*', 'servers', 'servers/*', 'cluster/*', 'cluster-server/*'), 'visible' => $teamWide],
                ['label' => 'Integrations', 'icon' => 'link', 'visible' => $teamWide, 'children' => [
                    ['label' => 'Sources', 'icon' => 'sources', 'href' => route('source.all'), 'active' => $request->is('sources', 'source/*')],
                    ['label' => 'Destinations', 'icon' => 'destinations', 'href' => route('destination.index'), 'active' => $request->is('destinations', 'destination/*')],
                    ['label' => 'Registries', 'icon' => 'layers', 'href' => route('registries.index'), 'active' => $request->is('registries'), 'visible' => $user->isAdmin()],
                    ['label' => 'Storage', 'icon' => 'storages', 'href' => route('storage.index'), 'active' => $request->is('storages', 'storages/*')],
                ]],
                ['label' => 'Shared Variables', 'icon' => 'variables', 'children' => [
                    ['label' => 'Overview', 'icon' => 'dashboard', 'href' => route('shared-variables.index'), 'active' => $request->is('shared-variables'), 'visible' => $teamWide],
                    ['label' => 'Team', 'icon' => 'teams', 'href' => route('shared-variables.team.index'), 'active' => $request->is('shared-variables/team*'), 'visible' => $teamWide],
                    ['label' => 'Projects', 'icon' => 'projects', 'href' => route('shared-variables.project.index'), 'active' => $request->is('shared-variables/projects', 'shared-variables/project/*'), 'visible' => $canReadProjectVariables],
                    ['label' => 'Environments', 'icon' => 'layers', 'href' => route('shared-variables.environment.index'), 'active' => $request->is('shared-variables/environments*'), 'visible' => $canReadEnvironmentVariables],
                    ['label' => 'Servers', 'icon' => 'servers', 'href' => route('shared-variables.server.index'), 'active' => $request->is('shared-variables/servers', 'shared-variables/server/*'), 'visible' => $teamWide],
                ]],
            ],
            'Manage' => [
                ['label' => 'Team', 'icon' => 'teams', 'visible' => $teamWide, 'children' => [
                    ['label' => 'General', 'icon' => 'settings', 'href' => route('team.index'), 'active' => $request->is('team')],
                    ['label' => 'Members', 'icon' => 'teams', 'href' => route('team.member.index'), 'active' => $request->is('team/members*')],
                    ['label' => 'Audit log', 'icon' => 'time-back', 'href' => route('team.audit-log'), 'active' => $request->is('team/audit-log'), 'visible' => $user->isAdminOfTeam($team->id)],
                    ['label' => 'Image Scanning', 'icon' => 'shield-alert', 'href' => route('team.image-scanning'), 'active' => $request->is('team/image-scanning')],
                    ['label' => 'Admin View', 'icon' => 'admin', 'href' => route('team.admin-view'), 'active' => $request->is('team/admin'), 'visible' => isInstanceAdmin()],
                    ['label' => 'Danger Zone', 'icon' => 'danger', 'href' => route('team.danger-zone'), 'active' => $request->is('team/danger'), 'visible' => $user->can('delete', $team), 'sectionStart' => true],
                ]],
                ['label' => 'Notifications', 'icon' => 'notifications', 'visible' => $teamWide, 'children' => [
                    ['label' => 'Email', 'icon' => 'mail', 'href' => route('notifications.email'), 'active' => $request->is('notifications/email')],
                    ['label' => 'Discord', 'brandIcon' => 'discord', 'href' => route('notifications.discord'), 'active' => $request->is('notifications/discord')],
                    ['label' => 'Telegram', 'brandIcon' => 'telegram', 'href' => route('notifications.telegram'), 'active' => $request->is('notifications/telegram')],
                    ['label' => 'Slack', 'brandIcon' => 'slack', 'href' => route('notifications.slack'), 'active' => $request->is('notifications/slack')],
                    ['label' => 'Pushover', 'brandIcon' => 'pushover', 'href' => route('notifications.pushover'), 'active' => $request->is('notifications/pushover')],
                    ['label' => 'Ntfy', 'brandIcon' => 'ntfy-mono', 'href' => route('notifications.ntfy'), 'active' => $request->is('notifications/ntfy')],
                    ['label' => 'Gotify', 'brandIcon' => 'gotify', 'href' => route('notifications.gotify'), 'active' => $request->is('notifications/gotify')],
                    ['label' => 'Webhook', 'icon' => 'destinations', 'href' => route('notifications.webhook'), 'active' => $request->is('notifications/webhook')],
                ]],
                ['label' => 'Keys & Tokens', 'icon' => 'keys', 'children' => [
                    ['label' => 'Private Keys', 'icon' => 'keys', 'href' => route('security.private-key.index'), 'active' => $request->is('security/private-key*'), 'visible' => $teamWide, 'warning' => $teamWide && PrivateKey::teamHasWeakKeys($team->id)],
                    ['label' => 'API Tokens', 'icon' => 'code', 'href' => route('security.api-tokens'), 'active' => $request->is('security/api-tokens')],
                    ['label' => 'Cloud Tokens', 'icon' => 'cloud', 'href' => route('security.cloud-tokens'), 'active' => $request->is('security/cloud-tokens*'), 'sectionStart' => true, 'visible' => $teamWide && $user->can('viewAny', CloudProviderToken::class)],
                    ['label' => 'Integration Tokens', 'icon' => 'network', 'href' => route('security.integration-tokens'), 'active' => $request->is('security/integration-tokens'), 'visible' => $teamWide && $user->can('viewAny', IntegrationToken::class)],
                    ['label' => 'Registry Credentials', 'icon' => 'keys', 'href' => route('security.registry-credentials'), 'active' => $request->is('security/registry-credentials'), 'visible' => $teamWide && nodesEnabled() && $user->can('viewAny', RegistryCredential::class)],
                    ['label' => 'Cloud-Init Scripts', 'icon' => 'file-content', 'href' => route('security.cloud-init-scripts'), 'active' => $request->is('security/cloud-init-scripts*'), 'sectionStart' => true, 'visible' => $teamWide && $user->can('viewAny', CloudInitScript::class)],
                ]],
                ['label' => 'Subscription', 'icon' => 'subscription', 'href' => isCloud() ? route('subscription.show') : '', 'active' => $request->is('subscription*'), 'visible' => $teamWide && isCloud() && $user->isAdmin()],
                ['label' => 'Tags', 'icon' => 'tags', 'href' => route('tags.show'), 'active' => $request->is('tags*', 'canvas/tags'), 'visible' => $teamWide],
                ['label' => 'Settings', 'icon' => 'settings', 'visible' => $teamWide && isInstanceAdmin(), 'children' => [
                    ['label' => 'General', 'icon' => 'settings', 'href' => route('settings.index'), 'active' => $request->is('settings')],
                    ['label' => 'Advanced', 'icon' => 'grid', 'href' => route('settings.advanced'), 'active' => $request->is('settings/advanced')],
                    ['label' => 'Updates', 'icon' => 'refresh3', 'href' => route('settings.updates'), 'active' => $request->is('settings/updates'), 'warning' => $teamWide && isInstanceAdmin() && InstancePostgres::current()?->needsUpgrade()],
                    ['label' => 'Image Scanning', 'icon' => 'shield-alert', 'href' => route('settings.image-scanning'), 'active' => $request->is('settings/image-scanning')],
                    ['label' => 'Authentication', 'icon' => 'keys', 'href' => route('settings.oauth'), 'active' => $request->is('settings/oauth*'), 'sectionStart' => true],
                    ['label' => 'Email', 'icon' => 'mail', 'href' => route('settings.email'), 'active' => $request->is('settings/email*')],
                    ['label' => 'Backup', 'icon' => 'database', 'href' => route('settings.backup'), 'active' => $request->is('settings/backup')],
                    ['label' => 'Cluster trust', 'icon' => 'shield-star', 'href' => route('settings.node-trust'), 'active' => $request->is('settings/cluster-trust'), 'visible' => nodesEnabled()],
                ]],
            ],
        ];

        return collect($sections)
            ->map(fn (array $items) => collect($items)
                ->filter(fn (array $item): bool => (bool) ($item['visible'] ?? true))
                ->map(function (array $item): array {
                    if (! isset($item['children'])) {
                        return $item;
                    }
                    $children = array_values(array_filter($item['children'], fn (array $child): bool => (bool) ($child['visible'] ?? true)));

                    return [...$item, 'children' => $children, 'href' => $children[0]['href'] ?? null, 'active' => collect($children)->contains('active', true), 'warning' => collect($children)->contains('warning', true)];
                })
                // A parent whose children are all hidden has nothing to open.
                ->reject(fn (array $item): bool => isset($item['children']) && $item['children'] === [])
                ->values()
                ->all())
            ->reject(fn (array $items): bool => $items === [])
            ->all();
    }

    /**
     * The label of the parent entry whose submenu holds the current page.
     */
    public function activeSubmenu(): ?string
    {
        foreach ($this->sections as $items) {
            foreach ($items as $item) {
                if (isset($item['children']) && $item['active']) {
                    return $item['label'];
                }
            }
        }

        return null;
    }

    /**
     * The shape of the `nav` Inertia prop. It has no `navigate`: that flag is for the Blade navbar only (a full load
     * of the Livewire terminal). The Svelte terminal closes its session when its page unmounts, so every item opens
     * with an Inertia visit.
     *
     * @return array{showWorkspace: bool, sections: list<array{label: string, items: list<array<string, mixed>>}>, activeSubmenu: string|null, admin: array<string, mixed>|null, subscription: array<string, mixed>|null}
     */
    public function toArray(): array
    {
        $item = fn (array $item): array => array_filter([
            'label' => $item['label'],
            'icon' => $item['icon'] ?? null,
            'brandIconUrl' => isset($item['brandIcon']) ? asset('svgs/'.$item['brandIcon'].'.svg') : null,
            'href' => $item['href'] ?? null,
            'active' => (bool) ($item['active'] ?? false),
            'warning' => (bool) ($item['warning'] ?? false),
            'experimental' => (bool) ($item['experimental'] ?? false),
            'sectionStart' => (bool) ($item['sectionStart'] ?? false),
            'experimental' => (bool) ($item['experimental'] ?? false),
        ], fn ($value): bool => $value !== null);

        $sections = [];
        foreach ($this->sections as $label => $items) {
            $sections[] = [
                'label' => $label,
                'items' => array_map(fn (array $entry): array => isset($entry['children'])
                    ? [...$item($entry), 'children' => array_map($item, $entry['children'])]
                    : $item($entry), $items),
            ];
        }

        return [
            'showWorkspace' => $this->showWorkspace,
            'sections' => $sections,
            'activeSubmenu' => $this->activeSubmenu(),
            'admin' => $this->admin,
            'subscription' => $this->subscription,
        ];
    }
}
