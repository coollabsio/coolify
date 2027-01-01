<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\DockerCleanupExecution;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\EnvironmentVariable;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\LocalPersistentVolume;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeCluster;
use App\Models\NodeContainer;
use App\Models\NodeFirewallRule;
use App\Models\NodeOperation;
use App\Models\NodePublishedPort;
use App\Models\NodeStack;
use App\Models\NodeVolume;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ProxyConfigurationVersion;
use App\Models\RegistryCredential;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\SecretManagerLink;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandalonePostgresql;
use App\Models\Star;
use App\Models\Tag;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\TrustedPublisher;
use App\Models\User;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\UploadedFile;
use Illuminate\Routing\Route;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Mail;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Str;
use Illuminate\Testing\TestResponse;

/*
 * Guard for the Svelte UI routes: every route of a controller in App\Http\Controllers\Web (except the pages of
 * Route::ui) is sent, with the fixture records of team "main" in its parameters, by two actors:
 *   member      a read-only member of "main" (no grants), session team "main"
 *   other_team  the owner of another team, session team = that team
 * The request must be refused: 401, 403, 404, a redirect to /login or the dashboard, or the message of a refused
 * authorization; and it changes no row, dispatches no job, runs no process, and sends no HTTP request or mail.
 * A route that names no record (a team page, the profile, ...) acts on the session team of other_team: there only
 * the records of "main" must stay unchanged and unseen. A new route without an authorization check fails here.
 * sweepAllowed() lists the routes that these actors may use, each with its reason; sweepBodies() gives a valid body
 * to the routes that validate before they authorize. SWEEP_LOG=<file> appends one line per cell.
 *
 * Nodes are on, and sweepAddClusterRecords() adds the cluster (v5) records. While Nodes are off, each cluster route is
 * a 404 for everyone, which counts as refused, so "opens the cluster routes for an owner of the team" checks that a
 * refusal comes from the access rules.
 */

uses(RefreshDatabase::class);

/**
 * Routes that an actor may use, derived from the access rules, with the reason. Key: route name, optionally with
 * one fixed route parameter as `name[parameter=value]`. An allowed request does not need a refusal, but it must not
 * change records of team main (unless listed in sweepAllowedWrites()), the other_team actor must not see them, and no
 * actor sees a secret value.
 *
 * @return array<string, array<string, string>>
 */
function sweepAllowed(): array
{
    $allowed = [];
    $allow = function (string $actor, string $reason, array $routes) use (&$allowed): void {
        foreach ($routes as $route) {
            $allowed[$route][$actor] = $reason;
        }
    };

    $allow('member', 'own account: profile, interface, stars, list views, What\'s new, feedback, team switch, new own team', [
        'profile.update', 'profile.avatar.store', 'profile.avatar.destroy', 'profile.email.request', 'profile.email.verify', 'profile.email.resend',
        'profile.email.cancel', 'profile.password.update', 'profile.two-factor', 'profile.passkeys.registered', 'profile.destroy', 'profile.appearance.interface',
        'dashboard.stars.destroy', 'dashboard.stars.reorder', 'resource.layout.star', 'server.layout.star', 'shell.list-view', 'shell.feedback',
        'shell.whats-new.index', 'shell.whats-new.read', 'shell.whats-new.read-all', 'shell.whats-new.fetch', 'shell.whats-new.announcement.dismiss', 'shell.search.index', 'shell.search.team',
        'shell.team.switch', 'team.select.store', 'security.api-tokens.store', 'security.api-tokens.publishers.store',
    ]);
    $allow('member', 'read: a member has team-wide read (the view policy), like the Livewire page; secrets stay hidden', [
        'analytics.data', 'backups.data', 'dashboard.traffic', 'metrics.data', 'usage.live', 'vulnerabilities.data', 'shell.deployments', 'project.resource.index.rows',
        'database.backups.executions', 'database.import.state', 'database.import.command', 'image-scan.vulnerabilities.show', 'image-scan.vulnerabilities.packages', 'image-scan.settings.show',
        'project.application.general.internal-hostname', 'project.application.vulnerabilities.post-quantum', 'project.application.rollback.images', 'project.application.scheduled-tasks.executions',
        'project.service.scheduled-tasks.executions', 'project.service.template.seed', 'resource.deployments.history', 'resource.deployments.state', 'resource.deployments.export',
        'resource.domains.poll', 'resource.insights.analytics', 'resource.insights.metrics', 'resource.layout.status', 'resource.layout.check',
        'resource.layout.action[action=checked]', 'resource.layout.action[action=reopen]', 'resource.layout.action[action=restart-plan]',
        'resource.logs.targets', 'resource.logs.timestamps', 'resource.volume-backups.executions', 'resource.volume-backups.service-executions',
        'security.private-key.editor', 'server.address', 'server.dashboard-metrics', 'server.metrics.data', 'server.layout.status', 'server.docker-cleanup.executions',
        'server.docker-cleanup.download', 'server.docker-images.list', 'server.github-runners.executions', 'server.github-runners.sysbox',
        'server.proxy.configuration', 'server.proxy.certificates.load', 'server.proxy.dynamic-confs.list', 'server.resources.unmanaged',
        'server.show.provider-status', 'server.transfer-finish.refresh', 'shared-variables.variable.values', 'shared-variables.variable.copy',
        'source.gitlab.redirect-uri', 'source.gitea.redirect-uri', 'source.gitlab.test-connection', 'source.gitea.test-connection',
        'tags.resources', 'tags.deployments',
        'node.activity.list', 'node.metrics.data', 'resource.cluster-metrics', 'resource.layout.section', 'project.cluster-application.scheduled-tasks.executions',
    ]);
    $allow('member', 'a cluster application has no secret manager source, so the list of key names is always empty', ['project.cluster-application.environment-variables.vault-keys']);
    $allow('member', 'refused without a refusal status, like Livewire: no value, no log lines, or no server that the member can update', [
        'project.application.environment-variables.hardcoded-copy', 'project.database.environment-variables.hardcoded-copy',
        'project.service.environment-variables.hardcoded-copy', 'project.cluster-application.environment-variables.hardcoded-copy',
        'project.application.environment-variables.values', 'project.database.environment-variables.values',
        'project.service.environment-variables.values', 'project.cluster-application.environment-variables.values',
        'project.application.environment-variables.copy', 'project.database.environment-variables.copy',
        'project.service.environment-variables.copy', 'project.cluster-application.environment-variables.copy',
        'project.database.general.proxy-logs', 'project.database.general.proxy-logs.copy',
        'project.database.general.proxy-logs.download', 'team.member.invitation.revoke', 'metrics.enable',
    ]);
    foreach (['member', 'other_team'] as $actor) {
        $allow($actor, 'refused with the text "Unauthorized." or no log lines, like Livewire GetLogs', [
            'server.proxy-logs.logs', 'server.proxy-logs.copy', 'server.proxy-logs.download',
            'server.sentinel-logs.logs', 'server.sentinel-logs.copy', 'server.sentinel-logs.download',
        ]);
    }
    $allow('other_team', 'own stars only: the star of another user is not found, nothing changes', ['dashboard.stars.destroy']);

    return $allowed;
}

/**
 * Allowed routes that change records of team main, with the reason.
 *
 * @return array<string, array<string, string>>
 */
function sweepAllowedWrites(): array
{
    return [
        'security.api-tokens.store' => ['member' => 'a member creates own API tokens in the team, capped at the member role (Livewire ApiTokens::addNewToken)'],
        'security.api-tokens.publishers.store' => ['member' => 'a member creates own trusted publishers in the team, capped at the member role (Livewire ApiTokens::addTrustedPublisher)'],
        'resource.layout.action[action=checked]' => ['member' => 'Livewire Service\Heading::serviceChecked() needs view and stores the first configuration hash'],
    ];
}

/**
 * The entry of a sweep list for the route: by name, or by name with one fixed parameter.
 *
 * @param  array<string, array<string, string>>  $list
 * @param  array<string, string>  $fixed
 */
function sweepListed(array $list, string $routeKey, array $fixed, string $actor): ?string
{
    foreach ([$routeKey, ...array_map(fn (string $name, string $value) => "{$routeKey}[{$name}={$value}]", array_keys($fixed), $fixed)] as $key) {
        if (isset($list[$key][$actor])) {
            return $list[$key][$actor];
        }
    }

    return null;
}

/**
 * The bodies that reach authorization in routes that validate the input first. Key: route name.
 *
 * @param  array<string, mixed>  $world
 * @param  array<string, string>  $fixed
 * @return array<string, array<string, mixed>>
 */
function sweepBodies(array $world, string $actorName, array $fixed): array
{
    $scopeUuid = match ($fixed['scope_type'] ?? null) {
        'team' => $world['team']->id,
        'server', 'application', 'database', 'service' => $world[$fixed['scope_type']]->uuid,
        default => null,
    };
    $team = ['teamId' => $world['team']->id];
    // A new resource goes to a destination of the actor: the project and environment of team main are the target.
    $destination = $world["actor:{$actorName}"]['destination'] ?? $world['destination'];
    $clusterTarget = 'cluster:'.($world["actor:{$actorName}"]['cluster'] ?? $world['cluster'])->uuid;
    // The logs of a stack name one of its services.
    $loggedWorkload = $world[($fixed['type'] ?? null) === 'cluster-stack' ? 'stack_workload' : 'workload'];
    $gitOptions = ['isGitSubmodulesEnabled' => true, 'isGitLfsEnabled' => true, 'isGitShallowCloneEnabled' => true];
    $variable = ['key' => 'SWEEP_NEW', 'value' => 'new', 'is_multiline' => false, 'is_literal' => false, 'is_runtime' => true, 'is_buildtime' => true];
    $bodies = [
        'image-scan.vulnerabilities.ignore' => ['target' => 'CVE-2024-0001', 'kind' => 'cve', 'scope' => 'resource', 'expires' => 'never', 'reason' => 'sweep'],
        'image-scan.vulnerabilities.updateImage' => ['candidateRef' => 'nginx:1.27-alpine'],
        'image-scan.vulnerabilities.updateImages' => ['actionKey' => 'sweep'],
        'image-scan.vulnerabilities.removeOverride' => ['service' => 'web'],
        'subscription.delete-team' => ['password' => 'password'],
        'tags.resources.toggle' => ['uuid' => $world['application']->uuid],
        'storage.store' => [...$team, 'name' => 'Sweep new storage', 'type' => 's3', 'region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'sweep', 'endpoint' => 'https://s3.sweep.example.com'],
        'shared-variables.team.store' => $variable,
        'shared-variables.project.store' => $variable,
        'shared-variables.environment.store' => $variable,
        'shared-variables.server.store' => $variable,
        'shared-variables.team.canvas.store' => $variable,
        'shared-variables.project.canvas.store' => $variable,
        'shared-variables.environment.canvas.store' => $variable,
        'shared-variables.server.canvas.store' => $variable,
        'team.update' => [...$team, 'name' => 'Sweep renamed team', 'is_mcp_server_enabled' => false, 'is_build_server_fallback_enabled' => false, 'is_two_factor_required' => false, 'is_terminal_api_enabled' => false],
        'team.avatar.store' => $team,
        'team.avatar.destroy' => $team,
        'team.member.role' => [...$team, 'memberId' => $world['owner']->id, 'role' => 'member'],
        'team.member.remove' => [...$team, 'memberId' => $world['owner']->id],
        'team.member.access' => [...$team, 'memberId' => $world['owner']->id, 'grants' => []],
        'team.member.invitation-access' => [...$team, 'grants' => []],
        'team.member.invite' => [...$team, 'email' => 'invited@sweep.example.com', 'role' => 'admin', 'via' => 'link'],
        'team.member.invitation.revoke' => [...$team, 'invitationId' => $world['invitation']->id],
        'team.danger-zone.refresh' => $team,
        'team.danger-zone.delete' => [...$team, 'password' => 'password'],
        'terminal.connect' => ['target' => "server:{$world['server']->uuid}"],
        'project.resource.create.store' => ['type' => 'postgresql', 'destination' => $destination->uuid],
        'project.resource.create.choose' => ['type' => 'postgresql', 'server_id' => $destination->server_id, 'destination' => $destination->uuid],
        'project.resource.create.public' => ['repository_url' => 'https://github.com/coollabsio/coolify-examples'],
        'project.resource.create.scan' => ['flow' => 'private-deploy-key', 'repository_url' => 'git@github.com:coollabsio/coolify-examples.git', 'git_branch' => 'main', 'private_key_id' => $world['private_key']->id],
        'project.resource.create.repositories' => ['provider' => 'github', 'app_id' => $world['github_app']->id],
        'project.resource.create.branches' => ['provider' => 'github', 'app_id' => $world['github_app']->id, 'owner' => 'coollabsio', 'repository' => 'coolify-examples'],
        'project.resource.create.application' => ['flow' => 'docker-image', 'imageName' => 'nginx', 'imageTag' => 'alpine', 'destination' => $destination->uuid, 'deploymentTarget' => "destination:{$destination->uuid}"],
        'resource.logs.timestamps' => ['timestamps' => true],
        'resource.insights.metrics' => ['interval' => 5],
        'server.metrics.data' => ['interval' => 5],
        'registries.login' => ['selectedServers' => [$world['server']->uuid]],
        'server.create.manual.store' => ['name' => 'Sweep new server', 'ip' => '10.0.0.9', 'user' => 'root', 'port' => 22, 'private_key_id' => $world['private_key']->id, 'server_role' => 'server'],
        'server.create.private-key.store' => ['name' => 'Sweep new key', 'value' => $world['private_key']->private_key],
        'server.show.provider-search' => ['provider' => 'hetzner', 'token' => $world['cloud_token']->id],
        'server.show.provider-link' => ['provider' => 'hetzner', 'token' => $world['cloud_token']->id, 'id' => '1'],
        'server.swarm.update' => ['isSwarmManager' => true, 'isSwarmWorker' => false],
        'server.sentinel.command' => ['command' => 'restart'],
        'security.private-key.store' => ['name' => 'Sweep new key', 'value' => $world['private_key']->private_key],
        'security.private-key.rotate' => ['keyType' => 'ed25519'],
        'security.api-tokens.store' => [...$team, 'description' => 'Sweep new token', 'permissions' => ['read'], 'scopeMode' => 'team'],
        'security.api-tokens.publishers.store' => ['description' => 'Sweep new publisher', 'permissions' => ['read'], 'scopeMode' => 'team', 'issuerPreset' => 'github', 'audience' => 'https://coolify.example.com', 'subject' => 'repo:acme/shop:ref:refs/heads/main', 'tokenTtlMinutes' => 15],
        'project.application.advanced.save' => ['action' => 'instantSave'],
        'project.application.source.save' => ['action' => 'submit'],
        'project.application.preview-deployments.domains' => ['previewId' => 1, 'action' => 'add'],
        'image-scan.settings.show' => ['scope_uuid' => $scopeUuid],
        'image-scan.settings.update' => ['scope_uuid' => $scopeUuid, 'field' => 'gateMode', 'value' => 'off'],
        'image-scan.settings.remove-ignore' => ['scope_uuid' => $scopeUuid, 'uuid' => 'sweepignore00000000000001'],
        'node.workloads.actions' => ['revision' => $world['workload_revision']->uuid, 'workload' => $world['workload']->uuid, 'operation' => 'restart', 'name' => 'sweep', 'target' => $world['node']->uuid],
        'node.activity.retry' => ['operation' => $world['node_operation']->uuid],
        'node.metrics.data' => ['interval' => 5],
        'node.onboarding.image-storage' => ['imageStorage' => 'local'],
        'node-cluster.actions.servers.ingress' => ['enabled' => true],
        'node-cluster.actions.servers.builder' => ['enabled' => true],
        'project.resource.create.cluster.choose' => ['type' => 'redis', 'target' => $clusterTarget],
        'project.resource.create.cluster.store' => ['type' => 'redis', 'target' => $clusterTarget],
        'project.resource.create.cluster.application' => ['flow' => 'dockerfile', 'deploymentTarget' => $clusterTarget, 'dockerfile' => 'FROM nginx', 'name' => 'sweep-new'],
        'project.resource.create.cluster.repositories' => ['flow' => 'private-gh-app', 'source_id' => $world['github_app']->id],
        'project.resource.create.cluster.branches' => ['flow' => 'private-gh-app', 'source_id' => $world['github_app']->id, 'repository_id' => 1, 'owner' => 'coollabsio', 'repository' => 'coolify-examples'],
        'project.cluster-stack.general.git-options' => $gitOptions,
        'project.cluster-stack.general.failover' => ['isFailoverEnabled' => true],
        'project.cluster-stack.general.restart-service' => ['service' => $world['stack_workload']->uuid],
        'project.cluster-stack.storages.delete-volume' => ['volume' => $world['stack_volume']->uuid],
        'resource.cluster-metrics' => ['placement' => $world['node']->uuid, 'interval' => 5],
        'resource.layout.section' => ['path' => sweepClusterPagePath($world, $fixed['type'] ?? '')],
        'project.service.volume-backups.run-schedule' => ['type' => 'storage', 'uuid' => $world['service_volume_backup']->uuid],
    ];
    foreach (['read', 'copy', 'download'] as $action) {
        $bodies["resource.cluster-logs.{$action}"] = ['workload' => $loggedWorkload->uuid, 'node' => $world['node']->uuid, 'instance' => 1];
    }
    // A storage of a service belongs to one of its applications or databases (PersistentStorageSection::target()).
    foreach (['add-directory', 'add-file', 'add-host-file', 'add-volume', 'existing-volumes', 'file-convert', 'file-delete', 'file-load', 'file-save', 'file-settings', 'file-variable-path', 'volume-delete', 'volume-preview-suffix', 'volume-update', 'volume-usage'] as $action) {
        $bodies["project.service.persistent-storage.{$action}"] = ['target' => "application:{$world['service_application']->id}"];
    }
    foreach (['application', 'database', 'service', 'cluster-application'] as $type) {
        $bodies["project.{$type}.environment-variables.hardcoded-copy"] = ['key' => 'SWEEP_APPLICATION'];
        $bodies["project.{$type}.files.create"] = ['name' => 'sweep.txt', 'kind' => 'file'];
        $bodies["project.{$type}.files.chmod"] = ['name' => 'sweep.txt', 'mode' => '644'];
        $bodies["project.{$type}.files.rename"] = ['name' => 'sweep.txt', 'newName' => 'sweep2.txt'];
        foreach (['delete', 'read', 'download'] as $action) {
            $bodies["project.{$type}.files.{$action}"] = ['name' => 'sweep.txt'];
        }
        $bodies["project.{$type}.files.write"] = ['name' => 'sweep.txt', 'content' => 'sweep'];
        $bodies["project.{$type}.files.upload"] = ['upload' => UploadedFile::fake()->createWithContent('sweep.txt', 'sweep')];
        $bodies["project.{$type}.domains.update"] = ['domainKey' => str_repeat('a', 64), 'indexing' => 'allow', 'redirect' => 'both', 'originalRedirect' => 'both'];
        $bodies["project.{$type}.domains.regenerate"] = ['domainKey' => str_repeat('a', 64)];
        $bodies["project.{$type}.domains.remove"] = ['domainKey' => str_repeat('a', 64)];
        $bodies["project.{$type}.domains.setting"] = ['setting' => $type === 'service' ? 'forceHttpsRedirects' : 'isForceHttpsEnabled', 'enabled' => false, 'serviceApplicationId' => $world['service_application']->id];
        $bodies["project.{$type}.domains.dns.create"] = ['hostname' => 'app.sweep.example.com', 'zoneId' => 1];
        $bodies["project.{$type}.domains.dns.replace"] = ['hostname' => 'app.sweep.example.com', 'zoneId' => 1];
        $bodies["project.{$type}.domains.dns.finished"] = ['event' => ['status' => 'finished']];
    }

    return $bodies;
}

/**
 * Values of constrained route parameters that each give a different code path.
 *
 * @return array<string, list<string>>
 */
function sweepParameterVariants(Route $route): array
{
    $uri = $route->uri();
    $variants = [];
    foreach (['type', 'resource_type', 'kind', 'scope_type', 'channel', 'change', 'step'] as $name) {
        if (! str_contains($uri, '{'.$name.'}')) {
            continue;
        }
        if ($name === 'type' && str_starts_with($uri, 'servers/new/')) {
            $variants[$name] = ['hetzner'];

            continue;
        }
        $pattern = $route->wheres[$name] ?? null;
        $variants[$name] = $pattern !== null && preg_match('/^[\w|-]+$/', $pattern) ? explode('|', $pattern) : match ($name) {
            'type' => ['application', 'database', 'service'],
            default => throw new RuntimeException("No variants for {$name} in {$uri}"),
        };
    }
    if (str_contains($uri, '{action}')) {
        $pattern = $route->wheres['action'] ?? '';
        $variants['action'] = match (true) {
            preg_match('/^[\w|-]+$/', $pattern) === 1 => explode('|', $pattern),
            str_starts_with($uri, 'onboarding/') => ['explanation', 'skip', 'server-type', 'existing-private-key', 'private-key-type', 'private-key', 'server', 'validate', 'prerequisites-installed', 'check-again', 'existing-project', 'project', 'new-resource'],
            default => ['deploy', 'force-deploy-without-cache', 'restart', 'stop', 'load-compose', 'restart-plan', 'start', 'reopen', 'checked', 'force-deploy', 'pull-and-restart', 'remove-container', 'move', 'move-options'],
        };
    }

    return $variants;
}

dataset('svelte web routes', function () {
    $app = require __DIR__.'/../../bootstrap/app.php';
    $app->make(Kernel::class)->bootstrap();
    // The bootstrap sets the error handlers of Laravel; the app of each test sets its own.
    restore_error_handler();
    restore_exception_handler();

    foreach ($app['router']->getRoutes() as $route) {
        $controller = $route->getAction('controller');
        if (! is_string($controller) || ! str_starts_with($controller, 'App\\Http\\Controllers\\Web\\') || str_starts_with($controller, 'App\\Http\\Controllers\\Web\\UiPageController')) {
            continue;
        }
        $combinations = [[]];
        foreach (sweepParameterVariants($route) as $name => $values) {
            $next = [];
            foreach ($combinations as $combination) {
                foreach ($values as $value) {
                    $next[] = [...$combination, $name => $value];
                }
            }
            $combinations = $next;
        }
        foreach (array_diff($route->methods(), ['HEAD']) as $method) {
            foreach ($combinations as $fixed) {
                // A type that the route does not serve for this action (database.deploy, ...) is a 404 of the controller.
                $label = $fixed === [] ? '' : ' ['.collect($fixed)->map(fn ($v, $k) => "{$k}={$v}")->implode(', ').']';
                foreach (['member', 'other_team'] as $actor) {
                    yield "{$method} /{$route->uri()}{$label} | {$actor}" => [$method, $route->uri(), $route->getName(), $fixed, $actor];
                }
            }
        }
    }
});

beforeEach(function () {
    config([
        'cache.default' => 'array',
        'session.driver' => 'array',
        'app.maintenance.store' => 'array',
    ]);
    Cache::flush();
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true, 'is_nodes_enabled' => true]));
});

it('refuses the route', function (string $method, string $uri, ?string $name, array $fixed, string $actorName) {
    $world = sweepBuildFixture();
    $actor = $world["actor:{$actorName}"];
    $path = sweepPath($uri, $fixed, $world);
    $routeKey = $name ?? "{$method} {$uri}";
    $body = sweepBodies($world, $actorName, $fixed)[$routeKey] ?? [];

    Queue::fake();
    Bus::fake();
    Notification::fake();
    Mail::fake();
    Http::fake();
    fakeRemoteProcesses([]);
    $before = sweepDatabaseState();

    test()->actingAs($actor['user']);
    session(['currentTeam' => $actor['team']]);
    // Mutations as the Svelte client sends them (Inertia answers JSON); data endpoints as plain JSON requests.
    $headers = $method === 'GET' ? [] : ['X-Inertia' => 'true'];
    $response = test()->json($method, $path, $body, $headers);

    $changes = sweepDatabaseChanges($before, sweepDatabaseState(), $actor['user']->id);
    $sideEffects = sweepSideEffects();
    $summary = sweepDescribe($response, $changes, $sideEffects);
    // A wrong parameter value would answer 404 for everyone and prove nothing.
    expect(app('router')->current()?->uri())->toBe($uri, "The path {$path} does not reach the route");
    if (getenv('SWEEP_LOG')) {
        file_put_contents(getenv('SWEEP_LOG'), implode("\t", [$method, $uri, json_encode($fixed), $actorName, $routeKey, sweepIsRefusal($response) ? 'refused' : 'answered', $summary])."\n", FILE_APPEND);
    }

    $mainChanges = array_values(array_filter($changes, fn (array $change): bool => $change['team_id'] === $world['team']->id || isset($world['rows'][$change['row']])));
    // A member may see the records of the team, but no secret value.
    $leaks = sweepLeaks((string) $response->getContent(), $actorName === 'other_team' ? $world : []);
    $allowedReason = sweepListed(sweepAllowed(), $routeKey, $fixed, $actorName);
    if (sweepListed(sweepAllowedWrites(), $routeKey, $fixed, $actorName) !== null) {
        $mainChanges = [];
    }

    // The owner of another team works in that team on a route that addresses no record: only team main must stay untouched.
    if ($allowedReason !== null || ($actorName === 'other_team' && ! sweepAddressesRecord($uri))) {
        expect($leaks)->toBe([], "Shows records of team main: {$summary}")
            ->and($mainChanges)->toBe([], "Changed records of team main: {$summary}");

        return;
    }

    expect(sweepIsRefusal($response))->toBeTrue("Not refused: {$summary}")
        ->and($leaks)->toBe([], "Shows records of team main: {$summary}")
        ->and(array_column($changes, 'label'))->toBe([], "Changed rows: {$summary}")
        ->and($sideEffects)->toBe([], "Side effects: {$summary}");
})->with('svelte web routes');

it('opens the cluster routes for an owner of the team', function (string $method, string $uri, string $name, array $fixed, int $status) {
    $world = sweepBuildFixture();
    Queue::fake();
    Bus::fake();
    fakeRemoteProcesses([]);

    test()->actingAs($world['owner']);
    session(['currentTeam' => $world['team']]);
    $body = sweepBodies($world, 'owner', $fixed)[$name] ?? [];

    test()->json($method, sweepPath($uri, $fixed, $world), $body)->assertStatus($status);
})->with([
    'cluster' => ['POST', 'cluster/{cluster_uuid}/actions/settings', 'node-cluster.actions.settings', [], 422],
    'cluster server' => ['GET', 'cluster-server/{node_uuid}/activity/list', 'node.activity.list', [], 200],
    'new cluster server' => ['POST', 'servers/new/cluster-server/connect', 'node.onboarding.connect', [], 422],
    'cluster application' => ['POST', 'project/{project_uuid}/environment/{environment_uuid}/cluster-application/{workload_uuid}/tags', 'project.cluster-application.tags.add', [], 422],
    'cluster database' => ['POST', 'project/{project_uuid}/environment/{environment_uuid}/cluster-application/{workload_uuid}/general/database', 'project.cluster-application.general.database', [], 422],
    'cluster stack' => ['POST', 'project/{project_uuid}/environment/{environment_uuid}/cluster-stack/{stack_uuid}/tags', 'project.cluster-stack.tags.add', [], 422],
    'registry credential' => ['POST', 'security/registry-credentials/{registry_credential_uuid}', 'security.registry-credentials.update', [], 422],
    'cluster application terminal' => ['POST', 'terminal/{type}/{uuid}/containers', 'terminal.container.containers', ['type' => 'cluster-application'], 200],
    'cluster stack terminal' => ['POST', 'terminal/{type}/{uuid}/containers', 'terminal.container.containers', ['type' => 'cluster-stack'], 200],
]);

/**
 * A route parameter other than a fixed choice (type, channel, ...) names a record of team main, and settings/ is the
 * record of the instance.
 */
function sweepAddressesRecord(string $uri): bool
{
    preg_match_all('/\{(\w+)\??\}/', $uri, $matches);

    // Only an instance admin opens the instance settings, so the owner of another team is refused too.
    return str_starts_with($uri, 'settings/') || array_diff($matches[1], ['type', 'resource_type', 'kind', 'scope_type', 'channel', 'change', 'step', 'action', 'provider', 'page']) !== [];
}

/**
 * Refused: 401, 403, 404, a redirect to the login or the dashboard, or an answer (or a flashed toast) with the
 * message of a refused authorization, as a dialog shows it when it catches the AuthorizationException.
 */
function sweepIsRefusal(TestResponse $response): bool
{
    $status = $response->getStatusCode();
    if (in_array($status, [401, 403, 404], true)) {
        return true;
    }
    if ($response->isRedirect() && in_array(parse_url((string) $response->headers->get('Location'), PHP_URL_PATH) ?? '/', ['/login', '/'], true)) {
        return true;
    }
    $answer = stripslashes((string) $response->getContent()).json_encode(session()->all());
    $messages = [
        'This action is unauthorized.',
        'You need at least admin or owner permissions',
        'You need write access on the whole team',
        'Only an admin can',
        'You are not allowed to',
    ];

    return $status < 500 && Str::contains($answer, $messages);
}

/**
 * @param  list<array{label: string, row: string, team_id: ?int}>  $changes
 * @param  list<string>  $sideEffects
 */
function sweepDescribe(TestResponse $response, array $changes, array $sideEffects): string
{
    $location = $response->isRedirect() ? ' -> '.$response->headers->get('Location') : '';
    $content = (string) $response->getContent();
    $page = json_decode($content, true);
    if (is_array($page) && isset($page['component'])) {
        $content = "page {$page['component']} errors=".json_encode($page['props']['errors'] ?? []).' flash='.json_encode($page['flash'] ?? $page['props']['flash'] ?? null);
    }

    return $response->getStatusCode().$location
        .' rows=['.implode(' ', array_column($changes, 'label')).']'
        .' effects=['.implode(' ', $sideEffects).']'
        .' body='.str_replace(["\n", "\t"], ' ', mb_substr($content, 0, 300));
}

/**
 * The rows of each table.
 *
 * @return array<string, array<int|string, string>>
 */
function sweepDatabaseState(): array
{
    $state = [];
    foreach (array_diff(Schema::getTableListing(schemaQualified: false), ['migrations']) as $table) {
        $state[$table] = DB::table($table)->get()->mapWithKeys(fn (object $row, int $index) => [($row->id ?? "#{$index}") => json_encode($row)])->all();
    }

    return $state;
}

/**
 * The new (+), changed (#), and deleted (-) rows, with the team of the row. The session team that the app
 * stores on the acting user (users.current_team_id) is not a change.
 *
 * @param  array<string, array<int|string, string>>  $before
 * @param  array<string, array<int|string, string>>  $after
 * @return list<array{label: string, row: string, team_id: ?int}>
 */
function sweepDatabaseChanges(array $before, array $after, int $actorId): array
{
    $changes = [];
    $add = function (string $table, int|string $id, string $kind, array $row, string $columns = '') use (&$changes): void {
        $changes[] = ['label' => "{$table}{$kind}{$id}{$columns}", 'row' => "{$table}:{$id}", 'team_id' => isset($row['team_id']) ? (int) $row['team_id'] : null];
    };
    foreach ($after as $table => $rows) {
        foreach ($rows as $id => $row) {
            $old = $before[$table][$id] ?? null;
            if ($old === null) {
                $add($table, $id, '+', json_decode($row, true));
            } elseif ($old !== $row) {
                $columns = array_keys(array_diff_assoc(json_decode($row, true), json_decode($old, true)));
                if ($table === 'users' && $id === $actorId && array_diff($columns, ['current_team_id', 'updated_at']) === []) {
                    continue;
                }
                $add($table, $id, '#', json_decode($old, true), '('.implode(',', $columns).')');
            }
        }
        foreach (array_diff_key($before[$table] ?? [], $rows) as $id => $row) {
            $add($table, $id, '-', json_decode($row, true));
        }
    }

    return $changes;
}

/**
 * @return list<string>
 */
function sweepSideEffects(): array
{
    $effects = [];
    foreach (Bus::dispatchedBatches() as $batch) {
        $effects[] = 'batch';
    }
    $bus = Bus::getFacadeRoot();
    foreach (['commands', 'commandsSync', 'commandsAfterResponse'] as $property) {
        foreach ((fn () => $this->{$property})->call($bus) as $class => $jobs) {
            $effects[] = "job:{$class}";
        }
    }
    foreach ((fn () => $this->jobs)->call(Queue::getFacadeRoot()) as $class => $jobs) {
        $effects[] = "queued:{$class}";
    }
    $processes = (fn () => $this->recorded)->call(Process::getFacadeRoot());
    if ($processes !== []) {
        $effects[] = 'process:'.str_replace("\n", ' ', mb_substr(remoteProcessScript($processes[0][0]), 0, 80));
    }
    if (Http::recorded()->isNotEmpty()) {
        $effects[] = 'http:'.Http::recorded()->first()[0]->url();
    }
    foreach ((fn () => $this->notifications)->call(Notification::getFacadeRoot()) as $notifiable => $byId) {
        $effects[] = "notification:{$notifiable}";
    }
    foreach ((fn () => array_merge($this->mailables, $this->queuedMailables))->call(Mail::getFacadeRoot()) as $mailable) {
        $effects[] = 'mail:'.$mailable::class;
    }

    return array_values(array_unique($effects));
}

/**
 * The uuids, the "Sweep main ..." names, and the secret values of team main that appear in a response.
 *
 * @param  array<string, mixed>  $world
 * @return list<string>
 */
function sweepLeaks(string $content, array $world): array
{
    $content = stripslashes($content);
    $leaks = str_contains($content, 'sweep-secret-value') ? ['secret value'] : [];
    foreach ($world as $key => $record) {
        if (! $record instanceof Model) {
            continue;
        }
        foreach (['uuid', 'name'] as $attribute) {
            $value = $record->getAttribute($attribute);
            if (is_string($value) && ($attribute === 'uuid' || str_starts_with($value, 'Sweep main')) && str_contains($content, $value)) {
                $leaks[] = "{$key}.{$attribute}";
            }
        }
    }

    return $leaks;
}

/**
 * The path of the route with the fixture record of each parameter.
 *
 * @param  array<string, string>  $fixed
 * @param  array<string, mixed>  $world
 */
function sweepPath(string $uri, array $fixed, array $world): string
{
    $type = $fixed['type'] ?? $fixed['resource_type'] ?? $fixed['kind'] ?? null;
    $resourceOfType = fn (?string $type): Model => match ($type) {
        'application' => $world['application'],
        'database', null => $world['database'],
        'service' => $world['service'],
        'service-database' => $world['service_database'],
        'server' => $world['server'],
        'cluster-application' => $world['workload'],
        'cluster-stack' => $world['stack'],
    };
    // The pages that only a cluster database has.
    $isClusterDatabasePage = preg_match('#/\{workload_uuid\}/(general/(config$|database|init-scripts|internal-dns-name|ssl)|backups/database-schedules|database-import|.*/executions/restore)#', $uri) === 1;

    $path = preg_replace_callback('/\{(\w+)\??\}/', function (array $match) use ($uri, $fixed, $world, $type, $resourceOfType, $isClusterDatabasePage): string {
        $name = $match[1];
        if (isset($fixed[$name])) {
            return $fixed[$name];
        }

        $value = match ($name) {
            'project_uuid' => $world['project']->uuid,
            'environment_uuid' => $world['environment']->uuid,
            'application_uuid' => $world['application']->uuid,
            'database_uuid' => $world['database']->uuid,
            'service_uuid' => $world['service']->uuid,
            'server_uuid' => $world['server']->uuid,
            'destination_uuid' => $world['destination']->uuid,
            'storage_uuid' => $world['s3']->uuid,
            'key_uuid' => $world['private_key']->uuid,
            'github_app_uuid' => $world['github_app']->uuid,
            'gitlab_app_uuid' => $world['gitlab_app']->uuid,
            'gitea_app_uuid' => $world['gitea_app']->uuid,
            'tagName' => $world['tag']->name,
            'stack_service_uuid' => $world['service_database']->uuid,
            'revision_uuid' => $world['config_revision']->uuid,
            'version_uuid' => $world['proxy_version']->uuid,
            'deployment_uuid' => $world['deployment']->deployment_uuid,
            'execution_uuid' => $world['docker_cleanup_execution']->uuid,
            'execution_id' => (string) $world[match (true) {
                str_contains($uri, '/cluster-application/') => 'workload_task_execution',
                str_contains($uri, '/service/') => 'service_task_execution',
                default => 'application_task_execution',
            }]->id,
            'task_uuid' => $world[match (true) {
                str_contains($uri, '/cluster-application/') => 'workload_task',
                str_contains($uri, '/service/') => 'service_task',
                default => 'application_task',
            }]->uuid,
            'cluster_uuid' => $world['cluster']->uuid,
            'node_uuid' => $world['node']->uuid,
            'rule_uuid' => $world['firewall_rule']->uuid,
            'workload_uuid' => $world[$isClusterDatabasePage ? 'cluster_database' : 'workload']->uuid,
            'stack_uuid' => $world['stack']->uuid,
            'registry_credential_uuid' => $world['registry_credential']->uuid,
            'environment_variable' => (string) $world[match (true) {
                str_contains($uri, '/cluster-application/') => 'workload_variable',
                str_contains($uri, '/service/') => 'service_variable',
                str_contains($uri, '/database/') => 'database_variable',
                default => 'application_variable',
            }]->id,
            'variable_id' => (string) $world['shared_variable']->id,
            'backup_uuid' => match (true) {
                str_starts_with($uri, 'resources/backups/database/') => $world['database_backup']->uuid,
                str_contains($uri, '/cluster-application/') => $world[$isClusterDatabasePage ? 'cluster_database_backup' : 'workload_volume_backup']->uuid,
                str_contains($uri, '/service/') || ($fixed['type'] ?? null) === 'service' => $world['service_volume_backup']->uuid,
                default => $world['application_volume_backup']->uuid,
            },
            'token_uuid' => str_starts_with($uri, 'security/integration-tokens/') ? $world['integration_token']->uuid : $world['cloud_token']->uuid,
            'token_id' => (string) $world['api_token_id'],
            'publisher_id' => (string) $world['trusted_publisher']->id,
            'script_uuid' => $world['cloud_init_script']->uuid,
            'id' => (string) $world['cloud_init_script']->id,
            'star' => (string) $world['star']->id,
            'activity' => (string) $world['activity']->id,
            'passkeyId' => (string) $world['passkey_id'],
            'provider' => 'github',
            'page' => 'servers',
            'resource_uuid' => $resourceOfType($type)->uuid,
            'uuid' => match (true) {
                $type !== null => $resourceOfType($type)->uuid,
                str_starts_with($uri, 'resources/backups/database/') => $world['database']->uuid,
                str_starts_with($uri, 'resources/deployments/') => $world['application']->uuid,
                str_starts_with($uri, 'resources/cluster-metrics/') => $world['workload']->uuid,
                str_starts_with($uri, 'servers/'), str_starts_with($uri, 'onboarding/server/') => $world['server']->uuid,
                default => throw new RuntimeException("No fixture for {uuid} in {$uri}"),
            },
            default => throw new RuntimeException("No fixture for {{$name}} in {$uri}"),
        };

        return (string) $value;
    }, $uri);

    return '/'.ltrim($path, '/');
}

/**
 * Team "main" with one record of each kind that a route addresses, and the two actors.
 *
 * @return array<string, mixed>
 */
function sweepBuildFixture(): array
{
    return Model::unguarded(function (): array {
        $main = Team::factory()->create(['name' => 'Sweep main team', 'show_boarding' => false]);
        $owner = User::factory()->create(['name' => 'Sweep main owner']);
        $main->members()->attach($owner->id, ['role' => 'owner']);

        $w = ['team' => $main, 'owner' => $owner];
        $w['private_key'] = PrivateKey::factory()->create(['team_id' => $main->id, 'name' => 'Sweep main key']);
        $w['server'] = Server::factory()->create(['team_id' => $main->id, 'name' => 'Sweep main server', 'private_key_id' => $w['private_key']->id]);
        $w['server']->settings->forceFill(['is_reachable' => true, 'is_usable' => true])->saveQuietly();
        $w['destination'] = $w['server']->standaloneDockers()->firstOrFail();
        $w['proxy_version'] = ProxyConfigurationVersion::create(['server_id' => $w['server']->id, 'configuration' => 'services: {}', 'hash' => 'sweep', 'source' => 'ui']);
        $w['project'] = Project::factory()->create(['team_id' => $main->id, 'name' => 'Sweep main project']);
        $w['environment'] = Environment::query()->firstOrCreate(['project_id' => $w['project']->id, 'name' => 'production']);
        $w['config_link'] = EnvironmentConfigLink::create(['environment_id' => $w['environment']->id, 'mode' => EnvironmentConfigLink::MODE_API, 'file_path' => 'coolify.json', 'auto_apply' => true]);
        $w['config_revision'] = EnvironmentConfigRevision::create([
            'link_id' => $w['config_link']->id, 'trigger' => 'api', 'status' => 'waiting_approval', 'file_hash' => 'sweep', 'state_hash' => 'sweep',
            'format_version' => 1, 'file_contents' => '{"version":1,"resources":{}}', 'plan' => ['changes' => [['key' => 'old', 'kind' => 'remove']]],
        ]);
        $destination = ['destination_id' => $w['destination']->id, 'destination_type' => $w['destination']->getMorphClass()];

        $w['application'] = Application::factory()->create(['name' => 'Sweep main application', 'environment_id' => $w['environment']->id, 'status' => 'running:healthy', ...$destination]);
        $w['database'] = StandalonePostgresql::create([
            'name' => 'Sweep main database', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'sweep',
            'image' => 'postgres:17', 'status' => 'running:healthy', 'environment_id' => $w['environment']->id, ...$destination,
        ]);
        $w['service'] = Service::factory()->create([
            'name' => 'Sweep main service', 'environment_id' => $w['environment']->id, 'server_id' => $w['server']->id, ...$destination,
            'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  postgres:\n    image: postgres:17-alpine\n",
        ]);
        $w['service_application'] = ServiceApplication::create(['name' => 'web', 'service_id' => $w['service']->id, 'image' => 'nginx:alpine', 'status' => 'running:healthy']);
        $w['service_database'] = ServiceDatabase::create(['name' => 'postgres', 'service_id' => $w['service']->id, 'image' => 'postgres:17-alpine', 'status' => 'running:healthy']);

        $w['s3'] = S3Storage::create(['team_id' => $main->id, 'name' => 'Sweep main s3', 'region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'sweep', 'endpoint' => 'https://s3.sweep.example.com', 'is_usable' => true]);
        $w['github_app'] = GithubApp::create([
            'name' => 'Sweep main github', 'organization' => 'acme', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com',
            'custom_user' => 'git', 'custom_port' => 22, 'app_id' => 1234, 'installation_id' => 5678, 'client_id' => 'client', 'client_secret' => 'secret',
            'webhook_secret' => 'secret', 'private_key_id' => $w['private_key']->id, 'team_id' => $main->id, 'is_system_wide' => false,
        ]);
        $w['gitlab_app'] = GitlabApp::create(['name' => 'Sweep main gitlab', 'api_url' => 'https://gitlab.sweep.example.com/api/v4', 'html_url' => 'https://gitlab.sweep.example.com', 'team_id' => $main->id, 'is_system_wide' => false]);
        $w['gitea_app'] = GiteaApp::create(['name' => 'Sweep main gitea', 'api_url' => 'https://gitea.sweep.example.com/api/v1', 'html_url' => 'https://gitea.sweep.example.com', 'custom_user' => 'git', 'custom_port' => 22, 'team_id' => $main->id, 'is_system_wide' => false]);
        $w['tag'] = Tag::create(['name' => 'sweep-main-tag', 'team_id' => $main->id]);
        $w['application']->tags()->attach($w['tag']->id);

        foreach (['application', 'database', 'service'] as $type) {
            $w["{$type}_variable"] = EnvironmentVariable::create(['key' => 'SWEEP_'.strtoupper($type), 'value' => 'sweep-secret-value', 'resourceable_type' => $w[$type]->getMorphClass(), 'resourceable_id' => $w[$type]->id]);
        }
        foreach (['application', 'database', 'service'] as $type) {
            $secretToken = IntegrationToken::factory()->create(['team_id' => $main->id, 'provider' => 'doppler', 'token' => 'sweep-secret-value', 'name' => "Sweep main {$type} doppler"]);
            $w["{$type}_secret_source"] = SecretManagerLink::create(['resourceable_type' => $w[$type]->getMorphClass(), 'resourceable_id' => $w[$type]->id, 'integration_token_id' => $secretToken->id, 'settings' => ['project' => 'sweep', 'config' => 'prd']]);
        }
        $w['invitation'] = TeamInvitation::create(['team_id' => $main->id, 'uuid' => 'sweepinvitation0000000001', 'email' => 'invited@sweep.example.com', 'role' => 'member', 'link' => 'https://coolify.sweep.example.com/invitations/sweepinvitation0000000001', 'via' => 'link']);
        $w['shared_variable'] = SharedEnvironmentVariable::create(['key' => 'SWEEP_SHARED', 'value' => 'sweep-secret-value', 'type' => 'team', 'team_id' => $main->id]);

        foreach (['application', 'service'] as $type) {
            $w["{$type}_task"] = ScheduledTask::create(['name' => "Sweep main {$type} task", 'command' => 'echo hello', 'frequency' => '* * * * *', 'timeout' => 300, 'enabled' => true, 'team_id' => $main->id, "{$type}_id" => $w[$type]->id]);
            $w["{$type}_task_execution"] = ScheduledTaskExecution::create(['scheduled_task_id' => $w["{$type}_task"]->id, 'status' => 'success', 'message' => 'sweep task output']);
        }

        $w['database_backup'] = ScheduledDatabaseBackup::create(['frequency' => '0 0 * * *', 'save_s3' => false, 'database_type' => $w['database']->getMorphClass(), 'database_id' => $w['database']->id, 'team_id' => $main->id, 's3_storage_id' => $w['s3']->id]);
        $w['database_backup_execution'] = ScheduledDatabaseBackupExecution::create(['scheduled_database_backup_id' => $w['database_backup']->id, 'status' => 'success', 'database_name' => 'sweep', 'filename' => '/data/coolify/backups/sweep.dmp']);
        $w['service_database_backup'] = ScheduledDatabaseBackup::create(['frequency' => '0 0 * * *', 'save_s3' => false, 'database_type' => $w['service_database']->getMorphClass(), 'database_id' => $w['service_database']->id, 'team_id' => $main->id]);

        foreach (['application' => $w['application'], 'service' => $w['service_application']] as $type => $volumeOwner) {
            $volume = LocalPersistentVolume::create(['name' => "sweep-{$type}-data", 'mount_path' => '/data', 'resource_type' => $volumeOwner->getMorphClass(), 'resource_id' => $volumeOwner->id]);
            $w["{$type}_volume_backup"] = ScheduledVolumeBackup::create(['backupable_type' => $volume->getMorphClass(), 'backupable_id' => $volume->id, 'team_id' => $main->id, 'frequency' => 'daily', 'enabled' => true, 'save_s3' => false, 'timeout' => 3600]);
            $w["{$type}_volume_backup_execution"] = ScheduledVolumeBackupExecution::create(['scheduled_volume_backup_id' => $w["{$type}_volume_backup"]->id, 'status' => 'success', 'filename' => "/data/coolify/backups/volumes/sweep-{$type}.tar.gz"]);
        }

        $w['deployment'] = ApplicationDeploymentQueue::create([
            'application_id' => $w['application']->id, 'deployment_uuid' => 'sweepdeployment0000000001', 'status' => 'in_progress',
            'server_id' => $w['server']->id, 'destination_id' => $w['destination']->id, 'commit' => 'HEAD', 'pull_request_id' => 0,
            'logs' => json_encode([['command' => null, 'output' => 'sweep deployment log', 'type' => 'stdout', 'timestamp' => now()->toIso8601String(), 'hidden' => false, 'batch' => 1, 'order' => 1]]),
        ]);
        $w['docker_cleanup_execution'] = DockerCleanupExecution::create(['server_id' => $w['server']->id, 'status' => 'success', 'message' => 'sweep cleanup output']);
        $w['cloud_token'] = CloudProviderToken::factory()->create(['team_id' => $main->id, 'provider' => 'hetzner', 'name' => 'Sweep main cloud token']);
        $w['integration_token'] = IntegrationToken::factory()->create(['team_id' => $main->id, 'name' => 'Sweep main integration token']);
        $w['cloud_init_script'] = CloudInitScript::create(['team_id' => $main->id, 'name' => 'Sweep main init script', 'script' => '#!/bin/sh']);
        $w['api_token_id'] = $owner->createToken('Sweep main api token', ['read'], null, $main->id)->accessToken->id;
        $w['trusted_publisher'] = TrustedPublisher::create(['user_id' => $owner->id, 'team_id' => $main->id, 'name' => 'Sweep main publisher', 'issuer' => TrustedPublisher::GITHUB_ISSUER, 'audience' => 'https://coolify.example.com', 'subject' => 'repo:acme/shop:*', 'abilities' => ['deploy'], 'scopes' => null, 'token_ttl_minutes' => 15]);
        $w['star'] = Star::create(['user_id' => $owner->id, 'starrable_type' => $w['application']->getMorphClass(), 'starrable_id' => $w['application']->id, 'position' => 0]);
        $w['activity'] = activity()->performedOn($w['server'])->withProperties(['type_uuid' => 'sweep', 'status' => 'finished'])->log('sweep');
        $w['passkey_id'] = DB::table('passkeys')->insertGetId(['user_id' => $owner->id, 'name' => 'Sweep main passkey', 'credential_id' => 'sweep-credential', 'credential' => '{}', 'created_at' => now(), 'updated_at' => now()]);

        $w = sweepAddClusterRecords($w);

        $member = User::factory()->create(['name' => 'Sweep member']);
        $main->members()->attach($member->id, ['role' => 'member']);
        $w['actor:member'] = ['user' => $member->fresh(), 'team' => $main];

        $other = Team::factory()->create(['name' => 'Sweep other team', 'show_boarding' => false]);
        $otherOwner = User::factory()->create(['name' => 'Sweep other owner']);
        $other->members()->attach($otherOwner->id, ['role' => 'owner']);
        $otherServer = Server::factory()->create(['team_id' => $other->id, 'name' => 'Sweep other server']);
        $otherServer->settings->forceFill(['is_reachable' => true, 'is_usable' => true])->saveQuietly();
        $w['actor:other_team'] = ['user' => $otherOwner->fresh(), 'team' => $other, 'destination' => $otherServer->standaloneDockers()->firstOrFail(), 'cluster' => NodeCluster::factory()->create(['team_id' => $other->id, 'name' => 'Sweep other cluster'])];

        $w['rows'] = collect($w)->filter(fn ($record) => $record instanceof Model)->mapWithKeys(fn (Model $record) => ["{$record->getTable()}:{$record->getKey()}" => true])->all();

        return $w;
    });
}

/**
 * The cluster (v5) records of team "main": a cluster with one Node that runs a Git application, a database, and a stack.
 *
 * @param  array<string, mixed>  $w
 * @return array<string, mixed>
 */
function sweepAddClusterRecords(array $w): array
{
    // The model events queue jobs. The test sets its own fakes after the fixture.
    Queue::fake();
    Bus::fake();
    $teamId = ['team_id' => $w['team']->id];
    $inEnvironment = [...$teamId, 'project_id' => $w['project']->id, 'environment_id' => $w['environment']->id];

    $w['registry_credential'] = RegistryCredential::create([...$teamId, 'name' => 'Sweep main registry', 'registry' => 'registry.sweep.example.com', 'username' => 'sweep', 'password' => 'sweep-secret-value']);
    $w['cluster'] = NodeCluster::factory()->create([...$teamId, 'name' => 'Sweep main cluster']);
    $w['node'] = Node::factory()->create([
        ...$teamId, 'name' => 'Sweep main node', 'private_key_id' => $w['private_key']->id, 'node_cluster_id' => $w['cluster']->id,
        'is_reachable' => true, 'is_usable' => true, 'is_ingress' => true, 'is_builder' => true, 'sentinel_token' => 'sweep-secret-value',
        'settings' => ['is_metrics_enabled' => true],
    ]);

    $secrets = array_fill_keys(NodeWorkload::MANUAL_WEBHOOK_SECRETS, 'sweep-secret-value');
    $w['workload'] = NodeWorkload::factory()->create([
        ...$inEnvironment, ...$secrets, 'name' => 'Sweep main workload', 'source_type' => 'dockerfile', 'git_repository' => 'https://github.com/coollabsio/coolify-examples', 'git_branch' => 'main',
        'is_http_basic_auth_enabled' => true, 'http_basic_auth_username' => 'sweep', 'http_basic_auth_password' => 'sweep-secret-value',
        'file_mounts' => [['path' => '/etc/sweep.conf', 'content' => 'sweep-secret-value', 'mode' => '0644']],
        ...nodeDomainAttributes(['app.sweep.example.com'], 80),
    ]);
    $w['cluster_database'] = NodeWorkload::factory()->create([...$inEnvironment, ...$secrets, 'name' => 'Sweep main cluster database', 'database_type' => 'postgresql', 'enable_ssl' => true]);
    $w['stack'] = NodeStack::factory()->create([...$inEnvironment, 'node_cluster_id' => $w['cluster']->id, 'name' => 'Sweep main stack', 'variables' => ['SERVICE_PASSWORD_WEB' => 'sweep-secret-value']]);
    $w['stack_workload'] = NodeWorkload::factory()->create([...$inEnvironment, ...$secrets, 'name' => 'Sweep main stack service', 'node_stack_id' => $w['stack']->id, 'stack_service' => 'web']);
    foreach (['workload' => 10, 'cluster_database' => 11, 'stack_workload' => 12] as $key => $address) {
        $w[$key]->nodes()->attach($w['node']->id, ['container_ip' => "198.18.0.{$address}", 'instance' => 1]);
        $w["{$key}_revision"] = NodeWorkloadRevision::factory()->create(['node_workload_id' => $w[$key]->id]);
        $w["{$key}_variable"] = $w[$key]->environment_variables()->create(['key' => 'SWEEP_'.strtoupper($key), 'value' => 'sweep-secret-value']);
        $w["{$key}_container"] = NodeContainer::factory()->create([
            'node_id' => $w['node']->id, 'node_workload_id' => $w[$key]->id, 'node_workload_revision_id' => $w["{$key}_revision"]->id,
            'name' => "coolify-{$w[$key]->uuid}-main", 'management_state' => 'managed', 'is_managed' => true,
        ]);
        $w[$key]->tags()->attach($w['tag']->id);
    }
    $w['stack']->tags()->attach($w['tag']->id);
    $w['workload_preview'] = NodeWorkload::factory()->previewOf($w['workload'])->create(['name' => 'Sweep main preview', 'source_type' => 'dockerfile']);

    $w['workload_volume'] = NodeVolume::create([...$teamId, 'node_workload_id' => $w['workload']->id, 'node_id' => $w['node']->id, 'name' => 'data', 'mount_path' => '/data']);
    $w['stack_volume'] = NodeVolume::create([...$teamId, 'node_stack_id' => $w['stack']->id, 'node_id' => $w['node']->id, 'name' => 'uploads', 'mount_path' => null]);
    $w['workload_volume_backup'] = ScheduledVolumeBackup::create([...$teamId, 'backupable_type' => $w['workload_volume']->getMorphClass(), 'backupable_id' => $w['workload_volume']->id, 's3_storage_id' => $w['s3']->id, 'frequency' => 'daily', 'enabled' => true, 'save_s3' => true, 'timeout' => 3600]);
    $w['workload_volume_backup_execution'] = ScheduledVolumeBackupExecution::create(['scheduled_volume_backup_id' => $w['workload_volume_backup']->id, 'status' => 'success', 'filename' => '/volumes/sweep-workload.tar.gz']);
    $w['cluster_database_backup'] = ScheduledDatabaseBackup::create([...$teamId, 'frequency' => 'daily', 'save_s3' => true, 'database_type' => $w['cluster_database']->getMorphClass(), 'database_id' => $w['cluster_database']->id, 's3_storage_id' => $w['s3']->id]);
    $w['cluster_database_backup_execution'] = ScheduledDatabaseBackupExecution::create(['scheduled_database_backup_id' => $w['cluster_database_backup']->id, 'status' => 'success', 'database_name' => 'sweep', 'filename' => '/backups/sweep-cluster.dmp']);
    $w['workload_task'] = ScheduledTask::create([...$teamId, 'name' => 'Sweep main workload task', 'command' => 'echo hello', 'frequency' => '* * * * *', 'timeout' => 300, 'enabled' => true, 'node_workload_id' => $w['workload']->id]);
    $w['workload_task_execution'] = ScheduledTaskExecution::create(['scheduled_task_id' => $w['workload_task']->id, 'status' => 'success', 'message' => 'sweep task output']);

    $w['published_port'] = NodePublishedPort::factory()->create(['node_cluster_id' => $w['cluster']->id, 'node_workload_id' => $w['workload']->id]);
    $w['firewall_rule'] = NodeFirewallRule::factory()->create(['node_cluster_id' => $w['cluster']->id, 'source_workload_id' => $w['workload']->id, 'destination_workload_id' => $w['cluster_database']->id]);
    $w['node_operation'] = NodeOperation::factory()->create(['node_id' => $w['node']->id, 'node_workload_id' => $w['workload']->id, 'node_workload_revision_id' => $w['workload_revision']->id, 'status' => 'uncertain']);
    $w['node_build'] = NodeBuild::query()->forceCreate(['node_workload_id' => $w['workload']->id, 'node_id' => $w['node']->id, 'node_cluster_id' => $w['cluster']->id, 'source_type' => 'dockerfile', 'git_repository' => $w['workload']->git_repository, 'git_branch' => 'main', 'status' => 'running']);

    return $w;
}

/**
 * The environment variables page of the cluster resource of the type, for the poll of a section.
 *
 * @param  array<string, mixed>  $world
 */
function sweepClusterPagePath(array $world, string $type): string
{
    $page = $type === 'cluster-stack' ? "cluster-stack/{$world['stack']->uuid}" : "cluster-application/{$world['workload']->uuid}";

    return "/project/{$world['project']->uuid}/environment/{$world['environment']->uuid}/{$page}/environment-variables";
}
