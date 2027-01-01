<?php

namespace App\Actions\Search;

use App\Models\Application;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\Environment;
use App\Models\IntegrationToken;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Support\ClusterSearchItems;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The items that the global search (command palette) searches in the browser: the pages the user can open and
 * the resources of the session team. The Livewire palette (Livewire\GlobalSearch) and its Svelte version
 * (Web\SearchController) use this action. The resources of the team are cached for 5 minutes per team;
 * App\Traits\ClearsGlobalSearchCache clears the cache when a searchable field changes.
 */
class BuildSearchIndex
{
    use AsAction;

    public static function cacheKey(int $teamId): string
    {
        return 'global_search_items_'.$teamId;
    }

    public static function clearTeamCache(int $teamId): void
    {
        Cache::forget(self::cacheKey($teamId));
    }

    /**
     * @return list<array<string, mixed>>
     */
    public function handle(User $user): array
    {
        $team = $user->currentTeam();
        $teamWide = app(AccessResolver::class)->coversWholeTeam($user, $team->id);

        // The team cache holds every resource of the team, so members limited to some projects
        // never read or write it. Their index is built from the queries the access grants filter.
        $resources = $teamWide
            ? Cache::remember(self::cacheKey($team->id), 300, fn () => $this->searchableResources(includeServers: true))
            : $this->searchableResources(includeServers: false);

        $resources = ClusterSearchItems::visibleTo($resources, $user, $team->id);

        // Navigation depends on the user's permissions, so it is not part of the team-wide cache
        return $this->navigationItems($user, $teamWide)->merge($resources)->values()->all();
    }

    /**
     * @return list<array<string, mixed>>
     */
    private function searchableResources(bool $includeServers): array
    {
        $items = collect();

        // Get all applications
        $applications = Application::ownedByCurrentTeam()
            ->with(['environment.project', 'previews:id,application_id,pull_request_id', 'settings'])
            ->get()
            ->map(function ($app) {
                // For regular applications
                $fqdns = collect($app->publicUrls());

                // For docker compose based applications
                if ($app->build_pack === 'dockercompose' && $app->docker_compose_domains) {
                    try {
                        $composeDomains = json_decode($app->docker_compose_domains, true);
                        if (is_array($composeDomains)) {
                            foreach ($composeDomains as $serviceName => $domains) {
                                if (is_array($domains)) {
                                    $fqdns = $fqdns->merge($domains);
                                }
                            }
                        }
                    } catch (\Exception $e) {
                        // Ignore JSON parsing errors
                    }
                }

                $fqdnsString = $fqdns->implode(' ');

                // Add PR search terms if preview is enabled
                $prSearchTerms = '';
                if ($app->preview_enabled ?? false) {
                    $prIds = collect($app->previews ?? [])
                        ->pluck('pull_request_id')
                        ->map(fn ($id) => "pr-{$id} pr{$id} {$id}")
                        ->implode(' ');
                    $prSearchTerms = $prIds;
                }

                return [
                    'id' => $app->id,
                    'name' => $app->name,
                    'type' => 'application',
                    'uuid' => $app->uuid,
                    'description' => $app->description,
                    'link' => $app->link(),
                    'project' => $app->environment->project->name ?? null,
                    'environment' => $app->environment->name ?? null,
                    'fqdns' => $fqdns->take(2)->implode(', '), // Show first 2 FQDNs in UI
                    'search_text' => strtolower($app->name.' '.$app->description.' '.$fqdnsString.' '.$app->uuid.' '.$prSearchTerms.' application applications app apps'),
                ];
            });

        // Get all services
        $services = Service::ownedByCurrentTeam()
            ->with(['environment.project', 'applications', 'databases'])
            ->get()
            ->map(function ($service) {
                // Collect all FQDNs from service applications
                $fqdns = collect([]);
                foreach ($service->applications as $app) {
                    if ($app->fqdn) {
                        $appFqdns = collect(explode(',', $app->fqdn))->map(fn ($fqdn) => trim($fqdn));
                        $fqdns = $fqdns->merge($appFqdns);
                    }
                }
                $fqdnsString = $fqdns->implode(' ');

                // Collect service component names for container search
                $serviceAppNames = collect($service->applications ?? [])->pluck('name')->implode(' ');
                $serviceDbNames = collect($service->databases ?? [])->pluck('name')->implode(' ');

                return [
                    'id' => $service->id,
                    'name' => $service->name,
                    'type' => 'service',
                    'uuid' => $service->uuid,
                    'description' => $service->description,
                    'link' => $service->link(),
                    'project' => $service->environment->project->name ?? null,
                    'environment' => $service->environment->name ?? null,
                    'fqdns' => $fqdns->take(2)->implode(', '), // Show first 2 FQDNs in UI
                    'search_text' => strtolower($service->name.' '.$service->description.' '.$fqdnsString.' '.$service->uuid.' '.$serviceAppNames.' '.$serviceDbNames.' service services'),
                ];
            });

        // Get all standalone databases
        $databases = collect();

        // PostgreSQL
        $databases = $databases->merge(
            StandalonePostgresql::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'postgresql',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' postgresql '.$db->description.' database databases db'),
                    ];
                })
        );

        // MySQL
        $databases = $databases->merge(
            StandaloneMysql::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'mysql',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' mysql '.$db->description.' database databases db'),
                    ];
                })
        );

        // MariaDB
        $databases = $databases->merge(
            StandaloneMariadb::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'mariadb',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' mariadb '.$db->description.' database databases db'),
                    ];
                })
        );

        // MongoDB
        $databases = $databases->merge(
            StandaloneMongodb::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'mongodb',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' mongodb '.$db->description.' database databases db'),
                    ];
                })
        );

        // Redis
        $databases = $databases->merge(
            StandaloneRedis::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'redis',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' redis valkey '.$db->description.' database databases db'),
                    ];
                })
        );

        // KeyDB
        $databases = $databases->merge(
            StandaloneKeydb::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'keydb',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' keydb '.$db->description.' database databases db'),
                    ];
                })
        );

        // Dragonfly
        $databases = $databases->merge(
            StandaloneDragonfly::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'dragonfly',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' dragonfly '.$db->description.' database databases db'),
                    ];
                })
        );

        // Clickhouse
        $databases = $databases->merge(
            StandaloneClickhouse::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'clickhouse',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' clickhouse '.$db->description.' database databases db'),
                    ];
                })
        );

        // InfluxDB
        $databases = $databases->merge(
            StandaloneInfluxdb::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'influxdb',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' influxdb '.$db->description.' database databases db'),
                    ];
                })
        );

        // SQLite
        $databases = $databases->merge(
            StandaloneSqlite::ownedByCurrentTeam()
                ->with(['environment.project'])
                ->get()
                ->map(function ($db) {
                    return [
                        'id' => $db->id,
                        'name' => $db->name,
                        'type' => 'database',
                        'subtype' => 'sqlite',
                        'uuid' => $db->uuid,
                        'description' => $db->description,
                        'link' => $db->link(),
                        'project' => $db->environment->project->name ?? null,
                        'environment' => $db->environment->name ?? null,
                        'search_text' => strtolower($db->name.' '.$db->uuid.' sqlite '.$db->description.' database databases db'),
                    ];
                })
        );

        // Get all servers
        $servers = ($includeServers ? Server::ownedByCurrentTeam()->get() : collect())
            ->map(function ($server) {
                return [
                    'id' => $server->id,
                    'name' => $server->name,
                    'type' => 'server',
                    'uuid' => $server->uuid,
                    'description' => $server->description,
                    'link' => $server->url(),
                    'project' => null,
                    'environment' => null,
                    'search_text' => strtolower($server->name.' '.$server->ip.' '.$server->description.' server servers'),
                ];
            });
        // Get all projects
        $projects = Project::ownedByCurrentTeam()
            ->withCount(['environments', 'applications', 'services'])
            ->get()
            ->map(function ($project) {
                $resourceCount = $project->applications_count + $project->services_count;
                $resourceSummary = $resourceCount > 0
                    ? "{$resourceCount} resource".($resourceCount !== 1 ? 's' : '')
                    : 'No resources';

                return [
                    'id' => $project->id,
                    'name' => $project->name,
                    'type' => 'project',
                    'uuid' => $project->uuid,
                    'description' => $project->description,
                    'link' => $project->navigateTo(),
                    'project' => null,
                    'environment' => null,
                    'resource_count' => $resourceSummary,
                    'environment_count' => $project->environments_count,
                    'search_text' => strtolower($project->name.' '.$project->description.' project projects'),
                ];
            });

        // Get all environments
        $environments = Environment::ownedByCurrentTeam()
            ->with('project')
            ->withCount(['applications', 'services'])
            ->get()
            ->map(function ($environment) {
                $resourceCount = $environment->applications_count + $environment->services_count;
                $resourceSummary = $resourceCount > 0
                    ? "{$resourceCount} resource".($resourceCount !== 1 ? 's' : '')
                    : 'No resources';

                // Build description with project context
                $descriptionParts = [];
                if ($environment->project) {
                    $descriptionParts[] = "Project: {$environment->project->name}";
                }
                if ($environment->description) {
                    $descriptionParts[] = $environment->description;
                }
                if (empty($descriptionParts)) {
                    $descriptionParts[] = $resourceSummary;
                }

                return [
                    'id' => $environment->id,
                    'name' => $environment->name,
                    'type' => 'environment',
                    'uuid' => $environment->uuid,
                    'description' => implode(' • ', $descriptionParts),
                    'link' => route('project.resource.index', [
                        'project_uuid' => $environment->project->uuid,
                        'environment_uuid' => $environment->uuid,
                    ]),
                    'project' => $environment->project->name ?? null,
                    'environment' => null,
                    'resource_count' => $resourceSummary,
                    'search_text' => strtolower($environment->name.' '.$environment->description.' '.$environment->project->name.' environment'),
                ];
            });

        // Merge all collections
        $items = $items->merge($applications)
            ->merge($services)
            ->merge($databases)
            ->merge($servers)
            ->merge($projects)
            ->merge($environments);

        if (nodesEnabled()) {
            $items = $items->merge(ClusterSearchItems::resources(auth()->user()->currentTeam()->id, includeClusters: $includeServers));
        }

        return $items->toArray();
    }

    private function navigationItems(User $user, bool $teamWide): Collection
    {
        $team = $user->currentTeam();

        // Add navigation routes
        $navigation = collect([
            [
                'name' => 'Dashboard',
                'type' => 'navigation',
                'description' => 'Go to main dashboard',
                'link' => route('dashboard'),
                'search_text' => 'dashboard home main overview',
            ],
            [
                'name' => 'Servers',
                'type' => 'navigation',
                'description' => nodesEnabled() ? 'View all servers and clusters' : 'View all servers',
                'link' => route('server.index'),
                'search_text' => 'servers all list view'.(nodesEnabled() ? ' clusters cluster servers nodes' : ''),
            ],
            [
                'name' => 'Projects',
                'type' => 'navigation',
                'description' => 'View all projects',
                'link' => route('project.index'),
                'search_text' => 'projects all list view',
            ],
            [
                'name' => 'Destinations',
                'type' => 'navigation',
                'description' => 'View all destinations',
                'link' => route('destination.index'),
                'search_text' => 'destinations docker networks',
            ],
            [
                'name' => 'Keys & Tokens',
                'type' => 'navigation',
                'description' => 'Manage private keys and API tokens',
                'link' => route('security.private-key.index'),
                'search_text' => 'security private keys ssh api tokens cloud-init scripts',
            ],
            $user->can('viewAny', CloudInitScript::class) ? [
                'name' => 'Cloud-Init Scripts',
                'type' => 'navigation',
                'description' => 'Manage reusable cloud-init scripts',
                'link' => route('security.cloud-init-scripts'),
                'search_text' => 'cloud-init scripts cloud init cloudinit initialization startup server setup',
            ] : null,
            [
                'name' => 'Sources',
                'type' => 'navigation',
                'description' => 'Manage GitHub apps and Git sources',
                'link' => route('source.all'),
                'search_text' => 'sources github apps git repositories',
            ],
            [
                'name' => 'Storages',
                'type' => 'navigation',
                'description' => 'Manage S3 storage for backups',
                'link' => route('storage.index'),
                'search_text' => 'storages s3 backups',
            ],
            [
                'name' => 'Shared Variables',
                'type' => 'navigation',
                'description' => 'View all shared variables',
                'link' => route('shared-variables.index'),
                'search_text' => 'shared variables environment all',
            ],
            [
                'name' => 'Team Shared Variables',
                'type' => 'navigation',
                'description' => 'Manage team-wide shared variables',
                'link' => route('shared-variables.team.index'),
                'search_text' => 'shared variables team environment',
            ],
            [
                'name' => 'Project Shared Variables',
                'type' => 'navigation',
                'description' => 'Manage project shared variables',
                'link' => route('shared-variables.project.index'),
                'search_text' => 'shared variables project environment',
            ],
            [
                'name' => 'Environment Shared Variables',
                'type' => 'navigation',
                'description' => 'Manage environment shared variables',
                'link' => route('shared-variables.environment.index'),
                'search_text' => 'shared variables environment',
            ],
            [
                'name' => 'Tags',
                'type' => 'navigation',
                'description' => 'View resources by tags',
                'link' => route('tags.show'),
                'search_text' => 'tags labels organize',
            ],
            $user->can('canAccessTerminal') ? [
                'name' => 'Terminal',
                'type' => 'navigation',
                'description' => 'Access server terminal',
                'link' => route('terminal'),
                'search_text' => 'terminal ssh console shell command line',
            ] : null,
            [
                'name' => 'Profile',
                'type' => 'navigation',
                'description' => 'Manage your profile and preferences',
                'link' => route('profile'),
                'search_text' => 'profile account user settings preferences',
            ],
            [
                'name' => 'Team',
                'type' => 'navigation',
                'description' => 'Manage team members and settings',
                'link' => route('team.index'),
                'search_text' => 'team settings members users invitations',
            ],
            [
                'name' => 'Notifications',
                'type' => 'navigation',
                'description' => 'Configure email, Discord, Telegram notifications',
                'link' => route('notifications.email'),
                'search_text' => 'notifications alerts email discord telegram slack pushover ntfy gotify',
            ],
            [
                'name' => 'Analytics',
                'type' => 'navigation',
                'description' => 'View traffic analytics for your servers',
                'link' => route('analytics'),
                'search_text' => 'analytics traffic requests visitors metrics',
            ],
            $user->isAdmin() ? [
                'name' => 'Registries',
                'type' => 'navigation',
                'description' => 'Manage Docker registry credentials',
                'link' => route('registries.index'),
                'search_text' => 'registries docker registry credentials login private images',
            ] : null,
            [
                'name' => 'Server Shared Variables',
                'type' => 'navigation',
                'description' => 'Manage server shared variables',
                'link' => route('shared-variables.server.index'),
                'search_text' => 'shared variables server environment',
            ],
            [
                'name' => 'Team Members',
                'type' => 'navigation',
                'description' => 'Manage team members and invitations',
                'link' => route('team.member.index'),
                'search_text' => 'team members users invitations invite roles',
            ],
            $user->isAdminOfTeam($team->id) ? [
                'name' => 'Team Audit Log',
                'type' => 'navigation',
                'description' => 'View team activity history',
                'link' => route('team.audit-log'),
                'search_text' => 'team audit log activity history events',
            ] : null,
            [
                'name' => 'Vulnerabilities',
                'type' => 'navigation',
                'description' => 'What each resource of your team needs, from its last image scan',
                'link' => route('vulnerabilities'),
                'search_text' => 'vulnerabilities cve ghsa image scanning fixable packages security',
            ],
            [
                'name' => 'Team Image Scanning',
                'type' => 'navigation',
                'description' => 'Scan rules and ignored vulnerabilities of the team',
                'link' => route('team.image-scanning'),
                'search_text' => 'team image scanning vulnerabilities cve scan rules alert block deploys ignored security',
            ],
            isInstanceAdmin() ? [
                'name' => 'Team Admin View',
                'type' => 'navigation',
                'description' => 'Manage all users of this instance',
                'link' => route('team.admin-view'),
                'search_text' => 'team admin view users instance delete',
            ] : null,
            $user->can('delete', $team) ? [
                'name' => 'Team Danger Zone',
                'type' => 'navigation',
                'description' => 'Delete this team',
                'link' => route('team.danger-zone'),
                'search_text' => 'team danger zone delete remove',
            ] : null,
            [
                'name' => 'API Tokens',
                'type' => 'navigation',
                'description' => 'Manage API tokens',
                'link' => route('security.api-tokens'),
                'search_text' => 'security api tokens personal access token',
            ],
            $user->can('viewAny', CloudProviderToken::class) ? [
                'name' => 'Cloud Tokens',
                'type' => 'navigation',
                'description' => 'Manage cloud provider tokens',
                'link' => route('security.cloud-tokens'),
                'search_text' => 'security cloud provider tokens hetzner digitalocean',
            ] : null,
            $user->can('viewAny', IntegrationToken::class) ? [
                'name' => 'Integration Tokens',
                'type' => 'navigation',
                'description' => 'Manage integration tokens',
                'link' => route('security.integration-tokens'),
                'search_text' => 'security integration tokens',
            ] : null,
            [
                'name' => 'Discord Notifications',
                'type' => 'navigation',
                'description' => 'Configure Discord notifications',
                'link' => route('notifications.discord'),
                'search_text' => 'notifications alerts discord webhook',
            ],
            [
                'name' => 'Telegram Notifications',
                'type' => 'navigation',
                'description' => 'Configure Telegram notifications',
                'link' => route('notifications.telegram'),
                'search_text' => 'notifications alerts telegram bot',
            ],
            [
                'name' => 'Slack Notifications',
                'type' => 'navigation',
                'description' => 'Configure Slack notifications',
                'link' => route('notifications.slack'),
                'search_text' => 'notifications alerts slack webhook',
            ],
            [
                'name' => 'Pushover Notifications',
                'type' => 'navigation',
                'description' => 'Configure Pushover notifications',
                'link' => route('notifications.pushover'),
                'search_text' => 'notifications alerts pushover',
            ],
            [
                'name' => 'Ntfy Notifications',
                'type' => 'navigation',
                'description' => 'Configure Ntfy notifications',
                'link' => route('notifications.ntfy'),
                'search_text' => 'notifications alerts ntfy push',
            ],
            [
                'name' => 'Gotify Notifications',
                'type' => 'navigation',
                'description' => 'Configure Gotify notifications',
                'link' => route('notifications.gotify'),
                'search_text' => 'notifications alerts gotify push',
            ],
            [
                'name' => 'Webhook Notifications',
                'type' => 'navigation',
                'description' => 'Configure webhook notifications',
                'link' => route('notifications.webhook'),
                'search_text' => 'notifications alerts webhook http',
            ],
            [
                'name' => 'Appearance',
                'type' => 'navigation',
                'description' => 'Change theme and display preferences',
                'link' => route('profile.appearance'),
                'search_text' => 'profile appearance theme dark light mode preferences',
            ],
            isCloud() && $user->isAdmin() ? [
                'name' => 'Subscription',
                'type' => 'navigation',
                'description' => 'Manage your subscription and billing',
                'link' => route('subscription.show'),
                'search_text' => 'subscription billing plan payment invoices',
            ] : null,
        ])->filter();

        // Add instance settings only for self-hosted and root team
        if (! isCloud() && $team->id === 0) {
            $navigation->push(
                [
                    'name' => 'Settings',
                    'type' => 'navigation',
                    'description' => 'Instance settings and configuration',
                    'link' => route('settings.index'),
                    'search_text' => 'settings general configuration instance url domain name timezone public ip https redirect',
                ],
                [
                    'name' => 'Advanced Settings',
                    'type' => 'navigation',
                    'description' => 'Registration, API access, MCP server, DNS validation and telemetry',
                    'link' => route('settings.advanced'),
                    'search_text' => 'settings advanced registration api access allowed ips mcp server dns validation custom dns domain connect confirmation telemetry sponsorship cdn',
                ],
                [
                    'name' => 'Update Settings',
                    'type' => 'navigation',
                    'description' => 'Configure Coolify auto updates',
                    'link' => route('settings.updates'),
                    'search_text' => 'settings updates auto update upgrade version frequency postgresql postgres database',
                ],
                [
                    'name' => 'Image Scanning Settings',
                    'type' => 'navigation',
                    'description' => 'Allow image scanning, the vulnerability database, and default scan rules',
                    'link' => route('settings.image-scanning'),
                    'search_text' => 'settings image scanning vulnerabilities cve scan rules grype database mirror alert block deploys security',
                ],
                [
                    'name' => 'Instance Backup',
                    'type' => 'navigation',
                    'description' => 'Back up the Coolify instance database',
                    'link' => route('settings.backup'),
                    'search_text' => 'settings instance backup coolify database restore',
                ],
                [
                    'name' => 'Instance Email',
                    'type' => 'navigation',
                    'description' => 'Configure SMTP or Resend for system emails',
                    'link' => route('settings.email'),
                    'search_text' => 'settings instance email smtp resend transactional mail',
                ],
                [
                    'name' => 'Authentication',
                    'type' => 'navigation',
                    'description' => 'Configure OAuth login providers',
                    'link' => route('settings.oauth'),
                    'search_text' => 'settings authentication oauth sso login providers github google gitlab azure',
                ],
            );
        }

        if (! $teamWide) {
            $projectPages = [
                route('dashboard'),
                route('project.index'),
                route('shared-variables.project.index'),
                route('shared-variables.environment.index'),
                route('profile'),
                route('profile.appearance'),
                route('security.api-tokens'),
                route('vulnerabilities'),
            ];
            $navigation = $navigation->whereIn('link', $projectPages)->values();
        }

        return $navigation;
    }
}
