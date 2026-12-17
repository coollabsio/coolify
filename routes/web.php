<?php

use App\Http\Controllers\Api\ApplicationsController;
use App\Http\Controllers\Api\DatabasesController;
use App\Http\Controllers\Api\DeployController;
use App\Http\Controllers\Api\DestinationsController;
use App\Http\Controllers\Api\EnvironmentCanvasController;
use App\Http\Controllers\Api\GithubController;
use App\Http\Controllers\Api\ProjectCanvasController;
use App\Http\Controllers\Api\ProjectController;
use App\Http\Controllers\Api\SecurityController;
use App\Http\Controllers\Api\ServerCanvasController;
use App\Http\Controllers\Api\ServersController;
use App\Http\Controllers\Api\ServicesController;
use App\Http\Controllers\Api\SharedVariableCanvasController;
use App\Http\Controllers\Api\TagCanvasController;
use App\Http\Controllers\Controller;
use App\Http\Controllers\FileBrowserDownloadController;
use App\Http\Controllers\ImageScanSbomController;
use App\Http\Controllers\NodeDatabaseUploadController;
use App\Http\Controllers\OauthController;
use App\Http\Controllers\ProfileAvatarController;
use App\Http\Controllers\ProjectIconController;
use App\Http\Controllers\StarredMenuItemsController;
use App\Http\Controllers\TeamAvatarController;
use App\Http\Controllers\UploadController;
use App\Http\Middleware\CheckForcePasswordReset;
use App\Http\Middleware\DecideWhatToDoWithUser;
use App\Http\Middleware\EnsureTeamWideAccess;
use App\Http\Middleware\RequireTeamTwoFactor;
use App\Http\Middleware\UseSessionTeamApiToken;
use App\Http\Middleware\VerifyCsrfToken;
use App\Livewire\Admin\Index as AdminIndex;
use App\Livewire\Analytics;
use App\Livewire\Boarding\Index as BoardingIndex;
use App\Livewire\Dashboard;
use App\Livewire\Dashboard\Canvas as DashboardCanvas;
use App\Livewire\DeployCanvas;
use App\Livewire\Deployments\Index as DeploymentsIndex;
use App\Livewire\Destination\Index as DestinationIndex;
use App\Livewire\Destination\Resources as DestinationResources;
use App\Livewire\Destination\Show as DestinationShow;
use App\Livewire\Dev\LivewireRequestFailurePreview;
use App\Livewire\Fleet\Backups as FleetBackups;
use App\Livewire\Fleet\Metrics as FleetMetrics;
use App\Livewire\Fleet\Security as FleetSecurity;
use App\Livewire\Fleet\Usage as FleetUsage;
use App\Livewire\ForcePasswordReset;
use App\Livewire\ImageScan\FleetVulnerabilities;
use App\Livewire\ImageScan\InstanceImageScanning;
use App\Livewire\ImageScan\ServerImageScanning;
use App\Livewire\ImageScan\TeamImageScanning;
use App\Livewire\Node\Activity as NodeActivity;
use App\Livewire\Node\InternalDns as NodeInternalDns;
use App\Livewire\Node\Logs as NodeLogs;
use App\Livewire\Node\Metrics;
use App\Livewire\Node\Onboarding as NodeOnboarding;
use App\Livewire\Node\Show as NodeShow;
use App\Livewire\NodeCluster\Show as NodeClusterShow;
use App\Livewire\Notifications\Discord as NotificationDiscord;
use App\Livewire\Notifications\Email as NotificationEmail;
use App\Livewire\Notifications\Gotify as NotificationGotify;
use App\Livewire\Notifications\Ntfy as NotificationNtfy;
use App\Livewire\Notifications\Pushover as NotificationPushover;
use App\Livewire\Notifications\Slack as NotificationSlack;
use App\Livewire\Notifications\Telegram as NotificationTelegram;
use App\Livewire\Notifications\Webhook as NotificationWebhook;
use App\Livewire\Profile\Appearance as ProfileAppearance;
use App\Livewire\Profile\Index as ProfileIndex;
use App\Livewire\Project\Application\Backup\Index as ApplicationBackupIndex;
use App\Livewire\Project\Application\Backup\Show as ApplicationBackupShow;
use App\Livewire\Project\Application\Configuration as ApplicationConfiguration;
use App\Livewire\Project\Application\Deployment\Index as DeploymentIndex;
use App\Livewire\Project\Application\Deployment\Show as DeploymentShow;
use App\Livewire\Project\CloneMe as ProjectCloneMe;
use App\Livewire\Project\ClusterApplication\Show as ClusterApplicationShow;
use App\Livewire\Project\ClusterStack\Show as ClusterStackShow;
use App\Livewire\Project\Database\Backup\Index as DatabaseBackupIndex;
use App\Livewire\Project\Database\Configuration as DatabaseConfiguration;
use App\Livewire\Project\Edit as ProjectEdit;
use App\Livewire\Project\EnvironmentCanvas;
use App\Livewire\Project\EnvironmentConfiguration;
use App\Livewire\Project\EnvironmentEdit;
use App\Livewire\Project\Index as ProjectIndex;
use App\Livewire\Project\ProjectCanvas;
use App\Livewire\Project\ProjectsCanvas;
use App\Livewire\Project\Resource\Create as ResourceCreate;
use App\Livewire\Project\Resource\Index as ResourceIndex;
use App\Livewire\Project\Service\Configuration as ServiceConfiguration;
use App\Livewire\Project\Service\DatabaseBackups as ServiceDatabaseBackups;
use App\Livewire\Project\Service\Index as ServiceIndex;
use App\Livewire\Project\Service\VolumeBackup\Index;
use App\Livewire\Project\Service\VolumeBackup\Show;
use App\Livewire\Project\Shared\ExecuteContainerCommand;
use App\Livewire\Project\Shared\FileBrowser;
use App\Livewire\Project\Shared\Logs;
use App\Livewire\Project\Show as ProjectShow;
use App\Livewire\Security\ApiTokens;
use App\Livewire\Security\CloudInitScript\Show as SecurityCloudInitScriptShow;
use App\Livewire\Security\CloudInitScripts;
use App\Livewire\Security\CloudProviderToken\Show as SecurityCloudProviderTokenShow;
use App\Livewire\Security\CloudTokens;
use App\Livewire\Security\IntegrationTokens;
use App\Livewire\Security\PrivateKey\Index as SecurityPrivateKeyIndex;
use App\Livewire\Security\RegistryCredentials;
use App\Livewire\SelectTeam;
use App\Livewire\Server\Advanced as ServerAdvanced;
use App\Livewire\Server\Analytics\Show as ServerAnalytics;
use App\Livewire\Server\CaCertificate\Show as CaCertificateShow;
use App\Livewire\Server\Canvas as ServerCanvas;
use App\Livewire\Server\Charts as ServerCharts;
use App\Livewire\Server\CloudflareTunnel;
use App\Livewire\Server\CloudProviderToken\Show as CloudProviderTokenShow;
use App\Livewire\Server\CreatePage as ServerCreatePage;
use App\Livewire\Server\Delete as DeleteServer;
use App\Livewire\Server\Destinations as ServerDestinations;
use App\Livewire\Server\DockerCleanup;
use App\Livewire\Server\DockerImages;
use App\Livewire\Server\DockerRegistries as ServerDockerRegistries;
use App\Livewire\Server\GithubRunners;
use App\Livewire\Server\Index as ServerIndex;
use App\Livewire\Server\LogDrains;
use App\Livewire\Server\PrivateKey\Show as PrivateKeyShow;
use App\Livewire\Server\Proxy\CertificatesShow as ProxyCertificatesShow;
use App\Livewire\Server\Proxy\DynamicConfigurations as ProxyDynamicConfigurations;
use App\Livewire\Server\Proxy\Logs as ProxyLogs;
use App\Livewire\Server\Proxy\Show as ProxyShow;
use App\Livewire\Server\Registries as ServerRegistries;
use App\Livewire\Server\Resources as ResourcesShow;
use App\Livewire\Server\Security\Index as ServerSecurityIndex;
use App\Livewire\Server\Security\Patches as ServerSecurityPatches;
use App\Livewire\Server\Sentinel\Logs as SentinelLogs;
use App\Livewire\Server\Sentinel\Show as SentinelShow;
use App\Livewire\Server\Show as ServerShow;
use App\Livewire\Server\Swarm as ServerSwarm;
use App\Livewire\Server\Transfer as ServerTransfer;
use App\Livewire\Settings\Advanced as SettingsAdvanced;
use App\Livewire\Settings\FluxTrust as SettingsFluxTrust;
use App\Livewire\Settings\Index as SettingsIndex;
use App\Livewire\Settings\Updates as SettingsUpdates;
use App\Livewire\SettingsBackup;
use App\Livewire\SettingsEmail;
use App\Livewire\SettingsOauth;
use App\Livewire\SharedVariables\Canvas as SharedVariablesCanvas;
use App\Livewire\SharedVariables\Environment\Index as EnvironmentSharedVariablesIndex;
use App\Livewire\SharedVariables\Environment\Show as EnvironmentSharedVariablesShow;
use App\Livewire\SharedVariables\Index as SharedVariablesIndex;
use App\Livewire\SharedVariables\Project\Index as ProjectSharedVariablesIndex;
use App\Livewire\SharedVariables\Project\Show as ProjectSharedVariablesShow;
use App\Livewire\SharedVariables\Server\Index as ServerSharedVariablesIndex;
use App\Livewire\SharedVariables\Server\Show as ServerSharedVariablesShow;
use App\Livewire\SharedVariables\Team\Index as TeamSharedVariablesIndex;
use App\Livewire\Source\Gitea\Change as GiteaChange;
use App\Livewire\Source\Github\Change as GitHubChange;
use App\Livewire\Source\Gitlab\Change as GitLabChange;
use App\Livewire\Storage\Index as StorageIndex;
use App\Livewire\Storage\Show as StorageShow;
use App\Livewire\Subscription\Index as SubscriptionIndex;
use App\Livewire\Subscription\Show as SubscriptionShow;
use App\Livewire\Tags\Canvas as TagsCanvas;
use App\Livewire\Tags\Show as TagsShow;
use App\Livewire\Team\AdminView as TeamAdminView;
use App\Livewire\Team\AuditLog as TeamAuditLog;
use App\Livewire\Team\DangerZone as TeamDangerZone;
use App\Livewire\Team\Index as TeamIndex;
use App\Livewire\Team\Member\Index as TeamMemberIndex;
use App\Livewire\Terminal\Index as TerminalIndex;
use App\Livewire\TwoFactorRequired;
use App\Models\Node;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Providers\RouteServiceProvider;
use App\Services\TerminalSessionService;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;
use Symfony\Component\HttpFoundation\File\Exception\FileNotFoundException;

Route::post('/forgot-password', [Controller::class, 'forgot_password'])->name('password.forgot')->middleware('throttle:forgot-password');
Route::get('/realtime', [Controller::class, 'realtime_test'])->middleware('auth');
Route::get('/verify', [Controller::class, 'verify'])->middleware('auth')->name('verify.email');
Route::get('/email/verify/{id}/{hash}', [Controller::class, 'email_verify'])->middleware(['auth'])->name('verify.verify');
// The invitation link acts for the invited user, so the state of a logged-in user must not redirect it.
Route::withoutMiddleware([CheckForcePasswordReset::class, DecideWhatToDoWithUser::class, RequireTeamTwoFactor::class])->group(function () {
    Route::get('/auth/link', [Controller::class, 'link'])->name('auth.link');
    Route::post('/auth/link', [Controller::class, 'acceptLink'])->middleware('throttle:magic-link')->name('auth.link.accept');
});

Route::get('/auth/{provider}/redirect', [OauthController::class, 'redirect'])->name('auth.redirect');
Route::get('/auth/{provider}/callback', [OauthController::class, 'callback'])->name('auth.callback');

// Local/testing previews for HTTP error pages and the Laravel debug renderer (never in production).
if (app()->environment(['local', 'testing'])) {
    Route::get('/__livewire-request-failure', LivewireRequestFailurePreview::class)
        ->name('dev.livewire-request-failure-preview');

    Route::get('/__exception', function () {
        throw new RuntimeException('Testing Laravel exception page');
    })->name('dev.exception-preview');

    Route::get('/__error/{code}', function (string $code) {
        $allowed = ['400', '401', '402', '403', '404', '419', '429', '500', '503'];
        abort_unless(in_array($code, $allowed, true), 404);

        $messages = [
            '400' => 'The request could not be understood by the server due to malformed syntax.',
            '401' => 'You don\'t have permission to access this page.',
            '402' => 'A valid subscription or payment is required to continue.',
            '403' => 'You don\'t have permission to access this page.',
            '404' => 'Sorry, we couldn\'t find the page you\'re looking for.',
            '419' => 'Your session has expired. Please log in again to continue.',
            '429' => 'You\'re making too many requests. Please wait a few seconds before trying again.',
            '500' => 'Example server error: connection to the database timed out.',
            '503' => 'Service unavailable. Be right back. Thanks for your patience.',
        ];

        abort((int) $code, $messages[$code]);
    })->where('code', '[0-9]{3}')->name('dev.error-preview');
}

Route::middleware(['auth', 'verified'])->group(function () {
    Route::middleware(['throttle:force-password-reset'])->group(function () {
        Route::get('/force-password-reset', ForcePasswordReset::class)->name('auth.force-password-reset');
    });
    Route::get('/two-factor-required', TwoFactorRequired::class)->name('two-factor.required');
    // A member without 2FA can leave a team that requires it, but only for a team that does not.
    Route::post('/two-factor-required/switch-team', function (Request $request) {
        $team = $request->user()->teams()
            ->whereKey($request->integer('team_id'))
            ->where('is_two_factor_required', false)
            ->first();
        if (! $team) {
            return redirect()->route('two-factor.required');
        }
        refreshSession($team);

        return redirect()->route('dashboard');
    })->name('two-factor.required.switch-team');

    Route::get('/', Dashboard::class)->name('dashboard');
    // The tabs of the dashboard (App\Services\Dashboard\CheckProviders). Members limited to some projects see the
    // resources they have access to.
    Route::get('/dashboard/vulnerabilities', FleetVulnerabilities::class)->name('vulnerabilities');
    Route::get('/dashboard/backups', FleetBackups::class)->name('backups');
    // The tabs were top-level pages before. Route::redirect() drops the query string, which holds the filters.
    foreach (['security', 'vulnerabilities', 'backups'] as $dashboardTab) {
        Route::get("/{$dashboardTab}", fn (Request $request) => redirect()->to(
            '/dashboard/'.$dashboardTab.($request->getQueryString() ? '?'.$request->getQueryString() : ''),
            301,
        ));
    }
    Route::middleware('access.team-wide')->group(function () {
        Route::get('/dashboard/canvas', DashboardCanvas::class)->name('dashboard.canvas');
        Route::get('/analytics', Analytics::class)->name('analytics');
        Route::get('/deployments', DeploymentsIndex::class)->name('deployments.index');
        Route::get('/metrics', FleetMetrics::class)->name('metrics');
        Route::get('/dashboard/usage', FleetUsage::class)->name('usage');
        // Admins and owners only; the page checks the role.
        Route::get('/dashboard/security', FleetSecurity::class)->name('security');
        Route::get('/canvas', DeployCanvas::class)->name('deploy-canvas');
        Route::get('/canvas/tags', TagsCanvas::class)->name('tags.canvas');
    });
    // The canvas calls these API controllers with the browser session (no API token).
    Route::prefix('canvas/api')->middleware([UseSessionTeamApiToken::class, 'api.token.team', 'api.sensitive'])->group(function () {
        Route::get('/projects', [ProjectController::class, 'projects'])->middleware(['api.ability:read']);
        Route::post('/projects', [ProjectController::class, 'create_project'])->middleware(['api.ability:write']);
        Route::get('/projects/canvas', [ProjectCanvasController::class, 'index'])->middleware(['api.ability:read']);
        Route::patch('/projects/canvas/positions', [ProjectCanvasController::class, 'updatePositions'])->middleware(['api.ability:write']);
        Route::get('/projects/{uuid}/canvas', [ProjectCanvasController::class, 'show'])->middleware(['api.ability:read']);
        Route::get('/projects/{uuid}/environments', [ProjectController::class, 'get_environments'])->middleware(['api.ability:read']);
        Route::post('/projects/{uuid}/environments', [ProjectController::class, 'create_environment'])->middleware(['api.ability:write']);
        Route::get('/projects/{uuid}/environments/{environment_name_or_uuid}/canvas', [EnvironmentCanvasController::class, 'show'])->middleware(['api.ability:read']);
        Route::patch('/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/positions', [EnvironmentCanvasController::class, 'updatePositions'])->middleware(['api.ability:write']);
        Route::post('/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links', [EnvironmentCanvasController::class, 'storeLink'])->middleware(['api.ability:write']);
        Route::patch('/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links/{link_uuid}', [EnvironmentCanvasController::class, 'updateLink'])->middleware(['api.ability:write']);
        Route::delete('/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links/{link_uuid}', [EnvironmentCanvasController::class, 'destroyLink'])->middleware(['api.ability:write']);
        Route::get('/tags/canvas', [TagCanvasController::class, 'show'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::post('/tags/canvas/links', [TagCanvasController::class, 'storeLink'])->middleware(['access.team-wide', 'api.ability:write']);
        Route::delete('/tags/canvas/links/{link_id}', [TagCanvasController::class, 'destroyLink'])->middleware(['access.team-wide', 'api.ability:write']);
        Route::get('/shared-variables/team/canvas', [SharedVariableCanvasController::class, 'show'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::post('/shared-variables/team/canvas/links', [SharedVariableCanvasController::class, 'storeLink'])->middleware(['access.team-wide', 'api.ability:write']);
        Route::delete('/shared-variables/team/canvas/links/{link_id}', [SharedVariableCanvasController::class, 'destroyLink'])->middleware(['access.team-wide', 'api.ability:write']);
        Route::get('/shared-variables/{scope}/{uuid}/canvas', [SharedVariableCanvasController::class, 'show'])->whereIn('scope', ['project', 'environment', 'server'])->middleware(['api.ability:read']);
        Route::post('/shared-variables/{scope}/{uuid}/canvas/links', [SharedVariableCanvasController::class, 'storeLink'])->whereIn('scope', ['project', 'environment', 'server'])->middleware(['api.ability:write']);
        Route::delete('/shared-variables/{scope}/{uuid}/canvas/links/{link_id}', [SharedVariableCanvasController::class, 'destroyLink'])->whereIn('scope', ['project', 'environment', 'server'])->middleware(['api.ability:write']);
        Route::get('/servers', [ServersController::class, 'servers'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::get('/servers/canvas', [ServerCanvasController::class, 'index'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::patch('/servers/canvas/positions', [ServerCanvasController::class, 'updatePositions'])->middleware(['access.team-wide', 'api.ability:write']);
        Route::get('/dashboard/canvas', [ServerCanvasController::class, 'dashboard'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::patch('/dashboard/canvas/positions', [ServerCanvasController::class, 'updatePositions'])->middleware(['access.team-wide', 'api.ability:write']);
        Route::get('/servers/{uuid}/canvas', [ServerCanvasController::class, 'show'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::get('/servers/{uuid}/canvas/containers', [ServerCanvasController::class, 'containers'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::get('/servers/{uuid}/canvas/usage', [ServerCanvasController::class, 'usage'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::get('/servers/{server_uuid}/destinations', [DestinationsController::class, 'index_by_server'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::get('/github-apps', [GithubController::class, 'list_github_apps'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::get('/github-apps/{github_app_id}/repositories', [GithubController::class, 'load_repositories'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::get('/github-apps/{github_app_id}/repositories/{owner}/{repo}/branches', [GithubController::class, 'load_branches'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::get('/security/keys', [SecurityController::class, 'keys'])->middleware(['access.team-wide', 'api.ability:read']);
        Route::post('/applications/public', [ApplicationsController::class, 'create_public_application'])->middleware(['api.ability:write']);
        Route::post('/applications/private-github-app', [ApplicationsController::class, 'create_private_gh_app_application'])->middleware(['api.ability:write']);
        Route::post('/applications/private-deploy-key', [ApplicationsController::class, 'create_private_deploy_key_application'])->middleware(['api.ability:write']);
        Route::post('/applications/dockerfile', [ApplicationsController::class, 'create_dockerfile_application'])->middleware(['api.ability:write']);
        Route::post('/applications/dockerimage', [ApplicationsController::class, 'create_dockerimage_application'])->middleware(['api.ability:write']);
        Route::get('/applications/{uuid}', [ApplicationsController::class, 'application_by_uuid'])->middleware(['api.ability:read']);
        Route::patch('/applications/{uuid}', [ApplicationsController::class, 'update_by_uuid'])->middleware(['api.ability:write']);
        Route::patch('/applications/{uuid}/envs/bulk', [ApplicationsController::class, 'create_bulk_envs'])->middleware(['api.ability:write']);
        Route::post('/services', [ServicesController::class, 'create_service'])->middleware(['api.ability:write']);
        Route::patch('/services/{uuid}/envs/bulk', [ServicesController::class, 'create_bulk_envs'])->middleware(['api.ability:write']);
        Route::post('/databases/postgresql', [DatabasesController::class, 'create_database_postgresql'])->middleware(['api.ability:write']);
        Route::post('/databases/mysql', [DatabasesController::class, 'create_database_mysql'])->middleware(['api.ability:write']);
        Route::post('/databases/mariadb', [DatabasesController::class, 'create_database_mariadb'])->middleware(['api.ability:write']);
        Route::post('/databases/mongodb', [DatabasesController::class, 'create_database_mongodb'])->middleware(['api.ability:write']);
        Route::post('/databases/redis', [DatabasesController::class, 'create_database_redis'])->middleware(['api.ability:write']);
        Route::post('/databases/clickhouse', [DatabasesController::class, 'create_database_clickhouse'])->middleware(['api.ability:write']);
        Route::post('/databases/influxdb', [DatabasesController::class, 'create_database_influxdb'])->middleware(['api.ability:write']);
        Route::post('/databases/dragonfly', [DatabasesController::class, 'create_database_dragonfly'])->middleware(['api.ability:write']);
        Route::post('/databases/keydb', [DatabasesController::class, 'create_database_keydb'])->middleware(['api.ability:write']);
        Route::post('/deploy', [DeployController::class, 'deploy'])->middleware(['api.ability:deploy']);
        Route::get('/deployments/{uuid}', [DeployController::class, 'deployment_by_uuid'])->middleware(['api.ability:read']);
    });
    Route::get('/admin', AdminIndex::class)->name('admin.index');
    Route::get('/onboarding', BoardingIndex::class)->name('onboarding');

    Route::middleware('access.team-wide')->group(function () {
        Route::get('/subscription', SubscriptionShow::class)->name('subscription.show');
        Route::get('/subscription/new', SubscriptionIndex::class)->name('subscription.index');

        Route::get('/settings', SettingsIndex::class)->name('settings.index');
        Route::get('/settings/advanced', SettingsAdvanced::class)->name('settings.advanced');
        Route::get('/settings/updates', SettingsUpdates::class)->name('settings.updates');
        Route::get('/settings/cluster-trust', SettingsFluxTrust::class)->name('settings.node-trust');
        Route::permanentRedirect('/settings/node-trust', '/settings/cluster-trust');
        Route::get('/settings/image-scanning', InstanceImageScanning::class)->name('settings.image-scanning');

        Route::get('/settings/backup', SettingsBackup::class)->name('settings.backup');
        Route::get('/settings/email', SettingsEmail::class)->name('settings.email');
        Route::get('/settings/oauth', SettingsOauth::class)->name('settings.oauth');
        Route::get('/settings/oauth/{provider}', SettingsOauth::class)
            ->where('provider', '[A-Za-z0-9_-]+')
            ->name('settings.oauth.provider');
    });
    Route::get('/profile', ProfileIndex::class)->name('profile');
    Route::get('/profile/avatar', ProfileAvatarController::class)->name('profile.avatar');
    Route::get('/profile/appearance', ProfileAppearance::class)->name('profile.appearance');
    Route::put('/profile/starred-menu-items', StarredMenuItemsController::class)->name('profile.starred-menu-items');
    Route::get('/profile/passkeys/confirm', fn () => redirect()->route('profile')->with('status', 'passkey-add'))
        ->middleware('password.confirm')
        ->name('profile.passkeys.confirm');

    Route::prefix('tags')->middleware('access.team-wide')->group(function () {
        Route::get('/{tagName?}', TagsShow::class)->name('tags.show');
    });

    Route::prefix('notifications')->middleware('access.team-wide')->group(function () {
        Route::get('/email', NotificationEmail::class)->name('notifications.email');
        Route::get('/telegram', NotificationTelegram::class)->name('notifications.telegram');
        Route::get('/discord', NotificationDiscord::class)->name('notifications.discord');
        Route::get('/slack', NotificationSlack::class)->name('notifications.slack');
        Route::get('/pushover', NotificationPushover::class)->name('notifications.pushover');
        Route::get('/webhook', NotificationWebhook::class)->name('notifications.webhook');
        Route::get('/ntfy', NotificationNtfy::class)->name('notifications.ntfy');
        Route::get('/gotify', NotificationGotify::class)->name('notifications.gotify');
    });

    Route::prefix('storages')->middleware('access.team-wide')->group(function () {
        Route::get('/', StorageIndex::class)->name('storage.index');
        Route::get('/{storage_uuid}', StorageShow::class)->name('storage.show');
        Route::get('/{storage_uuid}/danger', StorageShow::class)->name('storage.danger');
        Route::get('/{storage_uuid}/resources', StorageShow::class)->name('storage.resources');
    });
    Route::prefix('shared-variables')->group(function () {
        Route::get('/', SharedVariablesIndex::class)->name('shared-variables.index')->middleware('access.team-wide');
        Route::get('/team', TeamSharedVariablesIndex::class)->name('shared-variables.team.index')->middleware('access.team-wide');
        Route::get('/team/canvas', SharedVariablesCanvas::class)->name('shared-variables.team.canvas')->middleware('access.team-wide');
        Route::get('/projects', ProjectSharedVariablesIndex::class)->name('shared-variables.project.index');
        Route::get('/project/{project_uuid}', ProjectSharedVariablesShow::class)->name('shared-variables.project.show');
        Route::get('/project/{project_uuid}/canvas', SharedVariablesCanvas::class)->name('shared-variables.project.canvas');
        Route::get('/environments', EnvironmentSharedVariablesIndex::class)->name('shared-variables.environment.index');
        Route::get('/environments/project/{project_uuid}/environment/{environment_uuid}', EnvironmentSharedVariablesShow::class)->name('shared-variables.environment.show');
        Route::get('/environments/project/{project_uuid}/environment/{environment_uuid}/canvas', SharedVariablesCanvas::class)->name('shared-variables.environment.canvas');
        Route::get('/servers', ServerSharedVariablesIndex::class)->name('shared-variables.server.index')->middleware('access.team-wide');
        Route::get('/server/{server_uuid}', ServerSharedVariablesShow::class)->name('shared-variables.server.show')->middleware('access.team-wide');
        Route::get('/server/{server_uuid}/canvas', SharedVariablesCanvas::class)->name('shared-variables.server.canvas')->middleware('access.team-wide');
    });

    Route::prefix('team')->group(function () {
        Route::get('/', TeamIndex::class)->name('team.index')->middleware('access.team-wide');
        Route::get('/{team_id}/avatar', TeamAvatarController::class)->whereNumber('team_id')->name('team.avatar');
        Route::get('/members', TeamMemberIndex::class)->name('team.member.index')->middleware('access.team-wide');
        Route::get('/members/{user_id}/avatar', ProfileAvatarController::class)->whereNumber('user_id')->name('team.member.avatar');
        Route::get('/audit-log', TeamAuditLog::class)->name('team.audit-log')->middleware('access.team-wide');
        Route::get('/image-scanning', TeamImageScanning::class)->name('team.image-scanning')->middleware('access.team-wide');
        Route::get('/admin', TeamAdminView::class)->name('team.admin-view')->middleware('access.team-wide');
        Route::get('/danger', TeamDangerZone::class)->name('team.danger-zone')->middleware('access.team-wide');
    });

    Route::get('/terminal', TerminalIndex::class)->name('terminal')->middleware('can.access.terminal')->middleware('access.team-wide');
    Route::post('/terminal/auth', function () {
        if (auth()->check()) {
            return response()->json(['authenticated' => true], 200);
        }

        return response()->json(['authenticated' => false], 401);
    })->name('terminal.auth')->middleware('can.access.terminal');

    Route::post('/terminal/auth/ips', function () {
        if (auth()->check()) {
            $team = auth()->user()->currentTeam();
            $ipAddresses = $team->servers
                ->where('settings.is_terminal_enabled', true)
                ->pluck('ip')
                ->filter()
                ->values();

            if (isDev()) {
                $ipAddresses = $ipAddresses->merge([
                    'coolify-testing-host',
                    'host.docker.internal',
                    'localhost',
                    '127.0.0.1',
                    base_ip(),
                ])->filter()->unique()->values();

                if (nodesEnabled()) {
                    $nodeIpAddresses = Node::query()
                        ->where('team_id', $team->id)
                        ->where('is_reachable', true)
                        ->where('is_usable', true)
                        ->pluck('ip');
                    $ipAddresses = $ipAddresses->merge($nodeIpAddresses)->filter()->unique()->values();
                }
            }

            return response()->json(['ipAddresses' => $ipAddresses->all()], 200);
        }

        return response()->json(['ipAddresses' => []], 401);
    })->name('terminal.auth.ips')->middleware('can.access.terminal');

    Route::post('/terminal/session', function (Request $request, TerminalSessionService $terminalSessionService) {
        $request->validate(['token' => ['required', 'string', 'size:64']]);

        return response()->json($terminalSessionService->redeem($request->user(), $request->string('token')->toString()));
    })->name('terminal.session')->middleware('can.access.terminal');

    // No page gates: the check uses the team of the server, and the user can switch teams in another tab.
    Route::post('/terminal/session/check', function (Request $request, TerminalSessionService $terminalSessionService) {
        $request->validate(['session_id' => ['required', 'string', 'size:64']]);
        $terminalSessionService->check($request->user(), $request->string('session_id')->toString());

        return response()->json(['active' => true]);
    })->name('terminal.session.check')->withoutMiddleware([CheckForcePasswordReset::class, DecideWhatToDoWithUser::class, RequireTeamTwoFactor::class, EnsureTeamWideAccess::class]);

    Route::prefix('invitations')->group(function () {
        Route::get('/{uuid}', [Controller::class, 'showInvitation'])->name('team.invitation.show');
        Route::post('/{uuid}', [Controller::class, 'acceptInvitation'])->name('team.invitation.accept');
    });

    Route::get('/projects', ProjectIndex::class)->name('project.index');
    Route::get('/projects/canvas', ProjectsCanvas::class)->name('project.canvas.index');
    Route::get('/project/{project_uuid}/icon', ProjectIconController::class)->name('project.icon');
    Route::get('/files/download/{token}', FileBrowserDownloadController::class)->name('project.files.download')->middleware('can.access.terminal');
    Route::prefix('project/{project_uuid}')->group(function () {
        Route::get('/', ProjectShow::class)->name('project.show');
        Route::get('/canvas', ProjectCanvas::class)->name('project.canvas');
        Route::get('/edit', ProjectEdit::class)->name('project.edit')->middleware('can.update.resource');
    });
    Route::prefix('project/{project_uuid}/environment/{environment_uuid}')->group(function () {
        Route::get('/', ResourceIndex::class)->name('project.resource.index');
        Route::prefix('cluster-stack/{stack_uuid}')->group(function () {
            Route::get('/', ClusterStackShow::class)->name('project.cluster-stack.show');
            Route::get('/domains', ClusterStackShow::class)->name('project.cluster-stack.domains');
            Route::get('/environment-variables', ClusterStackShow::class)->name('project.cluster-stack.environment-variables');
            Route::get('/storages', ClusterStackShow::class)->name('project.cluster-stack.storages');
            Route::get('/backups', ClusterStackShow::class)->name('project.cluster-stack.backups');
            Route::get('/logs', ClusterStackShow::class)->name('project.cluster-stack.logs');
            Route::get('/terminal', ClusterStackShow::class)->name('project.cluster-stack.terminal')->middleware('can.access.terminal');
            Route::get('/scheduled-tasks', ClusterStackShow::class)->name('project.cluster-stack.scheduled-tasks');
            Route::get('/webhooks', ClusterStackShow::class)->name('project.cluster-stack.webhooks');
            Route::get('/tags', ClusterStackShow::class)->name('project.cluster-stack.tags');
            Route::get('/deployments', ClusterStackShow::class)->name('project.cluster-stack.deployments');
            Route::get('/resource-operations', ClusterStackShow::class)->name('project.cluster-stack.resource-operations');
            Route::get('/danger', ClusterStackShow::class)->name('project.cluster-stack.danger');
        });
        Route::prefix('cluster-application/{workload_uuid}')->group(function () {
            Route::get('/', ClusterApplicationShow::class)->name('project.cluster-application.show');
            Route::get('/domains', ClusterApplicationShow::class)->name('project.cluster-application.domains');
            Route::get('/ports', ClusterApplicationShow::class)->name('project.cluster-application.ports');
            Route::get('/environment-variables', ClusterApplicationShow::class)->name('project.cluster-application.environment-variables');
            Route::get('/storage', ClusterApplicationShow::class)->name('project.cluster-application.storage');
            Route::get('/advanced', ClusterApplicationShow::class)->name('project.cluster-application.advanced');
            Route::get('/healthcheck', ClusterApplicationShow::class)->name('project.cluster-application.healthcheck');
            Route::get('/resource-limits', ClusterApplicationShow::class)->name('project.cluster-application.resource-limits');
            Route::get('/tags', ClusterApplicationShow::class)->name('project.cluster-application.tags');
            Route::get('/deployments', ClusterApplicationShow::class)->name('project.cluster-application.deployments');
            Route::get('/deployments/{deployment_uuid}', ClusterApplicationShow::class)->name('project.cluster-application.deployment.show');
            Route::get('/builds/{build_uuid}', ClusterApplicationShow::class)->name('project.cluster-application.build.show');
            Route::get('/logs', ClusterApplicationShow::class)->name('project.cluster-application.logs');
            Route::get('/metrics', ClusterApplicationShow::class)->name('project.cluster-application.metrics');
            Route::get('/git-source', ClusterApplicationShow::class)->name('project.cluster-application.git-source');
            Route::get('/servers', ClusterApplicationShow::class)->name('project.cluster-application.servers');
            Route::get('/previews', ClusterApplicationShow::class)->name('project.cluster-application.previews');
            Route::get('/webhooks', ClusterApplicationShow::class)->name('project.cluster-application.webhooks');
            Route::get('/backups', ClusterApplicationShow::class)->name('project.cluster-application.backups');
            Route::get('/backups/{backup_uuid}', ClusterApplicationShow::class)->name('project.cluster-application.backup.show');
            Route::get('/scheduled-tasks', ClusterApplicationShow::class)->name('project.cluster-application.scheduled-tasks');
            Route::get('/terminal', ClusterApplicationShow::class)->name('project.cluster-application.terminal')->middleware('can.access.terminal');
            Route::get('/files', ClusterApplicationShow::class)->name('project.cluster-application.files')->middleware('can.access.terminal');
            Route::get('/resource-operations', ClusterApplicationShow::class)->name('project.cluster-application.resource-operations');
            Route::get('/maintenance', ClusterApplicationShow::class)->name('project.cluster-application.maintenance');
            Route::get('/danger', ClusterApplicationShow::class)->name('project.cluster-application.danger');
        });
        Route::get('/clone', ProjectCloneMe::class)->name('project.clone-me')->middleware('can.create.resources');
        Route::get('/new', ResourceCreate::class)->name('project.resource.create')->middleware('can.create.resources');
        Route::get('/edit', EnvironmentEdit::class)->name('project.environment.edit')->middleware('can.update.resource');
        Route::get('/configuration', EnvironmentConfiguration::class)->name('project.environment.configuration');
        Route::get('/canvas', EnvironmentCanvas::class)->name('project.environment.canvas');
    });
    Route::prefix('project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}')->group(function () {
        Route::get('/', ApplicationConfiguration::class)->name('project.application.configuration');
        Route::get('/domains', ApplicationConfiguration::class)->name('project.application.domains');
        Route::get('/maintenance', ApplicationConfiguration::class)->name('project.application.maintenance');
        Route::get('/swarm', ApplicationConfiguration::class)->name('project.application.swarm');
        Route::get('/advanced', ApplicationConfiguration::class)->name('project.application.advanced');
        Route::get('/environment-variables', ApplicationConfiguration::class)->name('project.application.environment-variables');
        Route::get('/persistent-storage', ApplicationConfiguration::class)->name('project.application.persistent-storage');
        Route::get('/backups', ApplicationBackupIndex::class)->name('project.application.backup.index');
        Route::get('/backups/{backup_uuid}', ApplicationBackupShow::class)->name('project.application.backup.show');
        // S3 and retention settings moved into the general page; keep old links working.
        Route::redirect('/backups/{backup_uuid}/s3', '/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}/backups/{backup_uuid}');
        Route::redirect('/backups/{backup_uuid}/retention', '/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}/backups/{backup_uuid}');
        Route::get('/backups/{backup_uuid}/executions', ApplicationBackupShow::class)->name('project.application.backup.executions');
        Route::get('/backups/{backup_uuid}/danger', ApplicationBackupShow::class)->name('project.application.backup.danger');
        Route::get('/source', ApplicationConfiguration::class)->name('project.application.source');
        Route::get('/scaling', ApplicationConfiguration::class)->name('project.application.scaling');
        Route::redirect('/servers', '/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}/scaling');
        Route::get('/scheduled-tasks', ApplicationConfiguration::class)->name('project.application.scheduled-tasks.show');
        Route::get('/webhooks', ApplicationConfiguration::class)->name('project.application.webhooks');
        Route::get('/preview-deployments', ApplicationConfiguration::class)->name('project.application.preview-deployments');
        Route::get('/healthcheck', ApplicationConfiguration::class)->name('project.application.healthcheck');
        Route::get('/rollback', ApplicationConfiguration::class)->name('project.application.rollback');
        Route::get('/resource-limits', ApplicationConfiguration::class)->name('project.application.resource-limits');
        Route::get('/resource-operations', ApplicationConfiguration::class)->name('project.application.resource-operations');
        Route::get('/metrics', ApplicationConfiguration::class)->name('project.application.metrics');
        Route::get('/analytics', ApplicationConfiguration::class)->name('project.application.analytics');
        Route::get('/vulnerabilities', ApplicationConfiguration::class)->name('project.application.vulnerabilities');
        Route::get('/vulnerabilities/sbom/{scan_uuid}/{format}', ImageScanSbomController::class)->name('project.application.vulnerabilities.sbom');
        Route::get('/tags', ApplicationConfiguration::class)->name('project.application.tags');
        Route::get('/danger', ApplicationConfiguration::class)->name('project.application.danger');

        Route::get('/deployment', DeploymentIndex::class)->name('project.application.deployment.index');
        Route::get('/deployment/{deployment_uuid}', DeploymentShow::class)->name('project.application.deployment.show');
        Route::get('/logs', Logs::class)->name('project.application.logs');
        Route::get('/terminal', ExecuteContainerCommand::class)->name('project.application.command')->middleware('can.access.terminal');
        Route::get('/files', FileBrowser::class)->name('project.application.files')->middleware('can.access.terminal');
        // Tasks open in a modal on the list page; keep old links (e.g. notifications) working.
        Route::get('/tasks/{task_uuid}', fn () => redirect()->route('project.application.scheduled-tasks.show', get_route_parameters()))->name('project.application.scheduled-tasks');
    });
    Route::prefix('project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}')->group(function () {
        Route::get('/', DatabaseConfiguration::class)->name('project.database.configuration');
        Route::get('/environment-variables', DatabaseConfiguration::class)->name('project.database.environment-variables');
        Route::get('/servers', DatabaseConfiguration::class)->name('project.database.servers');
        // Import opens in a modal on the backups page; keep old links working.
        Route::redirect('/import-backup', '/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}/backups')->name('project.database.import-backup');
        Route::get('/persistent-storage', DatabaseConfiguration::class)->name('project.database.persistent-storage');
        Route::get('/healthcheck', DatabaseConfiguration::class)->name('project.database.healthcheck');
        Route::get('/webhooks', DatabaseConfiguration::class)->name('project.database.webhooks');
        Route::get('/resource-limits', DatabaseConfiguration::class)->name('project.database.resource-limits');
        Route::get('/resource-operations', DatabaseConfiguration::class)->name('project.database.resource-operations');
        Route::get('/metrics', DatabaseConfiguration::class)->name('project.database.metrics');
        Route::get('/vulnerabilities', DatabaseConfiguration::class)->name('project.database.vulnerabilities');
        Route::get('/vulnerabilities/sbom/{scan_uuid}/{format}', ImageScanSbomController::class)->name('project.database.vulnerabilities.sbom');
        Route::get('/tags', DatabaseConfiguration::class)->name('project.database.tags');
        Route::get('/danger', DatabaseConfiguration::class)->name('project.database.danger');

        Route::get('/logs', Logs::class)->name('project.database.logs');
        Route::get('/terminal', ExecuteContainerCommand::class)->name('project.database.command')->middleware('can.access.terminal');
        Route::get('/files', FileBrowser::class)->name('project.database.files')->middleware('can.access.terminal');
        Route::get('/backups', DatabaseBackupIndex::class)->name('project.database.backup.index');
        // A schedule opens in a modal on the backups page; keep old links to its pages working.
        Route::get('/backups/{backup_uuid}/{section?}', fn (Request $request) => redirect()->route('project.database.backup.index', [
            ...collect($request->route()->parameters())->only(['project_uuid', 'environment_uuid', 'database_uuid'])->all(),
            'schedule' => $request->route('backup_uuid'),
        ]))->whereIn('section', ['executions', 'danger', 's3', 'retention']);
    });
    Route::prefix('project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}')->group(function () {
        Route::get('/', ServiceConfiguration::class)->name('project.service.configuration');
        Route::get('/domains', ServiceConfiguration::class)->name('project.service.domains');
        Route::get('/maintenance', ServiceConfiguration::class)->name('project.service.maintenance');
        Route::get('/logs', Logs::class)->name('project.service.logs');
        Route::get('/analytics', ServiceConfiguration::class)->name('project.service.analytics');
        Route::get('/vulnerabilities', ServiceConfiguration::class)->name('project.service.vulnerabilities');
        Route::get('/vulnerabilities/sbom/{scan_uuid}/{format}', ImageScanSbomController::class)->name('project.service.vulnerabilities.sbom');
        Route::get('/environment-variables', ServiceConfiguration::class)->name('project.service.environment-variables');
        Route::get('/storages', ServiceConfiguration::class)->name('project.service.storages');
        // Import opens in a modal on the backups page; keep old links working.
        Route::redirect('/import-backup', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/storage-backups')->name('project.service.import-backup');
        Route::redirect('/import-backup/{stack_service_uuid}', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups')->name('project.service.import-backup.database');
        Route::get('/storage-backups', Index::class)->name('project.service.volume-backups.index');
        Route::get('/storage-backups/{backup_uuid}', Show::class)->name('project.service.volume-backups.show');
        // S3 and retention settings moved into the general page; keep old links working.
        Route::redirect('/storage-backups/{backup_uuid}/s3', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/storage-backups/{backup_uuid}');
        Route::redirect('/storage-backups/{backup_uuid}/retention', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/storage-backups/{backup_uuid}');
        Route::get('/storage-backups/{backup_uuid}/executions', Show::class)->name('project.service.volume-backups.executions');
        Route::get('/storage-backups/{backup_uuid}/danger', Show::class)->name('project.service.volume-backups.danger');
        Route::get('/scheduled-tasks', ServiceConfiguration::class)->name('project.service.scheduled-tasks.show');
        Route::get('/webhooks', ServiceConfiguration::class)->name('project.service.webhooks');
        Route::get('/resource-operations', ServiceConfiguration::class)->name('project.service.resource-operations');
        Route::get('/tags', ServiceConfiguration::class)->name('project.service.tags');
        Route::get('/danger', ServiceConfiguration::class)->name('project.service.danger');
        Route::get('/template', ServiceConfiguration::class)->name('project.service.template');
        Route::get('/terminal', ExecuteContainerCommand::class)->name('project.service.command')->middleware('can.access.terminal');
        Route::get('/files', FileBrowser::class)->name('project.service.files')->middleware('can.access.terminal');
        Route::get('/{stack_service_uuid}/backups', ServiceDatabaseBackups::class)->name('project.service.database.backups');
        Route::get('/{stack_service_uuid}/backups/{backup_uuid}', ServiceDatabaseBackups::class)->name('project.service.database.backup.show');
        Route::redirect('/{stack_service_uuid}/backups/{backup_uuid}/s3', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups/{backup_uuid}');
        Route::redirect('/{stack_service_uuid}/backups/{backup_uuid}/retention', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups/{backup_uuid}');
        Route::get('/{stack_service_uuid}/backups/{backup_uuid}/executions', ServiceDatabaseBackups::class)->name('project.service.database.backup.executions');
        Route::get('/{stack_service_uuid}/backups/{backup_uuid}/danger', ServiceDatabaseBackups::class)->name('project.service.database.backup.danger');
        Route::redirect('/{stack_service_uuid}/import', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups')->name('project.service.database.import');
        Route::get('/{stack_service_uuid}/advanced', ServiceIndex::class)->name('project.service.index.advanced');
        Route::get('/{stack_service_uuid}', ServiceIndex::class)->name('project.service.index');
        // Tasks open in a modal on the list page; keep old links (e.g. notifications) working.
        Route::get('/tasks/{task_uuid}', fn () => redirect()->route('project.service.scheduled-tasks.show', get_route_parameters()))->name('project.service.scheduled-tasks');
    });

    Route::middleware('access.team-wide')->group(function () {
        Route::get('/servers/new/cluster-server', NodeOnboarding::class)->name('node.onboarding');
        Route::prefix('cluster/{cluster_uuid}')->group(function () {
            Route::get('/', NodeClusterShow::class)->name('node-cluster.show');
            Route::get('/resources', NodeClusterShow::class)->name('node-cluster.resources');
            Route::get('/servers', NodeClusterShow::class)->name('node-cluster.nodes');
            Route::get('/firewall', NodeClusterShow::class)->name('node-cluster.firewall');
            Route::get('/advanced', NodeClusterShow::class)->name('node-cluster.advanced');
            Route::get('/danger', NodeClusterShow::class)->name('node-cluster.delete');
        });
        Route::prefix('cluster-server/{node_uuid}')->group(function () {
            Route::get('/', NodeShow::class)->name('node.show');
            Route::get('/applications', NodeShow::class)->name('node.workloads');
            Route::get('/containers', NodeShow::class)->name('node.containers');
            Route::get('/sentinel', NodeShow::class)->name('node.sentinel');
            Route::get('/metrics', Metrics::class)->name('node.metrics');
            Route::get('/danger', NodeShow::class)->name('node.danger');
            Route::get('/internal-dns', NodeInternalDns::class)->name('node.internal-dns');
            Route::get('/activity', NodeActivity::class)->name('node.activity');
            Route::get('/logs', NodeLogs::class)->name('node.logs');
            Route::get('/terminal', ExecuteContainerCommand::class)->name('node.command')->middleware('can.access.terminal');
        });

        // Cluster pages moved under the Servers view. Keep old bookmarks and notification links working.
        Route::permanentRedirect('/node-clusters', '/servers');
        Route::permanentRedirect('/node-clusters/new-node', '/servers/new/cluster-server');
        Route::permanentRedirect('/node-clusters/{cluster_uuid}', '/cluster/{cluster_uuid}');
        Route::permanentRedirect('/node-clusters/{cluster_uuid}/nodes', '/cluster/{cluster_uuid}/servers');
        Route::permanentRedirect('/node-clusters/{cluster_uuid}/firewall', '/cluster/{cluster_uuid}/firewall');
        Route::permanentRedirect('/node-clusters/{cluster_uuid}/advanced', '/cluster/{cluster_uuid}/advanced');
        Route::permanentRedirect('/node-clusters/{cluster_uuid}/danger', '/cluster/{cluster_uuid}/danger');
        Route::permanentRedirect('/node/{node_uuid}', '/cluster-server/{node_uuid}');
        Route::permanentRedirect('/node/{node_uuid}/workloads', '/cluster-server/{node_uuid}/applications');
        Route::permanentRedirect('/node/{node_uuid}/containers', '/cluster-server/{node_uuid}/containers');
        Route::permanentRedirect('/node/{node_uuid}/sentinel', '/cluster-server/{node_uuid}/sentinel');
        Route::permanentRedirect('/node/{node_uuid}/internal-dns', '/cluster-server/{node_uuid}/internal-dns');
        Route::permanentRedirect('/node/{node_uuid}/logs', '/cluster-server/{node_uuid}/logs');
        Route::permanentRedirect('/node/{node_uuid}/terminal', '/cluster-server/{node_uuid}/terminal');

        Route::get('/servers', ServerIndex::class)->name('server.index');
        Route::get('/servers/canvas', ServerCanvas::class)->name('server.canvas.index');
        Route::get('/registries', ServerDockerRegistries::class)->name('registries.index');
        Route::get('/servers/new', ServerCreatePage::class)->name('server.create')->middleware('can:create,'.Server::class);
        Route::get('/servers/new/{type}/{token_uuid}', ServerCreatePage::class)->name('server.create.token')->middleware('can:create,'.Server::class)->whereIn('type', ['hetzner', 'vultr', 'digital-ocean', 'hostinger']);
        Route::get('/servers/new/{type}', ServerCreatePage::class)->name('server.create.type')->middleware('can:create,'.Server::class)->whereIn('type', ['hetzner', 'vultr', 'digital-ocean', 'hostinger', 'manual']);

        Route::prefix('server/{server_uuid}')->group(function () {
            Route::get('/', ServerShow::class)->name('server.show');
            Route::get('/canvas', ServerCanvas::class)->name('server.canvas');
            Route::get('/advanced', ServerAdvanced::class)->name('server.advanced');
            Route::get('/swarm', ServerSwarm::class)->name('server.swarm');
            Route::get('/sentinel', SentinelShow::class)->name('server.sentinel');
            Route::get('/sentinel/logs', SentinelLogs::class)->name('server.sentinel.logs');
            Route::get('/private-key', PrivateKeyShow::class)->name('server.private-key');
            Route::get('/cloud-provider-token', CloudProviderTokenShow::class)->name('server.cloud-provider-token');
            Route::get('/ca-certificate', CaCertificateShow::class)->name('server.ca-certificate');
            Route::get('/resources', ResourcesShow::class)->name('server.resources');
            Route::get('/cloudflare-tunnel', CloudflareTunnel::class)->name('server.cloudflare-tunnel');
            Route::get('/destinations', ServerDestinations::class)->name('server.destinations');
            Route::get('/log-drains', LogDrains::class)->name('server.log-drains');
            Route::get('/metrics', ServerCharts::class)->name('server.metrics');
            Route::get('/analytics', ServerAnalytics::class)->name('server.analytics');
            Route::get('/danger', DeleteServer::class)->name('server.delete');
            Route::get('/transfer', ServerTransfer::class)->name('server.transfer');
            Route::get('/proxy', ProxyShow::class)->name('server.proxy');
            Route::get('/proxy/certificates', ProxyCertificatesShow::class)->name('server.proxy.certificates');
            Route::get('/proxy/dynamic', ProxyDynamicConfigurations::class)->name('server.proxy.dynamic-confs');
            Route::get('/proxy/logs', ProxyLogs::class)->name('server.proxy.logs');
            Route::get('/terminal', ExecuteContainerCommand::class)->name('server.command')->middleware('can.access.terminal');
            Route::get('/docker-cleanup', DockerCleanup::class)->name('server.docker-cleanup');
            Route::get('/images', DockerImages::class)->name('server.docker-images');
            Route::get('/github-runners', GithubRunners::class)->name('server.github-runners');
            Route::get('/registries', ServerRegistries::class)->name('server.registries')->middleware('can.update.resource');
            Route::get('/security', ServerSecurityIndex::class)->name('server.security')->middleware('can.update.resource');
            Route::get('/security/patches', ServerSecurityPatches::class)->name('server.security.patches')->middleware('can.update.resource');
            Route::get('/security/vulnerabilities', ServerImageScanning::class)->name('server.security.vulnerabilities')->middleware('can.update.resource');
            // Old sub pages. Links in sent notifications still use them.
            Route::get('/security/image-scanning', fn (string $server_uuid) => redirect(route('server.security.vulnerabilities', ['server_uuid' => $server_uuid])))
                ->name('server.security.image-scanning');
            foreach (['terminal-access' => 'server-terminal-access-section', 'host-key' => 'server-host-key-section'] as $page => $section) {
                Route::get("/security/{$page}", fn (string $server_uuid) => redirect(route('server.security', ['server_uuid' => $server_uuid]).'#'.$section))
                    ->name("server.security.{$page}");
            }
        });
        Route::get('/destinations', DestinationIndex::class)->name('destination.index');
        Route::get('/destination/{destination_uuid}', DestinationShow::class)->name('destination.show');
        Route::get('/destination/{destination_uuid}/danger', DestinationShow::class)->name('destination.danger');
        Route::get('/destination/{destination_uuid}/resources', DestinationResources::class)->name('destination.resources');

        Route::get('/security/private-key', SecurityPrivateKeyIndex::class)->name('security.private-key.index');
        // The key page was merged into the list; keep old bookmarks working.
        Route::get('/security/private-key/{private_key_uuid}', fn () => redirect()->route('security.private-key.index'))
            ->name('security.private-key.show');
        // Route::get('/security/private-key/new', SecurityPrivateKeyCreate::class)->name('security.private-key.create');

        Route::get('/security/cloud-tokens', CloudTokens::class)->name('security.cloud-tokens');
        Route::get('/security/integration-tokens', IntegrationTokens::class)->name('security.integration-tokens');
        Route::get('/security/registry-credentials', RegistryCredentials::class)->name('security.registry-credentials');
        Route::get('/security/cloud-tokens/{cloud_token_uuid}', SecurityCloudProviderTokenShow::class)->name('security.cloud-tokens.show');
        Route::get('/security/cloud-init-scripts', CloudInitScripts::class)->name('security.cloud-init-scripts');
        Route::get('/security/cloud-init-scripts/{cloud_init_script_uuid}', SecurityCloudInitScriptShow::class)->name('security.cloud-init-scripts.show');
    });
    Route::get('/security/api-tokens', ApiTokens::class)->name('security.api-tokens');
});

Route::middleware(['auth'])->group(function () {
    Route::get('/select-team', SelectTeam::class)->name('team.select');
});

// Called by the terminal server when a PTY ends, also after a logout. The secret session id authenticates it.
Route::post('/terminal/session/end', function (Request $request, TerminalSessionService $terminalSessionService) {
    $request->validate([
        'session_id' => ['required', 'string', 'size:64'],
        'reason' => ['required', 'string', 'in:exited,disconnected,replaced,rejected,idle,max_duration,revoked'],
    ]);
    $terminalSessionService->end($request->string('session_id')->toString(), $request->string('reason')->toString());

    return response()->noContent();
})->name('terminal.session.end')->withoutMiddleware(VerifyCsrfToken::class);

Route::middleware(['auth', 'access.team-wide'])->group(function () {
    Route::get('/sources', function () {
        $sources = currentTeam()->sources();

        return view('source.all', [
            'sources' => $sources,
        ]);
    })->name('source.all');
    Route::get('/source/github/{github_app_uuid}', GitHubChange::class)->name('source.github.show');
    Route::get('/source/github/{github_app_uuid}/danger', GitHubChange::class)->name('source.github.danger');
    Route::get('/source/github/{github_app_uuid}/permissions', GitHubChange::class)->name('source.github.permissions');
    Route::get('/source/github/{github_app_uuid}/resources', GitHubChange::class)->name('source.github.resources');
    Route::get('/source/gitlab/{gitlab_app_uuid}', GitLabChange::class)->name('source.gitlab.show');
    Route::get('/source/gitea/{gitea_app_uuid}', GiteaChange::class)->name('source.gitea.show');
});

Route::middleware(['auth'])->group(function () {
    Route::post('/upload/backup/{databaseUuid}', [UploadController::class, 'upload'])->name('upload.backup');
    Route::post('/upload/cluster-database/{workloadUuid}', [NodeDatabaseUploadController::class, 'upload'])->name('upload.cluster-database')->middleware('nodes.enabled');
    Route::post('/upload/static-archive', [UploadController::class, 'uploadStaticArchive'])->name('upload.static-archive');
    Route::get('/download/backup/{executionId}', function () {
        try {
            $exeuctionId = request()->route('executionId');
            $execution = ScheduledDatabaseBackupExecution::where('id', $exeuctionId)->firstOrFail();
            $execution_team_id = $execution->scheduledDatabaseBackup->database->team()?->id;
            if (is_null($execution_team_id)) {
                return response()->json(['message' => 'Team not found.'], 404);
            }
            if (RequireTeamTwoFactor::blocks(auth()->user(), [$execution_team_id])) {
                return response()->json(['message' => RequireTeamTwoFactor::MESSAGE], 403);
            }
            if (! auth()->user()->can('manageBackups', $execution->scheduledDatabaseBackup->database)) {
                return response()->json(['message' => 'You need write access on this database to download its backups.'], 403);
            }
            $filename = data_get($execution, 'filename');
            if (! $execution->local_storage_deleted && filled($filename)) {
                if ($execution->scheduledDatabaseBackup->database->getMorphClass() === ServiceDatabase::class) {
                    $server = $execution->scheduledDatabaseBackup->database->service->destination->server;
                } else {
                    $server = $execution->scheduledDatabaseBackup->database->destination->server;
                }

                try {
                    return streamBackupFromServer($server, $filename, 'application/octet-stream');
                } catch (FileNotFoundException) {
                    // Fall back to an S3 copy.
                }
            }

            // Only storages of the team that owns the database can serve the copy.
            $s3Download = is_null($execution_team_id)
                ? null
                : $execution->s3Download($execution_team_id, $execution->scheduledDatabaseBackup->s3_storage_id);
            if ($s3Download) {
                return $s3Download;
            }

            if ($execution->scheduledDatabaseBackup->disable_local_backup && $execution->scheduledDatabaseBackup->save_s3) {
                return response()->json(['message' => 'Backup not available locally, but available on S3.'], 404);
            }

            return response()->json(['message' => 'Backup not found locally on the server.'], 404);
        } catch (Throwable $e) {
            return response()->json(['message' => 'Failed to download backup.'], 500);
        }
    })->name('download.backup');

    Route::get('/download/volume-backup/{executionId}', function () {
        try {
            $execution = ScheduledVolumeBackupExecution::query()
                ->with('scheduledVolumeBackup.backupable.resource')
                ->findOrFail(request()->route('executionId'));
            $execution_team_id = $execution->scheduledVolumeBackup->team_id;
            if (is_null($execution_team_id)) {
                return response()->json(['message' => 'Team not found.'], 404);
            }
            if (RequireTeamTwoFactor::blocks(auth()->user(), [$execution_team_id])) {
                return response()->json(['message' => RequireTeamTwoFactor::MESSAGE], 403);
            }
            $resource = $execution->scheduledVolumeBackup->targetResource();
            if (is_null($resource) || ! auth()->user()->can('update', $resource)) {
                return response()->json(['message' => 'You need write access on this resource to download its backups.'], 403);
            }
            if (blank($execution->filename)) {
                return response()->json(['message' => 'Backup not found locally on the server.'], 404);
            }

            $server = $execution->local_storage_deleted ? null : $execution->scheduledVolumeBackup->server();
            if ($server) {
                try {
                    return streamBackupFromServer($server, $execution->filename, 'application/gzip');
                } catch (FileNotFoundException) {
                    // Fall back to an S3 copy.
                }
            }

            // Only storages of the team that owns the backup can serve the copy.
            $s3Download = $execution->s3Download($execution->scheduledVolumeBackup->team_id, $execution->s3_storage_id);
            if ($s3Download) {
                return $s3Download;
            }

            if (! $execution->local_storage_deleted && ! $server) {
                return response()->json(['message' => 'Server not found.'], 404);
            }

            return response()->json(['message' => 'Backup not found locally on the server.'], 404);
        } catch (Throwable) {
            return response()->json(['message' => 'Failed to download backup.'], 500);
        }
    })->name('download.volume-backup');

});

Route::any('/{any}', function () {
    if (auth()->user()) {
        return redirect(RouteServiceProvider::HOME);
    }

    return redirect()->route('login');
})->where('any', '.*');
