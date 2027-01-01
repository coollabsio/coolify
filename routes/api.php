<?php

use App\Http\Controllers\Api\ApplicationPreviewsController;
use App\Http\Controllers\Api\ApplicationsController;
use App\Http\Controllers\Api\AuditEventsController;
use App\Http\Controllers\Api\CloudInitScriptsController;
use App\Http\Controllers\Api\CloudProviderTokensController;
use App\Http\Controllers\Api\ClusterApplicationPreviewsController;
use App\Http\Controllers\Api\ClusterApplicationsController;
use App\Http\Controllers\Api\ClusterApplicationSettingsController;
use App\Http\Controllers\Api\ClusterDatabaseImportsController;
use App\Http\Controllers\Api\ClusterDatabasesController;
use App\Http\Controllers\Api\ClusterEnvironmentVariablesController;
use App\Http\Controllers\Api\ClusterFilesController;
use App\Http\Controllers\Api\ClusterMovesController;
use App\Http\Controllers\Api\ClustersController;
use App\Http\Controllers\Api\ClusterStacksController;
use App\Http\Controllers\Api\ClusterVolumesController;
use App\Http\Controllers\Api\DatabasesController;
use App\Http\Controllers\Api\DeployController;
use App\Http\Controllers\Api\DestinationsController;
use App\Http\Controllers\Api\DigitalOceanController;
use App\Http\Controllers\Api\DnsController;
use App\Http\Controllers\Api\FluxConnectionEventController;
use App\Http\Controllers\Api\GiteaController;
use App\Http\Controllers\Api\GithubController;
use App\Http\Controllers\Api\GitlabController;
use App\Http\Controllers\Api\HetznerController;
use App\Http\Controllers\Api\HostingerController;
use App\Http\Controllers\Api\InstanceEmailSettingsController;
use App\Http\Controllers\Api\IntegrationTokensController;
use App\Http\Controllers\Api\NotificationsController;
use App\Http\Controllers\Api\OtherController;
use App\Http\Controllers\Api\ProjectConfigController;
use App\Http\Controllers\Api\ProjectController;
use App\Http\Controllers\Api\ResourceMetricsController;
use App\Http\Controllers\Api\ResourcesController;
use App\Http\Controllers\Api\ResourceTrafficController;
use App\Http\Controllers\Api\S3StoragesController;
use App\Http\Controllers\Api\ScheduledTasksController;
use App\Http\Controllers\Api\SecretManagerController;
use App\Http\Controllers\Api\SecurityController;
use App\Http\Controllers\Api\SentinelController;
use App\Http\Controllers\Api\ServerCloudflareTunnelController;
use App\Http\Controllers\Api\ServerDockerCleanupController;
use App\Http\Controllers\Api\ServerDockerRegistriesController;
use App\Http\Controllers\Api\ServerImageScanningController;
use App\Http\Controllers\Api\ServerLogDrainsController;
use App\Http\Controllers\Api\ServerMetricsController;
use App\Http\Controllers\Api\ServerProxyController;
use App\Http\Controllers\Api\ServersController;
use App\Http\Controllers\Api\ServerSentinelController;
use App\Http\Controllers\Api\ServerTransferController;
use App\Http\Controllers\Api\ServiceApplicationsController;
use App\Http\Controllers\Api\ServiceDatabasesController;
use App\Http\Controllers\Api\ServicesController;
use App\Http\Controllers\Api\SharedEnvironmentVariablesController;
use App\Http\Controllers\Api\StaticSiteArchivesController;
use App\Http\Controllers\Api\TagsController;
use App\Http\Controllers\Api\TeamController;
use App\Http\Controllers\Api\TrustedPublisherTokenController;
use App\Http\Controllers\Api\VolumeBackupsController;
use App\Http\Controllers\Api\VulnerabilitiesController;
use App\Http\Controllers\Api\VultrController;
use App\Http\Middleware\ApiAllowed;
use Illuminate\Support\Facades\Route;

Route::get('/health', [OtherController::class, 'healthcheck']);
Route::group([
    'prefix' => 'v1',
], function () {
    Route::get('/health', [OtherController::class, 'healthcheck']);
});

Route::post('/feedback', [OtherController::class, 'feedback'])
    ->middleware('throttle:feedback');

// A CI job exchanges its OIDC ID token for a short-lived API token, so it needs no stored token.
Route::post('/v1/auth/oidc/token', [TrustedPublisherTokenController::class, 'exchange'])
    ->middleware([ApiAllowed::class, 'throttle:trusted-publisher']);

Route::group([
    'middleware' => ['api.ip.allowed', 'auth:sanctum', 'api.token.team', 'api.ability:write'],
    'prefix' => 'v1',
], function () {
    Route::get('/disable', [OtherController::class, 'post_required']);
    Route::post('/disable', [OtherController::class, 'disable_api']);
    Route::post('/mcp/enable', [OtherController::class, 'enable_mcp']);
    Route::post('/mcp/disable', [OtherController::class, 'disable_mcp']);
});
Route::group([
    'middleware' => ['auth:sanctum', 'api.token.team', ApiAllowed::class, 'api.sensitive'],
    'prefix' => 'v1',
], function () {

    Route::get('/version', [OtherController::class, 'version'])->middleware(['api.ability:read']);
    Route::get('/audit-events', [AuditEventsController::class, 'index'])->middleware(['api.ability:read']);

    Route::get('/teams', [TeamController::class, 'teams'])->middleware(['api.ability:read']);
    // Token's team
    Route::get('/team', [TeamController::class, 'current_team'])->middleware(['api.ability:read']);
    Route::patch('/team', [TeamController::class, 'update_current_team'])->middleware(['api.ability:write']);
    Route::get('/team/members', [TeamController::class, 'current_team_members'])->middleware(['api.ability:read']);
    // Deprecated aliases — same handlers as /team and /team/members (remove in a later release)
    Route::get('/teams/current', [TeamController::class, 'current_team'])->middleware(['api.ability:read']);
    Route::get('/teams/current/members', [TeamController::class, 'current_team_members'])->middleware(['api.ability:read']);
    Route::get('/notifications/email', [NotificationsController::class, 'email'])->middleware(['api.ability:read']);
    Route::patch('/notifications/email', [NotificationsController::class, 'update_email'])->middleware(['api.ability:write']);
    Route::get('/notifications/discord', [NotificationsController::class, 'discord'])->middleware(['api.ability:read']);
    Route::patch('/notifications/discord', [NotificationsController::class, 'update_discord'])->middleware(['api.ability:write']);
    Route::get('/notifications/slack', [NotificationsController::class, 'slack'])->middleware(['api.ability:read']);
    Route::patch('/notifications/slack', [NotificationsController::class, 'update_slack'])->middleware(['api.ability:write']);
    Route::get('/notifications/telegram', [NotificationsController::class, 'telegram'])->middleware(['api.ability:read']);
    Route::patch('/notifications/telegram', [NotificationsController::class, 'update_telegram'])->middleware(['api.ability:write']);
    Route::get('/notifications/pushover', [NotificationsController::class, 'pushover'])->middleware(['api.ability:read']);
    Route::patch('/notifications/pushover', [NotificationsController::class, 'update_pushover'])->middleware(['api.ability:write']);
    Route::get('/notifications/ntfy', [NotificationsController::class, 'ntfy'])->middleware(['api.ability:read']);
    Route::patch('/notifications/ntfy', [NotificationsController::class, 'update_ntfy'])->middleware(['api.ability:write']);
    Route::get('/notifications/gotify', [NotificationsController::class, 'gotify'])->middleware(['api.ability:read']);
    Route::patch('/notifications/gotify', [NotificationsController::class, 'update_gotify'])->middleware(['api.ability:write']);
    Route::get('/notifications/webhook', [NotificationsController::class, 'webhook'])->middleware(['api.ability:read']);
    Route::patch('/notifications/webhook', [NotificationsController::class, 'update_webhook'])->middleware(['api.ability:write']);
    Route::get('/settings/email', [InstanceEmailSettingsController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/settings/email', [InstanceEmailSettingsController::class, 'update'])->middleware(['api.ability:write:sensitive']);
    Route::get('/team/envs', [SharedEnvironmentVariablesController::class, 'team_envs'])->middleware(['api.ability:read']);
    Route::post('/team/envs', [SharedEnvironmentVariablesController::class, 'team_create_env'])->middleware(['api.ability:write']);
    Route::patch('/team/envs/{env_id}', [SharedEnvironmentVariablesController::class, 'team_update_env'])->middleware(['api.ability:write']);
    Route::delete('/team/envs/{env_id}', [SharedEnvironmentVariablesController::class, 'team_delete_env'])->middleware(['api.ability:delete']);
    Route::get('/teams/{id}', [TeamController::class, 'team_by_id'])->middleware(['api.ability:read']);
    Route::get('/teams/{id}/members', [TeamController::class, 'members_by_id'])->middleware(['api.ability:read']);

    Route::get('/projects', [ProjectController::class, 'projects'])->middleware(['api.ability:read']);
    Route::get('/projects/{uuid}', [ProjectController::class, 'project_by_uuid'])->middleware(['api.ability:read']);
    Route::get('/projects/{uuid}/environments', [ProjectController::class, 'get_environments'])->middleware(['api.ability:read']);
    // Shared project/environment envs must be registered before the catch-all environment route.
    Route::get('/projects/{uuid}/envs', [SharedEnvironmentVariablesController::class, 'project_envs'])->middleware(['api.ability:read']);
    Route::post('/projects/{uuid}/envs', [SharedEnvironmentVariablesController::class, 'project_create_env'])->middleware(['api.ability:write']);
    Route::patch('/projects/{uuid}/envs/{env_id}', [SharedEnvironmentVariablesController::class, 'project_update_env'])->middleware(['api.ability:write']);
    Route::delete('/projects/{uuid}/envs/{env_id}', [SharedEnvironmentVariablesController::class, 'project_delete_env'])->middleware(['api.ability:delete']);
    Route::get('/projects/{uuid}/environments/{environment_name_or_uuid}/envs', [SharedEnvironmentVariablesController::class, 'environment_envs'])->middleware(['api.ability:read']);
    Route::post('/projects/{uuid}/environments/{environment_name_or_uuid}/envs', [SharedEnvironmentVariablesController::class, 'environment_create_env'])->middleware(['api.ability:write']);
    Route::patch('/projects/{uuid}/environments/{environment_name_or_uuid}/envs/{env_id}', [SharedEnvironmentVariablesController::class, 'environment_update_env'])->middleware(['api.ability:write']);
    Route::delete('/projects/{uuid}/environments/{environment_name_or_uuid}/envs/{env_id}', [SharedEnvironmentVariablesController::class, 'environment_delete_env'])->middleware(['api.ability:delete']);
    Route::get('/projects/{uuid}/{environment_name_or_uuid}', [ProjectController::class, 'environment_details'])->middleware(['api.ability:read']);
    Route::post('/projects/{uuid}/environments', [ProjectController::class, 'create_environment'])->middleware(['api.ability:write']);
    Route::patch('/projects/{uuid}/environments/{environment_name_or_uuid}', [ProjectController::class, 'update_environment'])->middleware(['api.ability:write']);
    Route::delete('/projects/{uuid}/environments/{environment_name_or_uuid}', [ProjectController::class, 'delete_environment'])->middleware(['api.ability:delete']);

    Route::post('/projects', [ProjectController::class, 'create_project'])->middleware(['api.ability:write']);
    Route::patch('/projects/{uuid}', [ProjectController::class, 'update_project'])->middleware(['api.ability:write']);
    Route::delete('/projects/{uuid}', [ProjectController::class, 'delete_project'])->middleware(['api.ability:delete']);

    Route::get('/security/keys', [SecurityController::class, 'keys'])->middleware(['api.ability:read']);
    Route::post('/security/keys', [SecurityController::class, 'create_key'])->middleware(['api.ability:write']);

    Route::get('/security/keys/{uuid}', [SecurityController::class, 'key_by_uuid'])->middleware(['api.ability:read']);
    Route::patch('/security/keys/{uuid}', [SecurityController::class, 'update_key'])->middleware(['api.ability:write']);
    Route::delete('/security/keys/{uuid}', [SecurityController::class, 'delete_key'])->middleware(['api.ability:delete']);
    Route::get('/security/integration-tokens', [IntegrationTokensController::class, 'index'])->middleware(['api.ability:read']);
    Route::post('/security/integration-tokens', [IntegrationTokensController::class, 'store'])->middleware(['api.ability:write']);
    Route::get('/security/integration-tokens/{uuid}', [IntegrationTokensController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/security/integration-tokens/{uuid}', [IntegrationTokensController::class, 'update'])->middleware(['api.ability:write']);
    Route::delete('/security/integration-tokens/{uuid}', [IntegrationTokensController::class, 'destroy'])->middleware(['api.ability:delete']);
    Route::post('/security/integration-tokens/{uuid}/sync-zones', [IntegrationTokensController::class, 'syncZones'])->middleware(['api.ability:write']);
    Route::get('/dns/zones', [DnsController::class, 'zones'])->middleware(['api.ability:read']);

    Route::get('/cloud-tokens', [CloudProviderTokensController::class, 'index'])->middleware(['api.ability:read']);
    Route::post('/cloud-tokens', [CloudProviderTokensController::class, 'store'])->middleware(['api.ability:write']);
    Route::get('/cloud-tokens/{uuid}', [CloudProviderTokensController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/cloud-tokens/{uuid}', [CloudProviderTokensController::class, 'update'])->middleware(['api.ability:write']);
    Route::delete('/cloud-tokens/{uuid}', [CloudProviderTokensController::class, 'destroy'])->middleware(['api.ability:delete']);
    Route::post('/cloud-tokens/{uuid}/validate', [CloudProviderTokensController::class, 'validateToken'])->middleware(['api.ability:write']);

    Route::get('/cloud-init-scripts', [CloudInitScriptsController::class, 'index'])->middleware(['api.ability:read']);
    Route::post('/cloud-init-scripts', [CloudInitScriptsController::class, 'store'])->middleware(['api.ability:write']);
    Route::get('/cloud-init-scripts/{uuid}', [CloudInitScriptsController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/cloud-init-scripts/{uuid}', [CloudInitScriptsController::class, 'update'])->middleware(['api.ability:write']);
    Route::delete('/cloud-init-scripts/{uuid}', [CloudInitScriptsController::class, 'destroy'])->middleware(['api.ability:delete']);

    Route::get('/s3-storages', [S3StoragesController::class, 'index'])->middleware(['api.ability:read']);
    Route::post('/s3-storages', [S3StoragesController::class, 'store'])->middleware(['api.ability:write']);
    Route::get('/s3-storages/{uuid}', [S3StoragesController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/s3-storages/{uuid}', [S3StoragesController::class, 'update'])->middleware(['api.ability:write']);
    Route::delete('/s3-storages/{uuid}', [S3StoragesController::class, 'destroy'])->middleware(['api.ability:delete']);
    Route::post('/s3-storages/{uuid}/validate', [S3StoragesController::class, 'validateStorage'])->middleware(['api.ability:write']);

    Route::get('/deploy', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::post('/deploy', [DeployController::class, 'deploy'])->middleware(['api.ability:deploy']);
    Route::get('/deployments', [DeployController::class, 'deployments'])->middleware(['api.ability:read']);
    Route::get('/deployments/{uuid}', [DeployController::class, 'deployment_by_uuid'])->middleware(['api.ability:read']);
    Route::post('/deployments/{uuid}/cancel', [DeployController::class, 'cancel_deployment'])->middleware(['api.ability:deploy']);
    Route::get('/deployments/applications/{uuid}', [DeployController::class, 'get_application_deployments'])->middleware(['api.ability:read']);
    // Cluster resources (decision 0029). They do not exist while Nodes are off and no Node exists.
    // Routes that add a cluster, Node, workload, preview, volume, backup schedule, scheduled task, or firewall rule
    // also use `nodes.enabled:create`, like the UI.
    Route::middleware('nodes.enabled')->group(function () {
        Route::get('/cluster-applications/{uuid}/previews', [ClusterApplicationPreviewsController::class, 'index'])->middleware(['api.ability:read']);
        Route::post('/cluster-applications/{uuid}/previews', [ClusterApplicationPreviewsController::class, 'deploy'])->middleware(['api.ability:deploy', 'nodes.enabled:create']);
        Route::patch('/cluster-applications/{uuid}/domains', [ClusterApplicationSettingsController::class, 'domains'])->middleware(['api.ability:write']);
        Route::patch('/cluster-applications/{uuid}/resources', [ClusterApplicationSettingsController::class, 'resources'])->middleware(['api.ability:write']);
        Route::get('/cluster-applications/{uuid}/ports', [ClusterApplicationSettingsController::class, 'ports'])->middleware(['api.ability:read']);
        Route::post('/cluster-applications/{uuid}/ports', [ClusterApplicationSettingsController::class, 'publishPort'])->middleware(['api.ability:write']);
        Route::delete('/cluster-applications/{uuid}/ports/{port_uuid}', [ClusterApplicationSettingsController::class, 'removePort'])->middleware(['api.ability:delete']);
        Route::post('/applications/{uuid}/move-to-cluster', [ClusterMovesController::class, 'application'])->middleware(['api.ability:write', 'api.ability:deploy', 'api.ability:delete', 'nodes.enabled:create']);
        Route::post('/services/{uuid}/move-to-cluster', [ClusterMovesController::class, 'service'])->middleware(['api.ability:write', 'api.ability:deploy', 'api.ability:delete', 'nodes.enabled:create']);
        Route::post('/databases/{uuid}/move-to-cluster', [ClusterMovesController::class, 'database'])->middleware(['api.ability:write', 'api.ability:deploy', 'api.ability:delete', 'nodes.enabled:create']);
        Route::get('/cluster-moves/{uuid}', [ClusterMovesController::class, 'show'])->middleware(['api.ability:read']);
        Route::post('/cluster-moves/{uuid}/move-back', [ClusterMovesController::class, 'moveBack'])->middleware(['api.ability:write', 'api.ability:deploy']);
        Route::post('/cluster-applications/{uuid}/move', [ClusterApplicationSettingsController::class, 'move'])->middleware(['api.ability:write', 'api.ability:deploy']);
        Route::get('/cluster-applications/{uuid}/logs', [ClusterApplicationSettingsController::class, 'logs'])->middleware(['api.ability:read:sensitive']);
        Route::get('/cluster-applications', [ClusterApplicationsController::class, 'index'])->middleware(['api.ability:read']);
        Route::get('/cluster-applications/{uuid}', [ClusterApplicationsController::class, 'show'])->middleware(['api.ability:read']);
        Route::post('/cluster-applications/docker-image', [ClusterApplicationsController::class, 'createDockerImage'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::post('/cluster-applications/public', [ClusterApplicationsController::class, 'createPublic'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::post('/cluster-applications/private-github-app', [ClusterApplicationsController::class, 'createPrivateGithubApp'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::post('/cluster-applications/private-gitlab-app', [ClusterApplicationsController::class, 'createPrivateGitlabApp'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::post('/cluster-applications/private-gitea-app', [ClusterApplicationsController::class, 'createPrivateGiteaApp'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::post('/cluster-applications/private-deploy-key', [ClusterApplicationsController::class, 'createPrivateDeployKey'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::get('/cluster-applications/{uuid}/files', [ClusterFilesController::class, 'show'])->defaults('cluster_kind', 'application')->middleware(['api.ability:read']);
        Route::patch('/cluster-applications/{uuid}/files', [ClusterFilesController::class, 'update'])->defaults('cluster_kind', 'application')->middleware(['api.ability:write']);
        Route::get('/cluster-databases/{uuid}/files', [ClusterFilesController::class, 'show'])->defaults('cluster_kind', 'database')->middleware(['api.ability:read']);
        Route::patch('/cluster-databases/{uuid}/files', [ClusterFilesController::class, 'update'])->defaults('cluster_kind', 'database')->middleware(['api.ability:write']);
        Route::post('/cluster-applications/dockerfile', [ClusterApplicationsController::class, 'createDockerfile'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::patch('/cluster-applications/{uuid}', [ClusterApplicationsController::class, 'update'])->middleware(['api.ability:write']);
        Route::delete('/cluster-applications/{uuid}', [ClusterApplicationsController::class, 'destroy'])->middleware(['api.ability:delete']);
        Route::post('/cluster-applications/{uuid}/deploy', [ClusterApplicationsController::class, 'deploy'])->middleware(['api.ability:deploy']);
        Route::post('/cluster-applications/{uuid}/start', [ClusterApplicationsController::class, 'start'])->middleware(['api.ability:deploy']);
        Route::post('/cluster-applications/{uuid}/stop', [ClusterApplicationsController::class, 'stop'])->middleware(['api.ability:deploy']);
        Route::post('/cluster-applications/{uuid}/restart', [ClusterApplicationsController::class, 'restart'])->middleware(['api.ability:deploy']);
        Route::get('/cluster-applications/{uuid}/revisions', [ClusterApplicationsController::class, 'revisions'])->middleware(['api.ability:read']);
        Route::post('/cluster-applications/{uuid}/rollback', [ClusterApplicationsController::class, 'rollback'])->middleware(['api.ability:deploy']);
        Route::get('/cluster-databases', [ClusterDatabasesController::class, 'index'])->middleware(['api.ability:read']);
        Route::get('/cluster-databases/{uuid}', [ClusterDatabasesController::class, 'show'])->middleware(['api.ability:read']);
        Route::post('/cluster-databases/{engine}', [ClusterDatabasesController::class, 'store'])
            ->whereIn('engine', ['postgresql', 'mysql', 'mariadb', 'mongodb', 'redis', 'keydb', 'dragonfly', 'clickhouse'])
            ->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::patch('/cluster-databases/{uuid}', [ClusterDatabasesController::class, 'update'])->middleware(['api.ability:write']);
        Route::delete('/cluster-databases/{uuid}', [ClusterDatabasesController::class, 'destroy'])->middleware(['api.ability:delete']);
        Route::post('/cluster-databases/{uuid}/start', [ClusterDatabasesController::class, 'start'])->middleware(['api.ability:deploy']);
        Route::post('/cluster-databases/{uuid}/stop', [ClusterDatabasesController::class, 'stop'])->middleware(['api.ability:deploy']);
        Route::post('/cluster-databases/{uuid}/restart', [ClusterDatabasesController::class, 'restart'])->middleware(['api.ability:deploy']);
        Route::get('/cluster-databases/{uuid}/backups', [ClusterDatabasesController::class, 'backups'])->middleware(['api.ability:read']);
        Route::post('/cluster-databases/{uuid}/backups', [ClusterDatabasesController::class, 'createBackup'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::patch('/cluster-databases/{uuid}/backups/{backup_uuid}', [ClusterDatabasesController::class, 'updateBackup'])->middleware(['api.ability:write']);
        Route::delete('/cluster-databases/{uuid}/backups/{backup_uuid}', [ClusterDatabasesController::class, 'deleteBackup'])->middleware(['api.ability:delete']);
        Route::post('/cluster-databases/{uuid}/backups/{backup_uuid}/run', [ClusterDatabasesController::class, 'runBackup'])->middleware(['api.ability:write', 'api.ability:deploy']);
        Route::get('/cluster-databases/{uuid}/backups/{backup_uuid}/executions', [ClusterDatabasesController::class, 'backupExecutions'])->middleware(['api.ability:read']);
        Route::post('/cluster-databases/{uuid}/imports/uploads', [ClusterDatabaseImportsController::class, 'upload'])->middleware(['api.ability:write'])->name('api.cluster-databases.imports.upload');
        Route::post('/cluster-databases/{uuid}/imports', [ClusterDatabaseImportsController::class, 'store'])->middleware(['api.ability:write'])->name('api.cluster-databases.imports.store');
        Route::get('/cluster-databases/{uuid}/imports/{import_id}', [ClusterDatabaseImportsController::class, 'show'])->middleware(['api.ability:read'])->whereUuid('import_id')->name('api.cluster-databases.imports.show');
        Route::get('/cluster-applications/{uuid}/envs', [ClusterEnvironmentVariablesController::class, 'index'])
            ->defaults('cluster_kind', 'application')
            ->middleware(['api.ability:read']);
        Route::get('/cluster-databases/{uuid}/envs', [ClusterEnvironmentVariablesController::class, 'index'])
            ->defaults('cluster_kind', 'database')
            ->middleware(['api.ability:read']);
        Route::get('/cluster-stacks/{uuid}/envs', [ClusterEnvironmentVariablesController::class, 'index'])
            ->defaults('cluster_kind', 'stack')
            ->middleware(['api.ability:read']);
        Route::post('/cluster-applications/{uuid}/envs', [ClusterEnvironmentVariablesController::class, 'store'])
            ->defaults('cluster_kind', 'application')
            ->middleware(['api.ability:write']);
        Route::post('/cluster-databases/{uuid}/envs', [ClusterEnvironmentVariablesController::class, 'store'])
            ->defaults('cluster_kind', 'database')
            ->middleware(['api.ability:write']);
        Route::post('/cluster-stacks/{uuid}/envs', [ClusterEnvironmentVariablesController::class, 'store'])
            ->defaults('cluster_kind', 'stack')
            ->middleware(['api.ability:write']);
        Route::patch('/cluster-applications/{uuid}/envs', [ClusterEnvironmentVariablesController::class, 'update'])
            ->defaults('cluster_kind', 'application')
            ->middleware(['api.ability:write']);
        Route::patch('/cluster-databases/{uuid}/envs', [ClusterEnvironmentVariablesController::class, 'update'])
            ->defaults('cluster_kind', 'database')
            ->middleware(['api.ability:write']);
        Route::patch('/cluster-stacks/{uuid}/envs', [ClusterEnvironmentVariablesController::class, 'update'])
            ->defaults('cluster_kind', 'stack')
            ->middleware(['api.ability:write']);
        Route::patch('/cluster-applications/{uuid}/envs/bulk', [ClusterEnvironmentVariablesController::class, 'bulk'])
            ->defaults('cluster_kind', 'application')
            ->middleware(['api.ability:write']);
        Route::patch('/cluster-databases/{uuid}/envs/bulk', [ClusterEnvironmentVariablesController::class, 'bulk'])
            ->defaults('cluster_kind', 'database')
            ->middleware(['api.ability:write']);
        Route::patch('/cluster-stacks/{uuid}/envs/bulk', [ClusterEnvironmentVariablesController::class, 'bulk'])
            ->defaults('cluster_kind', 'stack')
            ->middleware(['api.ability:write']);
        Route::delete('/cluster-applications/{uuid}/envs/{env_uuid}', [ClusterEnvironmentVariablesController::class, 'destroy'])
            ->defaults('cluster_kind', 'application')
            ->middleware(['api.ability:delete']);
        Route::delete('/cluster-databases/{uuid}/envs/{env_uuid}', [ClusterEnvironmentVariablesController::class, 'destroy'])
            ->defaults('cluster_kind', 'database')
            ->middleware(['api.ability:delete']);
        Route::delete('/cluster-stacks/{uuid}/envs/{env_uuid}', [ClusterEnvironmentVariablesController::class, 'destroy'])
            ->defaults('cluster_kind', 'stack')
            ->middleware(['api.ability:delete']);
        foreach (['cluster-applications' => 'application', 'cluster-databases' => 'database', 'cluster-stacks' => 'stack'] as $clusterPrefix => $clusterKind) {
            Route::get("/{$clusterPrefix}/{uuid}/volumes", [ClusterVolumesController::class, 'listVolumes'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:read']);
            Route::post("/{$clusterPrefix}/{uuid}/volumes", [ClusterVolumesController::class, 'createVolume'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:write', 'nodes.enabled:create']);
            Route::patch("/{$clusterPrefix}/{uuid}/volumes/{volume_uuid}", [ClusterVolumesController::class, 'updateVolume'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:write']);
            Route::delete("/{$clusterPrefix}/{uuid}/volumes/{volume_uuid}", [ClusterVolumesController::class, 'deleteVolume'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:delete']);
            Route::get("/{$clusterPrefix}/{uuid}/volume-backups", [ClusterVolumesController::class, 'listBackups'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:read']);
            Route::post("/{$clusterPrefix}/{uuid}/volume-backups", [ClusterVolumesController::class, 'createBackup'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:write', 'nodes.enabled:create']);
            Route::patch("/{$clusterPrefix}/{uuid}/volume-backups/{backup_uuid}", [ClusterVolumesController::class, 'updateBackup'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:write']);
            Route::delete("/{$clusterPrefix}/{uuid}/volume-backups/{backup_uuid}", [ClusterVolumesController::class, 'deleteBackup'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:delete']);
            Route::post("/{$clusterPrefix}/{uuid}/volume-backups/{backup_uuid}/run", [ClusterVolumesController::class, 'runBackup'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:write', 'api.ability:deploy']);
            Route::get("/{$clusterPrefix}/{uuid}/volume-backups/{backup_uuid}/executions", [ClusterVolumesController::class, 'backupExecutions'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:read']);
            Route::get("/{$clusterPrefix}/{uuid}/scheduled-tasks", [ScheduledTasksController::class, 'clusterTasks'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:read']);
            Route::post("/{$clusterPrefix}/{uuid}/scheduled-tasks", [ScheduledTasksController::class, 'createClusterTask'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:write', 'nodes.enabled:create']);
            Route::patch("/{$clusterPrefix}/{uuid}/scheduled-tasks/{task_uuid}", [ScheduledTasksController::class, 'updateClusterTask'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:write']);
            Route::delete("/{$clusterPrefix}/{uuid}/scheduled-tasks/{task_uuid}", [ScheduledTasksController::class, 'deleteClusterTask'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:delete']);
            Route::get("/{$clusterPrefix}/{uuid}/scheduled-tasks/{task_uuid}/executions", [ScheduledTasksController::class, 'clusterTaskExecutions'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:read']);
            Route::post("/{$clusterPrefix}/{uuid}/scheduled-tasks/{task_uuid}/execute", [ScheduledTasksController::class, 'executeClusterTask'])->defaults('cluster_kind', $clusterKind)->middleware(['api.ability:deploy']);
        }
        Route::get('/cluster-stacks', [ClusterStacksController::class, 'index'])->middleware(['api.ability:read']);
        Route::get('/cluster-stacks/{uuid}', [ClusterStacksController::class, 'show'])->middleware(['api.ability:read']);
        Route::get('/cluster-stacks/{uuid}/services', [ClusterStacksController::class, 'services'])->middleware(['api.ability:read']);
        Route::patch('/cluster-stacks/{uuid}/services/{service}', [ClusterStacksController::class, 'updateServiceReplicas'])->middleware(['api.ability:write', 'api.ability:deploy']);
        Route::post('/cluster-stacks/template', [ClusterStacksController::class, 'createTemplate'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::post('/cluster-stacks/git', [ClusterStacksController::class, 'createGit'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::patch('/cluster-stacks/{uuid}', [ClusterStacksController::class, 'update'])->middleware(['api.ability:write']);
        Route::delete('/cluster-stacks/{uuid}', [ClusterStacksController::class, 'destroy'])->middleware(['api.ability:delete']);
        Route::get('/cluster-stacks/{uuid}/deployments', [ClusterStacksController::class, 'deployments'])->middleware(['api.ability:read']);
        Route::post('/cluster-stacks/{uuid}/deploy', [ClusterStacksController::class, 'deploy'])->middleware(['api.ability:deploy']);
        Route::post('/cluster-stacks/{uuid}/start', [ClusterStacksController::class, 'start'])->middleware(['api.ability:deploy']);
        Route::post('/cluster-stacks/{uuid}/stop', [ClusterStacksController::class, 'stop'])->middleware(['api.ability:deploy']);
        Route::post('/cluster-stacks/{uuid}/restart', [ClusterStacksController::class, 'restart'])->middleware(['api.ability:deploy']);
        Route::get('/clusters', [ClustersController::class, 'index'])->middleware(['api.ability:read']);
        Route::get('/clusters/{uuid}', [ClustersController::class, 'show'])->middleware(['api.ability:read']);
        Route::post('/clusters', [ClustersController::class, 'store'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::patch('/clusters/{uuid}', [ClustersController::class, 'update'])->middleware(['api.ability:write']);
        Route::delete('/clusters/{uuid}', [ClustersController::class, 'destroy'])->middleware(['api.ability:delete']);
        Route::post('/clusters/{uuid}/servers', [ClustersController::class, 'addServer'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::delete('/clusters/{uuid}/servers/{server_uuid}', [ClustersController::class, 'removeServer'])->middleware(['api.ability:delete']);
        Route::get('/clusters/{uuid}/firewall-rules', [ClustersController::class, 'firewallRules'])->middleware(['api.ability:read']);
        Route::post('/clusters/{uuid}/firewall-rules', [ClustersController::class, 'addFirewallRule'])->middleware(['api.ability:write', 'nodes.enabled:create']);
        Route::delete('/clusters/{uuid}/firewall-rules/{rule_uuid}', [ClustersController::class, 'deleteFirewallRule'])->middleware(['api.ability:delete']);
        Route::post('/clusters/{uuid}/network/reconcile', [ClustersController::class, 'reconcileNetwork'])->middleware(['api.ability:write']);
        Route::post('/clusters/{uuid}/network/repair', [ClustersController::class, 'repairNetwork'])->middleware(['api.ability:write']);
        Route::post('/clusters/{uuid}/sentinel/upgrade', [ClustersController::class, 'upgradeClusterSentinel'])->middleware(['api.ability:write']);
        Route::get('/nodes', [ClustersController::class, 'nodes'])->middleware(['api.ability:read']);
        Route::get('/nodes/{uuid}', [ClustersController::class, 'node'])->middleware(['api.ability:read']);
        Route::delete('/nodes/{uuid}', [ClustersController::class, 'destroyNode'])->middleware(['api.ability:delete']);
        Route::patch('/nodes/{uuid}/roles', [ClustersController::class, 'roles'])->middleware(['api.ability:write']);
        Route::patch('/nodes/{uuid}/builds', [ClustersController::class, 'builds'])->middleware(['api.ability:write']);
        Route::post('/nodes/{uuid}/image-cleanup', [ClustersController::class, 'cleanupImages'])->middleware(['api.ability:write']);
        Route::post('/nodes/{uuid}/sentinel/upgrade', [ClustersController::class, 'upgradeSentinel'])->middleware(['api.ability:write']);
    });

    Route::get('/servers', [ServersController::class, 'servers'])->middleware(['api.ability:read']);
    Route::get('/servers/{uuid}', [ServersController::class, 'server_by_uuid'])->middleware(['api.ability:read']);
    Route::get('/servers/{uuid}/domains', [ServersController::class, 'domains_by_server'])->middleware(['api.ability:read']);
    Route::get('/servers/{uuid}/resources', [ServersController::class, 'resources_by_server'])->middleware(['api.ability:read']);
    Route::get('/servers/{uuid}/envs', [SharedEnvironmentVariablesController::class, 'server_envs'])->middleware(['api.ability:read']);
    Route::post('/servers/{uuid}/envs', [SharedEnvironmentVariablesController::class, 'server_create_env'])->middleware(['api.ability:write']);
    Route::patch('/servers/{uuid}/envs/{env_id}', [SharedEnvironmentVariablesController::class, 'server_update_env'])->middleware(['api.ability:write']);
    Route::delete('/servers/{uuid}/envs/{env_id}', [SharedEnvironmentVariablesController::class, 'server_delete_env'])->middleware(['api.ability:delete']);

    // Server subsystem APIs (Docker cleanup, log drains, Sentinel, Cloudflare Tunnel).
    Route::get('/servers/{uuid}/docker-cleanup', [ServerDockerCleanupController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/servers/{uuid}/docker-cleanup', [ServerDockerCleanupController::class, 'update'])->middleware(['api.ability:write']);
    Route::post('/servers/{uuid}/docker-cleanup/run', [ServerDockerCleanupController::class, 'run'])->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::get('/servers/{uuid}/docker-cleanup/executions', [ServerDockerCleanupController::class, 'executions'])->middleware(['api.ability:read']);

    Route::get('/servers/{uuid}/log-drains', [ServerLogDrainsController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/servers/{uuid}/log-drains', [ServerLogDrainsController::class, 'update'])->middleware(['api.ability:write', 'api.ability:deploy']);

    Route::get('/servers/{uuid}/metrics', [ServerMetricsController::class, 'show'])->middleware(['api.ability:read']);
    Route::get('/servers/{uuid}/sentinel', [ServerSentinelController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/servers/{uuid}/sentinel', [ServerSentinelController::class, 'update'])->middleware(['api.ability:write', 'api.ability:deploy']);

    Route::get('/servers/{uuid}/image-scanning', [ServerImageScanningController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/servers/{uuid}/image-scanning', [ServerImageScanningController::class, 'update'])->middleware(['api.ability:write']);

    Route::get('/servers/{uuid}/cloudflare-tunnel', [ServerCloudflareTunnelController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/servers/{uuid}/cloudflare-tunnel', [ServerCloudflareTunnelController::class, 'update'])->middleware(['api.ability:write']);
    Route::post('/servers/{uuid}/cloudflare-tunnel/enable', [ServerCloudflareTunnelController::class, 'enable'])->middleware(['api.ability:write']);
    Route::post('/servers/{uuid}/cloudflare-tunnel/disable', [ServerCloudflareTunnelController::class, 'disable'])->middleware(['api.ability:write']);

    // Destinations — REST surface for the Coolify "Destinations" UI section (added).
    Route::get('/destinations', [DestinationsController::class, 'index'])->middleware(['api.ability:read']);
    Route::get('/destinations/{uuid}', [DestinationsController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/destinations/{uuid}', [DestinationsController::class, 'update'])->middleware(['api.ability:write']);
    Route::delete('/destinations/{uuid}', [DestinationsController::class, 'delete'])->middleware(['api.ability:delete']);
    Route::get('/servers/{server_uuid}/destinations', [DestinationsController::class, 'index_by_server'])->middleware(['api.ability:read']);
    Route::post('/servers/{server_uuid}/destinations', [DestinationsController::class, 'create'])->middleware(['api.ability:write']);

    Route::get('/servers/{uuid}/validate', [OtherController::class, 'post_required'])->middleware(['api.ability:write']);
    Route::post('/servers/{uuid}/validate', [ServersController::class, 'validate_server'])->middleware(['api.ability:write']);
    Route::post('/servers/{uuid}/host-key/reset', [ServersController::class, 'reset_host_key'])->middleware(['api.ability:write']);
    Route::post('/servers/{uuid}/previous-ip/restore', [ServersController::class, 'restore_previous_ip'])->middleware(['api.ability:write']);
    Route::post('/servers/{uuid}/exec', [ServersController::class, 'execute_command'])->middleware(['api.ability:terminal', 'terminal.team.enabled', 'throttle:terminal-api-exec']);

    Route::get('/servers/{uuid}/registries', [ServerDockerRegistriesController::class, 'index'])->middleware(['api.ability:read:sensitive']);
    Route::post('/servers/{uuid}/registries', [ServerDockerRegistriesController::class, 'login'])->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::post('/servers/{uuid}/registries/{registry}/check', [ServerDockerRegistriesController::class, 'check'])->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::delete('/servers/{uuid}/registries/{registry}', [ServerDockerRegistriesController::class, 'logout'])->middleware(['api.ability:delete', 'api.ability:deploy']);

    Route::get('/servers/{uuid}/proxy', [ServerProxyController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/servers/{uuid}/proxy', [ServerProxyController::class, 'update'])->middleware(['api.ability:write']);
    Route::put('/servers/{uuid}/proxy/configuration', [ServerProxyController::class, 'saveConfiguration'])->middleware(['api.ability:write']);
    Route::post('/servers/{uuid}/proxy/restart', [ServerProxyController::class, 'restart'])->middleware(['api.ability:deploy']);

    Route::post('/servers', [ServersController::class, 'create_server'])->middleware(['api.ability:write']);
    Route::get('/servers/import/check', [ServerTransferController::class, 'check'])->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::post('/servers/import', [ServerTransferController::class, 'import'])->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::get('/servers/{uuid}/transfer', [ServerTransferController::class, 'status'])->middleware(['api.ability:read,write']);
    Route::post('/servers/{uuid}/transfer/complete', [ServerTransferController::class, 'complete'])->middleware(['api.ability:write']);
    Route::post('/servers/{uuid}/migrate', [ServerTransferController::class, 'migrate'])->middleware(['api.ability:write']);
    Route::patch('/servers/{uuid}', [ServersController::class, 'update_server'])->middleware(['api.ability:write']);
    Route::delete('/servers/{uuid}', [ServersController::class, 'delete_server'])->middleware(['api.ability:delete']);

    Route::get('/hetzner/locations', [HetznerController::class, 'locations'])->middleware(['api.ability:read']);
    Route::get('/hetzner/server-types', [HetznerController::class, 'serverTypes'])->middleware(['api.ability:read']);
    Route::get('/hetzner/images', [HetznerController::class, 'images'])->middleware(['api.ability:read']);
    Route::get('/hetzner/ssh-keys', [HetznerController::class, 'sshKeys'])->middleware(['api.ability:read']);
    Route::get('/hetzner/firewalls', [HetznerController::class, 'firewalls'])->middleware(['api.ability:read']);
    Route::get('/hetzner/networks', [HetznerController::class, 'networks'])->middleware(['api.ability:read']);
    Route::post('/servers/hetzner', [HetznerController::class, 'createServer'])->middleware(['api.ability:write']);

    Route::get('/vultr/regions', [VultrController::class, 'regions'])->middleware(['api.ability:read']);
    Route::get('/vultr/plans', [VultrController::class, 'plans'])->middleware(['api.ability:read']);
    Route::get('/vultr/os', [VultrController::class, 'operatingSystems'])->middleware(['api.ability:read']);
    Route::get('/vultr/ssh-keys', [VultrController::class, 'sshKeys'])->middleware(['api.ability:read']);
    Route::post('/servers/vultr', [VultrController::class, 'createServer'])->middleware(['api.ability:write']);

    Route::get('/digitalocean/regions', [DigitalOceanController::class, 'regions'])->middleware(['api.ability:read']);
    Route::get('/digitalocean/sizes', [DigitalOceanController::class, 'sizes'])->middleware(['api.ability:read']);
    Route::get('/digitalocean/images', [DigitalOceanController::class, 'images'])->middleware(['api.ability:read']);
    Route::get('/digitalocean/ssh-keys', [DigitalOceanController::class, 'sshKeys'])->middleware(['api.ability:read']);
    Route::post('/servers/digitalocean', [DigitalOceanController::class, 'createServer'])->middleware(['api.ability:write']);

    Route::get('/hostinger/data-centers', [HostingerController::class, 'dataCenters'])->middleware(['api.ability:read']);
    Route::get('/hostinger/catalog', [HostingerController::class, 'catalog'])->middleware(['api.ability:read']);
    Route::get('/hostinger/templates', [HostingerController::class, 'templates'])->middleware(['api.ability:read']);
    Route::get('/hostinger/ssh-keys', [HostingerController::class, 'sshKeys'])->middleware(['api.ability:read']);
    Route::get('/hostinger/post-install-scripts', [HostingerController::class, 'postInstallScripts'])->middleware(['api.ability:read']);
    Route::post('/servers/hostinger', [HostingerController::class, 'createServer'])->middleware(['api.ability:write']);

    Route::get('/resources', [ResourcesController::class, 'resources'])->middleware(['api.ability:read']);
    Route::get('/vulnerabilities', [VulnerabilitiesController::class, 'index'])->middleware(['api.ability:read']);

    Route::get('/environments/{uuid}/config/export', [ProjectConfigController::class, 'export'])->middleware(['api.ability:read']);
    Route::get('/applications/{uuid}/config/export', [ProjectConfigController::class, 'exportApplication'])->middleware(['api.ability:read']);
    Route::post('/environments/{uuid}/config/plan', [ProjectConfigController::class, 'plan'])->middleware(['api.ability:read']);
    Route::post('/environments/{uuid}/config/template/plan', [ProjectConfigController::class, 'templatePlan'])->middleware(['api.ability:write']);
    Route::post('/environments/{uuid}/config/template', [ProjectConfigController::class, 'templateCreate'])->middleware(['api.ability:write']);
    Route::post('/config/links', [ProjectConfigController::class, 'createLink'])->middleware(['api.ability:write']);
    Route::get('/config/links/{uuid}', [ProjectConfigController::class, 'showLink'])->middleware(['api.ability:read']);
    Route::patch('/config/links/{uuid}', [ProjectConfigController::class, 'updateLink'])->middleware(['api.ability:write']);
    Route::delete('/config/links/{uuid}', [ProjectConfigController::class, 'deleteLink'])->middleware(['api.ability:write', 'api.ability:delete']);
    Route::get('/config/links/{uuid}/revisions', [ProjectConfigController::class, 'revisions'])->middleware(['api.ability:read']);
    Route::post('/config/links/{uuid}/apply', [ProjectConfigController::class, 'apply'])->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::post('/config/links/{uuid}/suspend', [ProjectConfigController::class, 'suspend'])->middleware(['api.ability:write']);
    Route::post('/config/links/{uuid}/resume', [ProjectConfigController::class, 'resume'])->middleware(['api.ability:write']);
    Route::post('/config/revisions/{uuid}/approve', [ProjectConfigController::class, 'approve'])->middleware(['api.ability:write', 'api.ability:deploy', 'api.ability:delete']);
    Route::post('/config/revisions/{uuid}/release', [ProjectConfigController::class, 'release'])->middleware(['api.ability:write']);
    Route::post('/config/revisions/{uuid}/retry', [ProjectConfigController::class, 'retry'])->middleware(['api.ability:write', 'api.ability:deploy']);

    Route::get('/tags', [TagsController::class, 'tags'])->middleware(['api.ability:read']);
    Route::post('/tags', [TagsController::class, 'create'])->middleware(['api.ability:write']);
    Route::patch('/tags/{uuid}', [TagsController::class, 'update'])->middleware(['api.ability:write']);
    Route::delete('/tags/{uuid}', [TagsController::class, 'delete'])->middleware(['api.ability:delete']);

    Route::get('/applications', [ApplicationsController::class, 'applications'])->middleware(['api.ability:read']);
    Route::post('/applications/public', [ApplicationsController::class, 'create_public_application'])->middleware(['api.ability:write']);
    Route::post('/applications/private-github-app', [ApplicationsController::class, 'create_private_gh_app_application'])->middleware(['api.ability:write']);
    Route::post('/applications/private-gitea-app', [ApplicationsController::class, 'create_private_gitea_app_application'])->middleware(['api.ability:write']);
    Route::post('/applications/private-deploy-key', [ApplicationsController::class, 'create_private_deploy_key_application'])->middleware(['api.ability:write']);
    Route::post('/applications/dockerfile', [ApplicationsController::class, 'create_dockerfile_application'])->middleware(['api.ability:write']);
    Route::post('/applications/dockerimage', [ApplicationsController::class, 'create_dockerimage_application'])->middleware(['api.ability:write']);
    Route::post('/applications/archive/uploads', [StaticSiteArchivesController::class, 'upload'])->middleware(['api.ability:write']);
    Route::post('/applications/archive/uploads/s3', [StaticSiteArchivesController::class, 'prepareS3Upload'])->middleware(['api.ability:write']);
    Route::post('/applications/archive', [StaticSiteArchivesController::class, 'create'])->middleware(['api.ability:write']);
    Route::post('/applications/{uuid}/archive', [StaticSiteArchivesController::class, 'deploy'])->middleware(['api.ability:write']);

    Route::get('/applications/{uuid}', [ApplicationsController::class, 'application_by_uuid'])->middleware(['api.ability:read']);
    Route::get('/applications/{uuid}/vulnerabilities', [VulnerabilitiesController::class, 'application'])->middleware(['api.ability:read']);
    Route::patch('/applications/{uuid}', [ApplicationsController::class, 'update_by_uuid'])->middleware(['api.ability:write']);
    Route::delete('/applications/{uuid}', [ApplicationsController::class, 'delete_by_uuid'])->middleware(['api.ability:delete']);

    Route::whereIn('resource_type', ['applications', 'services', 'databases'])->group(function () {
        Route::get('/{resource_type}/{uuid}/secret-manager', [SecretManagerController::class, 'show'])->middleware(['api.ability:read']);
        Route::patch('/{resource_type}/{uuid}/secret-manager', [SecretManagerController::class, 'update'])->middleware(['api.ability:write']);
        Route::delete('/{resource_type}/{uuid}/secret-manager', [SecretManagerController::class, 'destroy'])->middleware(['api.ability:delete']);
        Route::get('/{resource_type}/{uuid}/secret-manager/keys', [SecretManagerController::class, 'keys'])->middleware(['api.ability:write']);
        Route::post('/{resource_type}/{uuid}/secret-manager/references', [SecretManagerController::class, 'addReference'])->middleware(['api.ability:write']);
        Route::post('/{resource_type}/{uuid}/secret-manager/import', [SecretManagerController::class, 'import'])->middleware(['api.ability:write']);
    });

    Route::get('/applications/{uuid}/dns', [DnsController::class, 'applicationStatus'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/dns', [DnsController::class, 'createApplicationRecord'])->middleware(['api.ability:write']);
    Route::post('/applications/{uuid}/dns/replace', [DnsController::class, 'replaceApplicationRecord'])->middleware(['api.ability:write']);
    Route::delete('/applications/{uuid}/dns/{hostname}', [DnsController::class, 'releaseApplicationRecord'])->middleware(['api.ability:delete']);

    Route::get('/applications/{uuid}/envs', [ApplicationsController::class, 'envs'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/envs', [ApplicationsController::class, 'create_env'])->middleware(['api.ability:write']);
    Route::patch('/applications/{uuid}/envs/bulk', [ApplicationsController::class, 'create_bulk_envs'])->middleware(['api.ability:write']);
    Route::patch('/applications/{uuid}/envs', [ApplicationsController::class, 'update_env_by_uuid'])->middleware(['api.ability:write']);
    Route::delete('/applications/{uuid}/envs/{env_uuid}', [ApplicationsController::class, 'delete_env_by_uuid'])->middleware(['api.ability:delete']);
    Route::post('/applications/{uuid}/exec', [ApplicationsController::class, 'execute_command'])->middleware(['api.ability:terminal', 'terminal.team.enabled', 'throttle:terminal-api-exec']);
    Route::get('/applications/{uuid}/logs', [ApplicationsController::class, 'logs_by_uuid'])->middleware(['api.ability:read:sensitive']);
    Route::get('/applications/{uuid}/metrics', [ResourceMetricsController::class, 'application'])->middleware(['api.ability:read']);
    Route::get('/applications/{uuid}/traffic', [ResourceTrafficController::class, 'application'])->middleware(['api.ability:read']);
    Route::get('/applications/{uuid}/previews/{pull_request_id}/logs', [ApplicationsController::class, 'logs_by_uuid'])->middleware(['api.ability:read:sensitive']);
    Route::get('/applications/{uuid}/storages', [ApplicationsController::class, 'storages'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/storages', [ApplicationsController::class, 'create_storage'])->middleware(['api.ability:write']);
    Route::patch('/applications/{uuid}/storages', [ApplicationsController::class, 'update_storage'])->middleware(['api.ability:write']);
    Route::delete('/applications/{uuid}/storages/{storage_uuid}', [ApplicationsController::class, 'delete_storage'])->middleware(['api.ability:delete']);
    Route::get('/applications/{uuid}/storages/{storage_uuid}/backups', [VolumeBackupsController::class, 'show'])
        ->defaults('resource_type', 'application')
        ->middleware(['api.ability:read']);
    Route::put('/applications/{uuid}/storages/{storage_uuid}/backups', [VolumeBackupsController::class, 'upsert'])
        ->defaults('resource_type', 'application')
        ->middleware(['api.ability:write']);
    Route::get('/applications/{uuid}/storages/{storage_uuid}/backups/executions', [VolumeBackupsController::class, 'executions'])
        ->defaults('resource_type', 'application')
        ->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/storages/{storage_uuid}/backups/run', [VolumeBackupsController::class, 'run'])
        ->defaults('resource_type', 'application')
        ->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::delete('/applications/{uuid}/storages/{storage_uuid}/backups', [VolumeBackupsController::class, 'destroy'])
        ->defaults('resource_type', 'application')
        ->middleware(['api.ability:delete']);

    Route::get('/applications/{uuid}/tags', [ApplicationsController::class, 'tags'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/tags', [ApplicationsController::class, 'create_tag'])->middleware(['api.ability:write']);
    Route::delete('/applications/{uuid}/tags/{tag_uuid}', [ApplicationsController::class, 'delete_tag'])->middleware(['api.ability:delete']);

    Route::post('/applications/{uuid}/move', [ApplicationsController::class, 'move_by_uuid'])->middleware(['api.ability:write']);
    Route::post('/applications/{uuid}/migrate', [ApplicationsController::class, 'migrate_by_uuid'])->middleware(['api.ability:write']);
    Route::post('/applications/{uuid}/clone', [ApplicationsController::class, 'clone_by_uuid'])->middleware(['api.ability:write']);
    Route::get('/applications/{uuid}/rollback-images', [ApplicationsController::class, 'rollback_images'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/rollback', [ApplicationsController::class, 'rollback_by_uuid'])->middleware(['api.ability:deploy']);
    Route::get('/applications/{uuid}/destinations', [ApplicationsController::class, 'destinations'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/destinations', [ApplicationsController::class, 'add_destination'])->middleware(['api.ability:write']);
    Route::delete('/applications/{uuid}/destinations/{destination_uuid}', [ApplicationsController::class, 'remove_destination'])->middleware(['api.ability:delete']);
    Route::post('/applications/{uuid}/destinations/{destination_uuid}/deploy', [ApplicationsController::class, 'deploy_destination'])->middleware(['api.ability:deploy']);
    Route::get('/applications/{uuid}/start', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::get('/applications/{uuid}/restart', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::get('/applications/{uuid}/stop', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::post('/applications/{uuid}/start', [ApplicationsController::class, 'action_deploy'])->middleware(['api.ability:deploy']);
    Route::post('/applications/{uuid}/restart', [ApplicationsController::class, 'action_restart'])->middleware(['api.ability:deploy']);
    Route::post('/applications/{uuid}/stop', [ApplicationsController::class, 'action_stop'])->middleware(['api.ability:deploy']);

    Route::get('/applications/{uuid}/previews', [ApplicationPreviewsController::class, 'index'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/previews', [ApplicationPreviewsController::class, 'store'])->middleware(['api.ability:deploy']);
    Route::get('/applications/{uuid}/previews/{pull_request_id}', [ApplicationPreviewsController::class, 'show'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/previews/{pull_request_id}/approve', [ApplicationPreviewsController::class, 'approve'])->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::patch('/applications/{uuid}/previews/{pull_request_id}', [ApplicationsController::class, 'update_preview_by_pull_request_id'])->middleware(['api.ability:write']);
    Route::delete('/applications/{uuid}/previews/{pull_request_id}', [ApplicationsController::class, 'delete_preview_by_pull_request_id'])->middleware(['api.ability:delete']);

    Route::get('/github-apps', [GithubController::class, 'list_github_apps'])->middleware(['api.ability:read']);
    Route::post('/github-apps', [GithubController::class, 'create_github_app'])->middleware(['api.ability:write']);
    Route::patch('/github-apps/{github_app_id}', [GithubController::class, 'update_github_app'])->middleware(['api.ability:write']);
    Route::delete('/github-apps/{github_app_id}', [GithubController::class, 'delete_github_app'])->middleware(['api.ability:delete']);
    Route::get('/github-apps/{github_app_id}/repositories', [GithubController::class, 'load_repositories'])->middleware(['api.ability:read']);
    Route::get('/github-apps/{github_app_id}/repositories/{owner}/{repo}/branches', [GithubController::class, 'load_branches'])->middleware(['api.ability:read']);

    Route::get('/gitlab-apps', [GitlabController::class, 'list_gitlab_apps'])->middleware(['api.ability:read']);
    Route::post('/gitlab-apps', [GitlabController::class, 'create_gitlab_app'])->middleware(['api.ability:write']);
    Route::patch('/gitlab-apps/{gitlab_app_id}', [GitlabController::class, 'update_gitlab_app'])->middleware(['api.ability:write']);
    Route::delete('/gitlab-apps/{gitlab_app_id}', [GitlabController::class, 'delete_gitlab_app'])->middleware(['api.ability:delete']);

    Route::get('/gitea-apps', [GiteaController::class, 'list_gitea_apps'])->middleware(['api.ability:read']);

    Route::get('/databases', [DatabasesController::class, 'databases'])->middleware(['api.ability:read']);
    Route::post('/databases/postgresql', [DatabasesController::class, 'create_database_postgresql'])->middleware(['api.ability:write']);
    Route::post('/databases/mysql', [DatabasesController::class, 'create_database_mysql'])->middleware(['api.ability:write']);
    Route::post('/databases/mariadb', [DatabasesController::class, 'create_database_mariadb'])->middleware(['api.ability:write']);
    Route::post('/databases/mongodb', [DatabasesController::class, 'create_database_mongodb'])->middleware(['api.ability:write']);
    Route::post('/databases/redis', [DatabasesController::class, 'create_database_redis'])->middleware(['api.ability:write']);
    Route::post('/databases/clickhouse', [DatabasesController::class, 'create_database_clickhouse'])->middleware(['api.ability:write']);
    Route::post('/databases/influxdb', [DatabasesController::class, 'create_database_influxdb'])->middleware(['api.ability:write']);
    Route::post('/databases/dragonfly', [DatabasesController::class, 'create_database_dragonfly'])->middleware(['api.ability:write']);
    Route::post('/databases/keydb', [DatabasesController::class, 'create_database_keydb'])->middleware(['api.ability:write']);
    Route::post('/databases/sqlite', [DatabasesController::class, 'create_database_sqlite'])->middleware(['api.ability:write']);

    Route::get('/databases/{uuid}', [DatabasesController::class, 'database_by_uuid'])->middleware(['api.ability:read']);
    Route::get('/databases/{uuid}/vulnerabilities', [VulnerabilitiesController::class, 'database'])->middleware(['api.ability:read']);
    Route::post('/databases/{uuid}/imports/uploads', [DatabasesController::class, 'upload_import'])->middleware(['api.ability:write'])->name('api.databases.imports.upload');
    Route::post('/databases/{uuid}/imports', [DatabasesController::class, 'create_import'])->middleware(['api.ability:write'])->name('api.databases.imports.store');
    Route::get('/databases/{uuid}/imports/{activity_id}', [DatabasesController::class, 'show_import'])->middleware(['api.ability:read'])->whereNumber('activity_id')->name('api.databases.imports.show');
    Route::get('/databases/{uuid}/backups', [DatabasesController::class, 'database_backup_details_uuid'])->middleware(['api.ability:read']);
    Route::get('/databases/{uuid}/metrics', [ResourceMetricsController::class, 'database'])->middleware(['api.ability:read']);
    Route::get('/databases/{uuid}/backups/{scheduled_backup_uuid}/executions', [DatabasesController::class, 'list_backup_executions'])->middleware(['api.ability:read']);
    Route::patch('/databases/{uuid}', [DatabasesController::class, 'update_by_uuid'])->middleware(['api.ability:write']);
    Route::post('/databases/{uuid}/backups', [DatabasesController::class, 'create_backup'])->middleware(['api.ability:write']);
    Route::patch('/databases/{uuid}/backups/{scheduled_backup_uuid}', [DatabasesController::class, 'update_backup'])->middleware(['api.ability:write']);
    Route::delete('/databases/{uuid}', [DatabasesController::class, 'delete_by_uuid'])->middleware(['api.ability:delete']);
    Route::get('/databases/{uuid}/logs', [DatabasesController::class, 'logs_by_uuid'])->middleware(['api.ability:read:sensitive']);
    Route::delete('/databases/{uuid}/backups/{scheduled_backup_uuid}', [DatabasesController::class, 'delete_backup_by_uuid'])->middleware(['api.ability:delete']);
    Route::delete('/databases/{uuid}/backups/{scheduled_backup_uuid}/executions/{execution_uuid}', [DatabasesController::class, 'delete_execution_by_uuid'])->middleware(['api.ability:delete']);

    Route::get('/databases/{uuid}/storages', [DatabasesController::class, 'storages'])->middleware(['api.ability:read']);
    Route::post('/databases/{uuid}/storages', [DatabasesController::class, 'create_storage'])->middleware(['api.ability:write']);
    Route::patch('/databases/{uuid}/storages', [DatabasesController::class, 'update_storage'])->middleware(['api.ability:write']);
    Route::delete('/databases/{uuid}/storages/{storage_uuid}', [DatabasesController::class, 'delete_storage'])->middleware(['api.ability:delete']);
    Route::get('/databases/{uuid}/storages/{storage_uuid}/backups', [VolumeBackupsController::class, 'show'])
        ->defaults('resource_type', 'database')
        ->middleware(['api.ability:read']);
    Route::put('/databases/{uuid}/storages/{storage_uuid}/backups', [VolumeBackupsController::class, 'upsert'])
        ->defaults('resource_type', 'database')
        ->middleware(['api.ability:write']);
    Route::get('/databases/{uuid}/storages/{storage_uuid}/backups/executions', [VolumeBackupsController::class, 'executions'])
        ->defaults('resource_type', 'database')
        ->middleware(['api.ability:read']);
    Route::post('/databases/{uuid}/storages/{storage_uuid}/backups/run', [VolumeBackupsController::class, 'run'])
        ->defaults('resource_type', 'database')
        ->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::delete('/databases/{uuid}/storages/{storage_uuid}/backups', [VolumeBackupsController::class, 'destroy'])
        ->defaults('resource_type', 'database')
        ->middleware(['api.ability:delete']);

    Route::get('/databases/{uuid}/envs', [DatabasesController::class, 'envs'])->middleware(['api.ability:read']);
    Route::post('/databases/{uuid}/envs', [DatabasesController::class, 'create_env'])->middleware(['api.ability:write']);
    Route::patch('/databases/{uuid}/envs/bulk', [DatabasesController::class, 'create_bulk_envs'])->middleware(['api.ability:write']);
    Route::patch('/databases/{uuid}/envs', [DatabasesController::class, 'update_env_by_uuid'])->middleware(['api.ability:write']);
    Route::delete('/databases/{uuid}/envs/{env_uuid}', [DatabasesController::class, 'delete_env_by_uuid'])->middleware(['api.ability:delete']);

    Route::get('/databases/{uuid}/tags', [DatabasesController::class, 'tags'])->middleware(['api.ability:read']);
    Route::post('/databases/{uuid}/tags', [DatabasesController::class, 'create_tag'])->middleware(['api.ability:write']);
    Route::delete('/databases/{uuid}/tags/{tag_uuid}', [DatabasesController::class, 'delete_tag'])->middleware(['api.ability:delete']);

    Route::post('/databases/{uuid}/move', [DatabasesController::class, 'move_by_uuid'])->middleware(['api.ability:write']);
    Route::post('/databases/{uuid}/migrate', [DatabasesController::class, 'migrate_by_uuid'])->middleware(['api.ability:write']);
    Route::post('/databases/{uuid}/clone', [DatabasesController::class, 'clone_by_uuid'])->middleware(['api.ability:write']);
    Route::get('/databases/{uuid}/start', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::get('/databases/{uuid}/restart', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::get('/databases/{uuid}/stop', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::post('/databases/{uuid}/start', [DatabasesController::class, 'action_deploy'])->middleware(['api.ability:deploy']);
    Route::post('/databases/{uuid}/restart', [DatabasesController::class, 'action_restart'])->middleware(['api.ability:deploy']);
    Route::post('/databases/{uuid}/stop', [DatabasesController::class, 'action_stop'])->middleware(['api.ability:deploy']);

    Route::get('/services', [ServicesController::class, 'services'])->middleware(['api.ability:read']);
    Route::post('/services', [ServicesController::class, 'create_service'])->middleware(['api.ability:write']);

    Route::get('/services/{uuid}', [ServicesController::class, 'service_by_uuid'])->middleware(['api.ability:read']);
    Route::get('/services/{uuid}/traffic', [ResourceTrafficController::class, 'service'])->middleware(['api.ability:read']);
    Route::get('/services/{uuid}/vulnerabilities', [VulnerabilitiesController::class, 'service'])->middleware(['api.ability:read']);
    Route::patch('/services/{uuid}', [ServicesController::class, 'update_by_uuid'])->middleware(['api.ability:write']);
    Route::delete('/services/{uuid}', [ServicesController::class, 'delete_by_uuid'])->middleware(['api.ability:delete']);

    Route::get('/services/{uuid}/storages', [ServicesController::class, 'storages'])->middleware(['api.ability:read']);
    Route::post('/services/{uuid}/storages', [ServicesController::class, 'create_storage'])->middleware(['api.ability:write']);
    Route::patch('/services/{uuid}/storages', [ServicesController::class, 'update_storage'])->middleware(['api.ability:write']);
    Route::delete('/services/{uuid}/storages/{storage_uuid}', [ServicesController::class, 'delete_storage'])->middleware(['api.ability:delete']);
    Route::get('/services/{uuid}/storages/{storage_uuid}/backups', [VolumeBackupsController::class, 'show'])
        ->defaults('resource_type', 'service')
        ->middleware(['api.ability:read']);
    Route::put('/services/{uuid}/storages/{storage_uuid}/backups', [VolumeBackupsController::class, 'upsert'])
        ->defaults('resource_type', 'service')
        ->middleware(['api.ability:write']);
    Route::get('/services/{uuid}/storages/{storage_uuid}/backups/executions', [VolumeBackupsController::class, 'executions'])
        ->defaults('resource_type', 'service')
        ->middleware(['api.ability:read']);
    Route::post('/services/{uuid}/storages/{storage_uuid}/backups/run', [VolumeBackupsController::class, 'run'])
        ->defaults('resource_type', 'service')
        ->middleware(['api.ability:write', 'api.ability:deploy']);
    Route::delete('/services/{uuid}/storages/{storage_uuid}/backups', [VolumeBackupsController::class, 'destroy'])
        ->defaults('resource_type', 'service')
        ->middleware(['api.ability:delete']);

    Route::get('/services/{uuid}/dns', [DnsController::class, 'serviceStatus'])->middleware(['api.ability:read']);
    Route::post('/services/{uuid}/dns', [DnsController::class, 'createServiceRecord'])->middleware(['api.ability:write']);
    Route::post('/services/{uuid}/dns/replace', [DnsController::class, 'replaceServiceRecord'])->middleware(['api.ability:write']);
    Route::delete('/services/{uuid}/dns/{hostname}', [DnsController::class, 'releaseServiceRecord'])->middleware(['api.ability:delete']);

    Route::get('/services/{uuid}/envs', [ServicesController::class, 'envs'])->middleware(['api.ability:read']);
    Route::post('/services/{uuid}/envs', [ServicesController::class, 'create_env'])->middleware(['api.ability:write']);
    Route::patch('/services/{uuid}/envs/bulk', [ServicesController::class, 'create_bulk_envs'])->middleware(['api.ability:write']);
    Route::patch('/services/{uuid}/envs', [ServicesController::class, 'update_env_by_uuid'])->middleware(['api.ability:write']);
    Route::delete('/services/{uuid}/envs/{env_uuid}', [ServicesController::class, 'delete_env_by_uuid'])->middleware(['api.ability:delete']);
    Route::get('/services/{uuid}/logs', [ServicesController::class, 'logs_by_uuid'])->middleware(['api.ability:read:sensitive']);

    Route::get('/services/{uuid}/tags', [ServicesController::class, 'tags'])->middleware(['api.ability:read']);
    Route::post('/services/{uuid}/tags', [ServicesController::class, 'create_tag'])->middleware(['api.ability:write']);
    Route::delete('/services/{uuid}/tags/{tag_uuid}', [ServicesController::class, 'delete_tag'])->middleware(['api.ability:delete']);

    Route::post('/services/{uuid}/move', [ServicesController::class, 'move_by_uuid'])->middleware(['api.ability:write']);
    Route::post('/services/{uuid}/migrate', [ServicesController::class, 'migrate_by_uuid'])->middleware(['api.ability:write']);
    Route::post('/services/{uuid}/clone', [ServicesController::class, 'clone_by_uuid'])->middleware(['api.ability:write']);
    Route::get('/services/{uuid}/start', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::get('/services/{uuid}/restart', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::get('/services/{uuid}/stop', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::post('/services/{uuid}/start', [ServicesController::class, 'action_deploy'])->middleware(['api.ability:deploy']);
    Route::post('/services/{uuid}/restart', [ServicesController::class, 'action_restart'])->middleware(['api.ability:deploy']);
    Route::post('/services/{uuid}/stop', [ServicesController::class, 'action_stop'])->middleware(['api.ability:deploy']);
    Route::get('/services/{uuid}/activities/{activity_id}', [ServicesController::class, 'show_activity'])->middleware(['api.ability:read'])->whereNumber('activity_id');

    Route::get('/services/{uuid}/applications', [ServiceApplicationsController::class, 'index'])->middleware(['api.ability:read']);
    Route::get('/services/{uuid}/applications/{app_uuid}', [ServiceApplicationsController::class, 'show'])->middleware(['api.ability:read']);
    Route::patch('/services/{uuid}/applications/{app_uuid}', [ServiceApplicationsController::class, 'update'])->middleware(['api.ability:write']);
    Route::match(['get', 'post'], '/services/{uuid}/applications/{app_uuid}/logs', [ServiceApplicationsController::class, 'logs_by_uuid'])->middleware(['api.ability:read:sensitive']);
    Route::get('/services/{uuid}/applications/{app_uuid}/start', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::get('/services/{uuid}/applications/{app_uuid}/restart', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::get('/services/{uuid}/applications/{app_uuid}/stop', [OtherController::class, 'post_required'])->middleware(['api.ability:deploy']);
    Route::post('/services/{uuid}/applications/{app_uuid}/start', [ServiceApplicationsController::class, 'action_start'])->middleware(['api.ability:deploy']);
    Route::post('/services/{uuid}/applications/{app_uuid}/restart', [ServiceApplicationsController::class, 'action_restart'])->middleware(['api.ability:deploy']);
    Route::post('/services/{uuid}/applications/{app_uuid}/stop', [ServiceApplicationsController::class, 'action_stop'])->middleware(['api.ability:deploy']);

    Route::get('/services/{uuid}/databases', [ServiceDatabasesController::class, 'index'])->middleware(['api.ability:read']);
    Route::get('/services/{uuid}/databases/{database_uuid}', [ServiceDatabasesController::class, 'show'])->middleware(['api.ability:read']);
    Route::post('/services/{uuid}/databases/{database_uuid}/imports/uploads', [ServiceDatabasesController::class, 'upload_import'])->middleware(['api.ability:write'])->name('api.service-databases.imports.upload');
    Route::post('/services/{uuid}/databases/{database_uuid}/imports', [ServiceDatabasesController::class, 'create_import'])->middleware(['api.ability:write'])->name('api.service-databases.imports.store');
    Route::get('/services/{uuid}/databases/{database_uuid}/imports/{activity_id}', [ServiceDatabasesController::class, 'show_import'])->middleware(['api.ability:read'])->whereNumber('activity_id')->name('api.service-databases.imports.show');
    Route::patch('/services/{uuid}/databases/{database_uuid}', [ServiceDatabasesController::class, 'update'])->middleware(['api.ability:write']);
    Route::get('/services/{uuid}/databases/{database_uuid}/logs', [ServiceDatabasesController::class, 'logs'])->middleware(['api.ability:read:sensitive']);
    Route::post('/services/{uuid}/databases/{database_uuid}/start', [ServiceDatabasesController::class, 'start'])->middleware(['api.ability:deploy']);
    Route::post('/services/{uuid}/databases/{database_uuid}/restart', [ServiceDatabasesController::class, 'restart'])->middleware(['api.ability:deploy']);
    Route::post('/services/{uuid}/databases/{database_uuid}/stop', [ServiceDatabasesController::class, 'stop'])->middleware(['api.ability:deploy']);

    Route::get('/applications/{uuid}/scheduled-tasks', [ScheduledTasksController::class, 'scheduled_tasks_by_application_uuid'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/scheduled-tasks', [ScheduledTasksController::class, 'create_scheduled_task_by_application_uuid'])->middleware(['api.ability:write']);
    Route::patch('/applications/{uuid}/scheduled-tasks/{task_uuid}', [ScheduledTasksController::class, 'update_scheduled_task_by_application_uuid'])->middleware(['api.ability:write']);
    Route::delete('/applications/{uuid}/scheduled-tasks/{task_uuid}', [ScheduledTasksController::class, 'delete_scheduled_task_by_application_uuid'])->middleware(['api.ability:delete']);
    Route::get('/applications/{uuid}/scheduled-tasks/{task_uuid}/executions', [ScheduledTasksController::class, 'executions_by_application_uuid'])->middleware(['api.ability:read']);
    Route::post('/applications/{uuid}/scheduled-tasks/{task_uuid}/execute', [ScheduledTasksController::class, 'execute_scheduled_task_by_application_uuid'])->middleware(['api.ability:deploy']);

    Route::get('/services/{uuid}/scheduled-tasks', [ScheduledTasksController::class, 'scheduled_tasks_by_service_uuid'])->middleware(['api.ability:read']);
    Route::post('/services/{uuid}/scheduled-tasks', [ScheduledTasksController::class, 'create_scheduled_task_by_service_uuid'])->middleware(['api.ability:write']);
    Route::patch('/services/{uuid}/scheduled-tasks/{task_uuid}', [ScheduledTasksController::class, 'update_scheduled_task_by_service_uuid'])->middleware(['api.ability:write']);
    Route::delete('/services/{uuid}/scheduled-tasks/{task_uuid}', [ScheduledTasksController::class, 'delete_scheduled_task_by_service_uuid'])->middleware(['api.ability:delete']);
    Route::get('/services/{uuid}/scheduled-tasks/{task_uuid}/executions', [ScheduledTasksController::class, 'executions_by_service_uuid'])->middleware(['api.ability:read']);
    Route::post('/services/{uuid}/scheduled-tasks/{task_uuid}/execute', [ScheduledTasksController::class, 'execute_scheduled_task_by_service_uuid'])->middleware(['api.ability:deploy']);
});

Route::group([
    'prefix' => 'v1',
], function () {
    Route::post('/sentinel/push', [SentinelController::class, 'push']);
    Route::post('/sentinel/control/assignment', [SentinelController::class, 'assignment']);
    Route::post('/internal/sentinel/control/events', FluxConnectionEventController::class);
});

Route::any('/{any}', function () {
    return response()->json(['message' => 'Not found.', 'docs' => 'https://coolify.io/docs'], 404);
})->where('any', '.*');
