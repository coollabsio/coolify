<?php

use App\Actions\Sentinel\RunFluxTrustStep;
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
use App\Http\Controllers\Web\Account\ForcePasswordResetController;
use App\Http\Controllers\Web\Account\SelectTeamController;
use App\Http\Controllers\Web\Account\TwoFactorRequiredController;
use App\Http\Controllers\Web\Admin\AdminController as WebAdminController;
use App\Http\Controllers\Web\AppearanceController;
use App\Http\Controllers\Web\Boarding\OnboardingController;
use App\Http\Controllers\Web\Canvas\CanvasController as WebCanvasController;
use App\Http\Controllers\Web\Cluster\ClusterActionController;
use App\Http\Controllers\Web\Cluster\ClusterPageController;
use App\Http\Controllers\Web\Cluster\NodeOnboardingController;
use App\Http\Controllers\Web\Cluster\NodePageController;
use App\Http\Controllers\Web\Dashboard\DashboardController;
use App\Http\Controllers\Web\Database\DatabaseBackupsController;
use App\Http\Controllers\Web\Database\DatabaseImportController;
use App\Http\Controllers\Web\Database\ServiceDatabaseBackupsController;
use App\Http\Controllers\Web\Deployments\DeploymentsController as WebDeploymentsController;
use App\Http\Controllers\Web\Destination\DestinationShowController;
use App\Http\Controllers\Web\DestinationController;
use App\Http\Controllers\Web\FeedbackController;
use App\Http\Controllers\Web\Fleet\AnalyticsController as FleetAnalyticsController;
use App\Http\Controllers\Web\Fleet\BackupsController as FleetBackupsController;
use App\Http\Controllers\Web\Fleet\MetricsController as FleetMetricsController;
use App\Http\Controllers\Web\Fleet\SecurityController as FleetSecurityController;
use App\Http\Controllers\Web\Fleet\UsageController as FleetUsageController;
use App\Http\Controllers\Web\ImageScan\FleetVulnerabilitiesController;
use App\Http\Controllers\Web\ImageScan\ImageScanningSettingsController;
use App\Http\Controllers\Web\ImageScan\ResourceVulnerabilitiesController;
use App\Http\Controllers\Web\ImageScan\ScanSettingsController;
use App\Http\Controllers\Web\Notifications\ChannelController as NotificationChannelController;
use App\Http\Controllers\Web\Notifications\EmailController as NotificationEmailController;
use App\Http\Controllers\Web\Profile\ProfileController as WebProfileController;
use App\Http\Controllers\Web\Project\ClusterResourceCreateController;
use App\Http\Controllers\Web\Project\EnvironmentCloneController;
use App\Http\Controllers\Web\Project\EnvironmentConfigurationController;
use App\Http\Controllers\Web\Project\EnvironmentEditController;
use App\Http\Controllers\Web\Project\EnvironmentResourcesController;
use App\Http\Controllers\Web\Project\ProjectEditController;
use App\Http\Controllers\Web\Project\ResourceCreateController;
use App\Http\Controllers\Web\ProjectController as WebProjectController;
use App\Http\Controllers\Web\ProjectShowController;
use App\Http\Controllers\Web\Resource\DeploymentController as ResourceDeploymentController;
use App\Http\Controllers\Web\Resource\FileBrowserController as ResourceFileBrowserController;
use App\Http\Controllers\Web\Resource\ResourceConfigurationController;
use App\Http\Controllers\Web\Resource\ResourceLayoutController;
use App\Http\Controllers\Web\Resource\ResourceLogsController;
use App\Http\Controllers\Web\Resource\ResourceSections;
use App\Http\Controllers\Web\Resource\Sections\AnalyticsSection;
use App\Http\Controllers\Web\Resource\Sections\ClusterLogsSection;
use App\Http\Controllers\Web\Resource\Sections\ClusterMetricsSection;
use App\Http\Controllers\Web\Resource\Sections\DomainsSection;
use App\Http\Controllers\Web\Resource\Sections\MetricsSection;
use App\Http\Controllers\Web\Resource\Sections\MoveToClusterController;
use App\Http\Controllers\Web\Resource\ServiceStackResourceController;
use App\Http\Controllers\Web\Resource\VolumeBackups\VolumeBackupController;
use App\Http\Controllers\Web\SearchController;
use App\Http\Controllers\Web\Security\ApiTokenController as SecurityApiTokenController;
use App\Http\Controllers\Web\Security\CloudInitScriptController as SecurityCloudInitScriptController;
use App\Http\Controllers\Web\Security\CloudTokenController as SecurityCloudTokenController;
use App\Http\Controllers\Web\Security\IntegrationTokenController as SecurityIntegrationTokenController;
use App\Http\Controllers\Web\Security\PrivateKeyController as SecurityPrivateKeyController;
use App\Http\Controllers\Web\Security\RegistryCredentialController as SecurityRegistryCredentialController;
use App\Http\Controllers\Web\Server\DockerRegistriesController;
use App\Http\Controllers\Web\Server\ServerAdvancedController;
use App\Http\Controllers\Web\Server\ServerAnalyticsController;
use App\Http\Controllers\Web\Server\ServerCaCertificateController;
use App\Http\Controllers\Web\Server\ServerCloudflareTunnelController;
use App\Http\Controllers\Web\Server\ServerCloudProviderTokenController;
use App\Http\Controllers\Web\Server\ServerCreateController;
use App\Http\Controllers\Web\Server\ServerDangerController;
use App\Http\Controllers\Web\Server\ServerDestinationsController;
use App\Http\Controllers\Web\Server\ServerDockerCleanupController;
use App\Http\Controllers\Web\Server\ServerDockerImagesController;
use App\Http\Controllers\Web\Server\ServerGithubRunnersController;
use App\Http\Controllers\Web\Server\ServerImageScanningController;
use App\Http\Controllers\Web\Server\ServerLayoutController;
use App\Http\Controllers\Web\Server\ServerLogDrainsController;
use App\Http\Controllers\Web\Server\ServerMetricsController;
use App\Http\Controllers\Web\Server\ServerPrivateKeyController;
use App\Http\Controllers\Web\Server\ServerProxyCertificatesController;
use App\Http\Controllers\Web\Server\ServerProxyController;
use App\Http\Controllers\Web\Server\ServerProxyDynamicController;
use App\Http\Controllers\Web\Server\ServerProxyLogsController;
use App\Http\Controllers\Web\Server\ServerResourcesController;
use App\Http\Controllers\Web\Server\ServerSecurityController;
use App\Http\Controllers\Web\Server\ServerSecurityPatchesController;
use App\Http\Controllers\Web\Server\ServerSentinelController;
use App\Http\Controllers\Web\Server\ServerShowController;
use App\Http\Controllers\Web\Server\ServerSwarmController;
use App\Http\Controllers\Web\Server\ServerTransferController;
use App\Http\Controllers\Web\Server\ServerTransferFinishController;
use App\Http\Controllers\Web\ServerController;
use App\Http\Controllers\Web\Settings\AdvancedController as SettingsAdvancedController;
use App\Http\Controllers\Web\Settings\BackupController as SettingsBackupController;
use App\Http\Controllers\Web\Settings\EmailController as SettingsEmailController;
use App\Http\Controllers\Web\Settings\FluxTrustController as SettingsFluxTrustController;
use App\Http\Controllers\Web\Settings\GeneralController as SettingsGeneralController;
use App\Http\Controllers\Web\Settings\OauthController as SettingsOauthController;
use App\Http\Controllers\Web\Settings\UpdatesController as SettingsUpdatesController;
use App\Http\Controllers\Web\SharedVariables\SharedVariablesController;
use App\Http\Controllers\Web\ShellController;
use App\Http\Controllers\Web\Source\GithubAppController;
use App\Http\Controllers\Web\Source\GitOAuthSourceController;
use App\Http\Controllers\Web\Source\SourceController;
use App\Http\Controllers\Web\Storage\StorageShowController;
use App\Http\Controllers\Web\StorageController;
use App\Http\Controllers\Web\Subscription\SubscriptionController as WebSubscriptionController;
use App\Http\Controllers\Web\Tags\TagController as WebTagController;
use App\Http\Controllers\Web\Team\TeamAdminViewController as WebTeamAdminViewController;
use App\Http\Controllers\Web\Team\TeamAuditLogController as WebTeamAuditLogController;
use App\Http\Controllers\Web\Team\TeamController as WebTeamController;
use App\Http\Controllers\Web\Team\TeamDangerZoneController as WebTeamDangerZoneController;
use App\Http\Controllers\Web\Team\TeamMemberController as WebTeamMemberController;
use App\Http\Controllers\Web\Terminal\ContainerTerminalController;
use App\Http\Controllers\Web\Terminal\TerminalController as WebTerminalController;
use App\Http\Controllers\Web\UpgradeController;
use App\Http\Controllers\Web\WhatsNewController;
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
use App\Livewire\Source\Index as SourceIndex;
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
use App\Services\ImageScan\ScanSettingsScope;
use App\Services\TerminalSessionService;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;
use Symfony\Component\HttpFoundation\File\Exception\FileNotFoundException;

Route::post('/forgot-password', [Controller::class, 'forgot_password'])->name('password.forgot')->middleware('throttle:forgot-password');
Route::get('/realtime', [Controller::class, 'realtime_test'])->middleware('auth');
Route::get('/verify', [Controller::class, 'verify'])->middleware('auth')->name('verify.email');
Route::post('/verify', [Controller::class, 'resendVerificationEmail'])->middleware(['auth', 'throttle:10,1'])->name('verify.resend');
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
    // The team switcher of the Svelte page shell (resources/js/inertia/layouts/AppLayout.svelte).
    Route::post('/shell/team', [ShellController::class, 'switchTeam'])->name('shell.team.switch');
    Route::post('/shell/list-view/{page}', [ShellController::class, 'saveListView'])->name('shell.list-view');
    // What's new and Feedback of the account menu of the Svelte page shell (App\Livewire\SettingsDropdown, App\Livewire\Help).
    Route::get('/shell/whats-new', [WhatsNewController::class, 'index'])->name('shell.whats-new.index');
    Route::post('/shell/whats-new/read', [WhatsNewController::class, 'markAsRead'])->name('shell.whats-new.read');
    Route::post('/shell/whats-new/read-all', [WhatsNewController::class, 'markAllAsRead'])->name('shell.whats-new.read-all');
    Route::post('/shell/whats-new/fetch', [WhatsNewController::class, 'fetch'])->name('shell.whats-new.fetch');
    Route::post('/shell/whats-new/announcement/dismiss', [WhatsNewController::class, 'dismissAnnouncement'])->name('shell.whats-new.announcement.dismiss');
    Route::post('/shell/feedback', [FeedbackController::class, 'store'])->name('shell.feedback');
    // The upgrade button of the Svelte page shell (instance admins only, like App\Livewire\Upgrade).
    Route::get('/shell/upgrade/status', [UpgradeController::class, 'status'])->name('shell.upgrade.status');
    Route::post('/shell/upgrade/start', [UpgradeController::class, 'start'])->name('shell.upgrade.start');
    Route::get('/shell/deployments', [ShellController::class, 'deployments'])->name('shell.deployments');
    // The global search of the Svelte page shell (components/shell/GlobalSearch/). Loaded when the palette opens.
    Route::get('/shell/search', [SearchController::class, 'index'])->name('shell.search.index');
    Route::get('/shell/search/servers', [SearchController::class, 'servers'])->name('shell.search.servers');
    Route::get('/shell/search/destinations', [SearchController::class, 'destinations'])->name('shell.search.destinations');
    Route::get('/shell/search/projects', [SearchController::class, 'projects'])->name('shell.search.projects');
    Route::get('/shell/search/environments', [SearchController::class, 'environments'])->name('shell.search.environments');
    Route::post('/shell/search/choose', [SearchController::class, 'choose'])->name('shell.search.choose');
    Route::post('/shell/search/project', [SearchController::class, 'storeProject'])->name('shell.search.project');
    Route::post('/shell/search/team', [SearchController::class, 'storeTeam'])->name('shell.search.team');
    Route::get('/shell/search/create-form/{type}', [SearchController::class, 'createForm'])->whereIn('type', ['source', 'storage', 'private-key'])->name('shell.search.create-form');
    Route::middleware(['throttle:force-password-reset'])->group(function () {
        Route::ui('/force-password-reset', ForcePasswordReset::class, [ForcePasswordResetController::class, 'show'])->name('auth.force-password-reset');
        Route::post('/force-password-reset', [ForcePasswordResetController::class, 'store'])->name('auth.force-password-reset.store');
    });
    Route::ui('/two-factor-required', TwoFactorRequired::class, [TwoFactorRequiredController::class, 'show'])->name('two-factor.required');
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

    Route::ui('/', Dashboard::class, [DashboardController::class, 'show'])->name('dashboard');
    // The Svelte dashboard (Web\Dashboard\DashboardController): starred cards and traffic analytics.
    Route::delete('/dashboard/stars/{star}', [DashboardController::class, 'unstar'])->whereNumber('star')->name('dashboard.stars.destroy');
    Route::post('/dashboard/stars/order', [DashboardController::class, 'reorderStars'])->name('dashboard.stars.reorder');
    // JSON of the Svelte image-scan sections of a resource (Web\ImageScan\ResourceVulnerabilitiesController authorizes each).
    Route::controller(ResourceVulnerabilitiesController::class)
        ->prefix('/image-scan/{resource_type}/{resource_uuid}')->whereIn('resource_type', ['application', 'service', 'database'])
        ->name('image-scan.vulnerabilities.')->group(function () {
            Route::get('/vulnerabilities', 'show')->name('show');
            Route::get('/vulnerabilities/export', 'export')->name('export');
            Route::post('/vulnerabilities/scan', 'scan')->name('scan');
            Route::post('/vulnerabilities/ignore', 'ignore')->name('ignore');
            Route::post('/vulnerabilities/update-image', 'updateImage')->name('updateImage');
            Route::post('/vulnerabilities/update-images', 'updateImages')->name('updateImages');
            Route::post('/vulnerabilities/rebuild', 'rebuild')->name('rebuild');
            Route::post('/vulnerabilities/remove-override', 'removeOverride')->name('removeOverride');
            Route::get('/packages', 'packages')->name('packages');
        });
    // JSON of the Svelte scan settings of a level (Web\ImageScan\ScanSettingsController; ScanSettingsScope authorizes each).
    Route::controller(ScanSettingsController::class)
        ->prefix('/image-scan/settings/{scope_type}')->whereIn('scope_type', ScanSettingsScope::SCOPES)
        ->name('image-scan.settings.')->group(function () {
            Route::get('/', 'show')->name('show');
            Route::post('/', 'update')->name('update');
            Route::post('/remove-ignore', 'removeIgnore')->name('remove-ignore');
        });
    // Members limited to some projects see the resources they have access to.
    // The tabs of the dashboard (App\Services\Dashboard\CheckProviders).
    Route::ui('/dashboard/vulnerabilities', FleetVulnerabilities::class, [FleetVulnerabilitiesController::class, 'show'])->name('vulnerabilities');
    Route::ui('/dashboard/backups', FleetBackups::class, [FleetBackupsController::class, 'show'])->name('backups');
    Route::get('/dashboard/backups/data', [FleetBackupsController::class, 'data'])->name('backups.data');
    // The tabs were top-level pages before. Route::redirect() drops the query string, which holds the filters.
    foreach (['security', 'vulnerabilities', 'backups'] as $dashboardTab) {
        Route::get("/{$dashboardTab}", fn (Request $request) => redirect()->to(
            '/dashboard/'.$dashboardTab.($request->getQueryString() ? '?'.$request->getQueryString() : ''),
            301,
        ));
    }
    Route::get('/vulnerabilities/data', [FleetVulnerabilitiesController::class, 'data'])->name('vulnerabilities.data');
    Route::get('/vulnerabilities/export', [FleetVulnerabilitiesController::class, 'export'])->name('vulnerabilities.export');
    Route::middleware('access.team-wide')->group(function () {
        Route::ui('/dashboard/canvas', DashboardCanvas::class, [WebCanvasController::class, 'dashboard'])->name('dashboard.canvas');
        Route::get('/dashboard/traffic', [DashboardController::class, 'traffic'])->name('dashboard.traffic');
        Route::ui('/analytics', Analytics::class, [FleetAnalyticsController::class, 'show'])->name('analytics');
        Route::get('/analytics/data', [FleetAnalyticsController::class, 'data'])->name('analytics.data');
        Route::ui('/deployments', DeploymentsIndex::class, [WebDeploymentsController::class, 'index'])->name('deployments.index');
        Route::ui('/metrics', FleetMetrics::class, [FleetMetricsController::class, 'show'])->name('metrics');
        Route::get('/metrics/data', [FleetMetricsController::class, 'data'])->name('metrics.data');
        Route::post('/metrics/enable', [FleetMetricsController::class, 'enable'])->name('metrics.enable');
        Route::ui('/dashboard/usage', FleetUsage::class, [FleetUsageController::class, 'show'])->name('usage');
        Route::get('/dashboard/usage/live', [FleetUsageController::class, 'live'])->name('usage.live');
        // Admins and owners only; the page checks the role.
        Route::ui('/dashboard/security', FleetSecurity::class, [FleetSecurityController::class, 'show'])->name('security');
        Route::get('/dashboard/security/data', [FleetSecurityController::class, 'data'])->name('security.data');
        Route::ui('/canvas', DeployCanvas::class, [WebCanvasController::class, 'deploy'])->name('deploy-canvas');
        Route::ui('/canvas/tags', TagsCanvas::class, [WebCanvasController::class, 'tags'])->name('tags.canvas');
        Route::post('/canvas/tags', [WebCanvasController::class, 'storeTag'])->name('tags.canvas.store');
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
    Route::ui('/admin', AdminIndex::class, [WebAdminController::class, 'index'])->name('admin.index');
    Route::post('/admin/search', [WebAdminController::class, 'search'])->name('admin.search');
    Route::post('/admin/switch-user', [WebAdminController::class, 'switchUser'])->name('admin.switch-user');
    Route::post('/admin/back', [WebAdminController::class, 'back'])->name('admin.back');
    Route::ui('/onboarding', BoardingIndex::class, [OnboardingController::class, 'show'])->name('onboarding');
    // The Svelte onboarding (Web\Boarding\OnboardingController). Paths under onboarding/ stay open while the team is in onboarding.
    Route::post('/onboarding/server/{uuid}/validation-step', [OnboardingController::class, 'validationStep'])->name('onboarding.validation-step');
    Route::get('/onboarding/server/{uuid}/activity/{activity}', [OnboardingController::class, 'activity'])->whereNumber('activity')->name('onboarding.activity');
    Route::post('/onboarding/{action}', [OnboardingController::class, 'action'])->where('action', '[a-z-]+')->name('onboarding.action');

    Route::middleware('access.team-wide')->group(function () {
        Route::ui('/subscription', SubscriptionShow::class, [WebSubscriptionController::class, 'show'])->name('subscription.show');
        Route::ui('/subscription/new', SubscriptionIndex::class, [WebSubscriptionController::class, 'index'])->name('subscription.index');
        Route::post('/subscription/status', [WebSubscriptionController::class, 'status'])->name('subscription.status');
        Route::post('/subscription/checkout', [WebSubscriptionController::class, 'checkout'])->name('subscription.checkout');
        Route::post('/subscription/portal', [WebSubscriptionController::class, 'portal'])->name('subscription.portal');
        Route::post('/subscription/refund-eligibility', [WebSubscriptionController::class, 'refundEligibility'])->name('subscription.refund-eligibility');
        Route::post('/subscription/price-preview', [WebSubscriptionController::class, 'pricePreview'])->name('subscription.price-preview');
        Route::post('/subscription/quantity', [WebSubscriptionController::class, 'updateQuantity'])->name('subscription.quantity');
        Route::post('/subscription/refund', [WebSubscriptionController::class, 'refund'])->name('subscription.refund');
        Route::post('/subscription/cancel-now', [WebSubscriptionController::class, 'cancelNow'])->name('subscription.cancel-now');
        Route::post('/subscription/cancel-at-period-end', [WebSubscriptionController::class, 'cancelAtPeriodEnd'])->name('subscription.cancel-at-period-end');
        Route::post('/subscription/resume', [WebSubscriptionController::class, 'resume'])->name('subscription.resume');
        Route::post('/subscription/delete-team', [WebSubscriptionController::class, 'deleteTeam'])->name('subscription.delete-team');

        Route::ui('/settings', SettingsIndex::class, [SettingsGeneralController::class, 'show'])->name('settings.index');
        Route::post('/settings', [SettingsGeneralController::class, 'save'])->name('settings.index.save');
        Route::post('/settings/detect-public-ips', [SettingsGeneralController::class, 'detectPublicIps'])->name('settings.index.detect-public-ips');
        Route::ui('/settings/advanced', SettingsAdvanced::class, [SettingsAdvancedController::class, 'show'])->name('settings.advanced');
        Route::post('/settings/advanced', [SettingsAdvancedController::class, 'submit'])->name('settings.advanced.submit');
        Route::post('/settings/advanced/instant-save', [SettingsAdvancedController::class, 'instantSave'])->name('settings.advanced.instant-save');
        Route::post('/settings/advanced/domain-connect-key/clear', [SettingsAdvancedController::class, 'clearDomainConnectPrivateKey'])->name('settings.advanced.domain-connect-key.clear');
        Route::post('/settings/advanced/nodes', [SettingsAdvancedController::class, 'saveNodesEnabled'])->name('settings.advanced.nodes');
        Route::post('/settings/advanced/flux-url', [SettingsAdvancedController::class, 'saveFluxUrl'])->name('settings.advanced.flux-url');
        Route::post('/settings/advanced/custom-theme', [SettingsAdvancedController::class, 'saveCustomTheme'])->name('settings.advanced.custom-theme');
        Route::ui('/settings/updates', SettingsUpdates::class, [SettingsUpdatesController::class, 'show'])->name('settings.updates');
        Route::post('/settings/updates', [SettingsUpdatesController::class, 'save'])->name('settings.updates.save');
        Route::post('/settings/updates/instant-save', [SettingsUpdatesController::class, 'instantSave'])->name('settings.updates.instant-save');
        Route::post('/settings/updates/check', [SettingsUpdatesController::class, 'check'])->name('settings.updates.check');
        Route::ui('/settings/cluster-trust', SettingsFluxTrust::class, [SettingsFluxTrustController::class, 'show'])->name('settings.node-trust');
        Route::post('/settings/cluster-trust/{step}', [SettingsFluxTrustController::class, 'step'])->whereIn('step', RunFluxTrustStep::STEPS)->name('settings.node-trust.step')->middleware('nodes.enabled:create');
        Route::permanentRedirect('/settings/node-trust', '/settings/cluster-trust');
        Route::ui('/settings/image-scanning', InstanceImageScanning::class, [ImageScanningSettingsController::class, 'instance'])->name('settings.image-scanning');

        Route::ui('/settings/backup', SettingsBackup::class, [SettingsBackupController::class, 'show'])->name('settings.backup');
        Route::controller(SettingsBackupController::class)->prefix('/settings/backup')->name('settings.backup.')->group(function () {
            Route::post('/configure', 'configure')->name('configure');
            Route::post('/description', 'description')->name('description');
            Route::post('/before-update', 'beforeUpdate')->name('before-update');
            Route::post('/schedule', 'schedule')->name('schedule');
            Route::post('/toggle', 'toggle')->name('toggle');
            Route::post('/toggle-s3', 'toggleS3')->name('toggle-s3');
            Route::post('/now', 'backupNow')->name('now');
            Route::get('/executions', 'executions')->name('executions');
            Route::post('/executions/cleanup-failed', 'cleanupFailed')->name('executions.cleanup-failed');
            Route::post('/executions/cleanup-deleted', 'cleanupDeleted')->name('executions.cleanup-deleted');
            Route::post('/executions/delete', 'deleteExecution')->name('executions.delete');
            Route::post('/executions/download', 'download')->name('executions.download');
            Route::get('/executions/download-status', 'downloadStatus')->name('executions.download-status');
        });
        Route::ui('/settings/email', SettingsEmail::class, [SettingsEmailController::class, 'show'])->name('settings.email');
        Route::post('/settings/email', [SettingsEmailController::class, 'save'])->name('settings.email.save');
        Route::post('/settings/email/test', [SettingsEmailController::class, 'test'])->name('settings.email.test');
        Route::post('/settings/email/smtp-server/switch', [SettingsEmailController::class, 'switchServer'])->name('settings.email.smtp-server.switch');
        Route::post('/settings/email/smtp-server/add', [SettingsEmailController::class, 'addServer'])->name('settings.email.smtp-server.add');
        Route::post('/settings/email/smtp-server/rename', [SettingsEmailController::class, 'renameServer'])->name('settings.email.smtp-server.rename');
        Route::post('/settings/email/smtp-server/delete', [SettingsEmailController::class, 'deleteServer'])->name('settings.email.smtp-server.delete');
        Route::ui('/settings/oauth', SettingsOauth::class, [SettingsOauthController::class, 'show'])->name('settings.oauth');
        Route::post('/settings/oauth', [SettingsOauthController::class, 'save'])->name('settings.oauth.save');
        Route::post('/settings/oauth/registration', [SettingsOauthController::class, 'registration'])->name('settings.oauth.registration');
        Route::post('/settings/oauth/{provider}/toggle', [SettingsOauthController::class, 'toggle'])
            ->where('provider', '[A-Za-z0-9_-]+')
            ->name('settings.oauth.toggle');
        Route::ui('/settings/oauth/{provider}', SettingsOauth::class, [SettingsOauthController::class, 'show'])
            ->where('provider', '[A-Za-z0-9_-]+')
            ->name('settings.oauth.provider');
    });
    Route::ui('/profile', ProfileIndex::class, [WebProfileController::class, 'show'])->name('profile');
    // The endpoints of the Svelte profile page. Each works on the signed-in user only.
    Route::prefix('profile')->controller(WebProfileController::class)->group(function () {
        Route::post('/', 'update')->name('profile.update');
        Route::post('/avatar', 'storeAvatar')->name('profile.avatar.store');
        Route::delete('/avatar', 'destroyAvatar')->name('profile.avatar.destroy');
        Route::post('/email', 'requestEmailChange')->name('profile.email.request');
        Route::post('/email/verify', 'verifyEmailChange')->name('profile.email.verify');
        Route::post('/email/resend', 'resendEmailChange')->name('profile.email.resend');
        Route::delete('/email', 'cancelEmailChange')->name('profile.email.cancel');
        Route::put('/password', 'updatePassword')->name('profile.password.update');
        Route::post('/two-factor/{change}', 'twoFactor')->whereIn('change', ['enable', 'disable', 'recovery-codes'])->name('profile.two-factor');
        Route::post('/passkeys/registered', 'passkeyRegistered')->name('profile.passkeys.registered');
        Route::patch('/passkeys/{passkeyId}', 'renamePasskey')->whereNumber('passkeyId')->name('profile.passkeys.rename');
        Route::delete('/passkeys/{passkeyId}', 'destroyPasskey')->whereNumber('passkeyId')->name('profile.passkeys.destroy');
        Route::delete('/', 'destroy')->name('profile.destroy');
    });
    Route::get('/profile/avatar', ProfileAvatarController::class)->name('profile.avatar');
    Route::ui('/profile/appearance', ProfileAppearance::class, [AppearanceController::class, 'show'])->name('profile.appearance');
    Route::put('/profile/starred-menu-items', StarredMenuItemsController::class)->name('profile.starred-menu-items');
    Route::post('/profile/appearance/interface', [AppearanceController::class, 'updateInterface'])->name('profile.appearance.interface');
    // ?ui= keeps the stack of the page that sent the user here (the Svelte profile page sends ?ui=svelte).
    Route::get('/profile/passkeys/confirm', fn (Request $request) => redirect()->route('profile', in_array($request->query('ui'), ['livewire', 'svelte'], true) ? ['ui' => $request->query('ui')] : [])->with('status', 'passkey-add'))
        ->middleware('password.confirm')
        ->name('profile.passkeys.confirm');

    Route::prefix('tags')->middleware('access.team-wide')->group(function () {
        Route::ui('/{tagName?}', TagsShow::class, [WebTagController::class, 'show'])->name('tags.show');
        Route::post('/', [WebTagController::class, 'store'])->name('tags.store');
        Route::get('/{tagName}/deployments', [WebTagController::class, 'deployments'])->name('tags.deployments');
        Route::get('/{tagName}/resources', [WebTagController::class, 'resources'])->name('tags.resources');
        Route::post('/{tagName}/resources', [WebTagController::class, 'toggleResource'])->name('tags.resources.toggle');
        Route::post('/{tagName}/redeploy', [WebTagController::class, 'redeploy'])->name('tags.redeploy');
        Route::delete('/{tagName}', [WebTagController::class, 'destroy'])->name('tags.destroy');
    });

    Route::prefix('notifications')->middleware('access.team-wide')->group(function () {
        Route::ui('/email', NotificationEmail::class, [NotificationEmailController::class, 'show'])->name('notifications.email');
        Route::ui('/telegram', NotificationTelegram::class, [NotificationChannelController::class, 'telegram'])->name('notifications.telegram');
        Route::ui('/discord', NotificationDiscord::class, [NotificationChannelController::class, 'discord'])->name('notifications.discord');
        Route::ui('/slack', NotificationSlack::class, [NotificationChannelController::class, 'slack'])->name('notifications.slack');
        Route::ui('/pushover', NotificationPushover::class, [NotificationChannelController::class, 'pushover'])->name('notifications.pushover');
        Route::ui('/webhook', NotificationWebhook::class, [NotificationChannelController::class, 'webhook'])->name('notifications.webhook');
        Route::ui('/ntfy', NotificationNtfy::class, [NotificationChannelController::class, 'ntfy'])->name('notifications.ntfy');
        Route::ui('/gotify', NotificationGotify::class, [NotificationChannelController::class, 'gotify'])->name('notifications.gotify');
        Route::controller(NotificationEmailController::class)->prefix('/email')->name('notifications.email.')->group(function () {
            Route::post('/', 'save')->name('save');
            Route::post('/instant-save', 'instantSave')->name('instant-save');
            Route::post('/commit-details', 'commitDetails')->name('commit-details');
            Route::post('/event', 'toggleEvent')->name('event');
            Route::post('/test', 'test')->name('test');
            Route::post('/smtp-server/switch', 'switchServer')->name('smtp-server.switch');
            Route::post('/smtp-server/add', 'addServer')->name('smtp-server.add');
            Route::post('/smtp-server/rename', 'renameServer')->name('smtp-server.rename');
            Route::post('/smtp-server/delete', 'deleteServer')->name('smtp-server.delete');
        });
        Route::post('/discord/ping', [NotificationChannelController::class, 'togglePing'])->name('notifications.discord.ping');
        Route::controller(NotificationChannelController::class)->prefix('/{channel}')->whereIn('channel', ['discord', 'telegram', 'slack', 'pushover', 'ntfy', 'gotify', 'webhook'])->name('notifications.channel.')->group(function () {
            Route::post('/', 'save')->name('save');
            Route::post('/enabled', 'toggleEnabled')->name('enabled');
            Route::post('/event', 'toggleEvent')->name('event');
            Route::post('/test', 'test')->name('test');
        });
    });

    Route::prefix('storages')->middleware('access.team-wide')->group(function () {
        Route::ui('/', StorageIndex::class, [StorageController::class, 'index'])->name('storage.index');
        Route::post('/', [StorageController::class, 'store'])->name('storage.store');
        Route::ui('/{storage_uuid}', StorageShow::class, [StorageShowController::class, 'show'])->name('storage.show');
        Route::post('/{storage_uuid}', [StorageShowController::class, 'update'])->name('storage.update');
        Route::delete('/{storage_uuid}', [StorageShowController::class, 'destroy'])->name('storage.destroy');
        Route::post('/{storage_uuid}/test-connection', [StorageShowController::class, 'testConnection'])->name('storage.test-connection');
        Route::post('/{storage_uuid}/reset-host-key', [StorageShowController::class, 'resetHostKey'])->name('storage.reset-host-key');
        Route::post('/{storage_uuid}/backups/move', [StorageShowController::class, 'moveBackup'])->name('storage.backups.move');
        Route::post('/{storage_uuid}/backups/remove', [StorageShowController::class, 'removeBackup'])->name('storage.backups.remove');
        Route::ui('/{storage_uuid}/danger', StorageShow::class, [StorageShowController::class, 'show'])->name('storage.danger');
        Route::ui('/{storage_uuid}/resources', StorageShow::class, [StorageShowController::class, 'show'])->name('storage.resources');
    });
    Route::prefix('shared-variables')->group(function () {
        Route::ui('/', SharedVariablesIndex::class, [SharedVariablesController::class, 'index'])->name('shared-variables.index')->middleware('access.team-wide');
        Route::ui('/team', TeamSharedVariablesIndex::class, [SharedVariablesController::class, 'team'])->name('shared-variables.team.index')->middleware('access.team-wide');
        Route::post('/team', [SharedVariablesController::class, 'store'])->name('shared-variables.team.store')->middleware('access.team-wide');
        Route::post('/team/dev-view', [SharedVariablesController::class, 'saveDevView'])->name('shared-variables.team.dev-view')->middleware('access.team-wide');
        Route::ui('/team/canvas', SharedVariablesCanvas::class, [WebCanvasController::class, 'sharedVariables'])->name('shared-variables.team.canvas')->middleware('access.team-wide');
        Route::post('/team/canvas', [WebCanvasController::class, 'storeSharedVariable'])->name('shared-variables.team.canvas.store')->middleware('access.team-wide');
        Route::ui('/projects', ProjectSharedVariablesIndex::class, [SharedVariablesController::class, 'projects'])->name('shared-variables.project.index');
        Route::ui('/project/{project_uuid}', ProjectSharedVariablesShow::class, [SharedVariablesController::class, 'project'])->name('shared-variables.project.show');
        Route::post('/project/{project_uuid}', [SharedVariablesController::class, 'store'])->name('shared-variables.project.store');
        Route::post('/project/{project_uuid}/dev-view', [SharedVariablesController::class, 'saveDevView'])->name('shared-variables.project.dev-view');
        Route::ui('/project/{project_uuid}/canvas', SharedVariablesCanvas::class, [WebCanvasController::class, 'sharedVariables'])->name('shared-variables.project.canvas');
        Route::post('/project/{project_uuid}/canvas', [WebCanvasController::class, 'storeSharedVariable'])->name('shared-variables.project.canvas.store');
        Route::ui('/environments', EnvironmentSharedVariablesIndex::class, [SharedVariablesController::class, 'environments'])->name('shared-variables.environment.index');
        Route::ui('/environments/project/{project_uuid}/environment/{environment_uuid}', EnvironmentSharedVariablesShow::class, [SharedVariablesController::class, 'environment'])->name('shared-variables.environment.show');
        Route::post('/environments/project/{project_uuid}/environment/{environment_uuid}', [SharedVariablesController::class, 'store'])->name('shared-variables.environment.store');
        Route::post('/environments/project/{project_uuid}/environment/{environment_uuid}/dev-view', [SharedVariablesController::class, 'saveDevView'])->name('shared-variables.environment.dev-view');
        Route::ui('/environments/project/{project_uuid}/environment/{environment_uuid}/canvas', SharedVariablesCanvas::class, [WebCanvasController::class, 'sharedVariables'])->name('shared-variables.environment.canvas');
        Route::post('/environments/project/{project_uuid}/environment/{environment_uuid}/canvas', [WebCanvasController::class, 'storeSharedVariable'])->name('shared-variables.environment.canvas.store');
        Route::ui('/servers', ServerSharedVariablesIndex::class, [SharedVariablesController::class, 'servers'])->name('shared-variables.server.index')->middleware('access.team-wide');
        Route::ui('/server/{server_uuid}', ServerSharedVariablesShow::class, [SharedVariablesController::class, 'server'])->name('shared-variables.server.show')->middleware('access.team-wide');
        Route::post('/server/{server_uuid}', [SharedVariablesController::class, 'store'])->name('shared-variables.server.store')->middleware('access.team-wide');
        Route::post('/server/{server_uuid}/dev-view', [SharedVariablesController::class, 'saveDevView'])->name('shared-variables.server.dev-view')->middleware('access.team-wide');
        Route::ui('/server/{server_uuid}/canvas', SharedVariablesCanvas::class, [WebCanvasController::class, 'sharedVariables'])->name('shared-variables.server.canvas')->middleware('access.team-wide');
        Route::post('/server/{server_uuid}/canvas', [WebCanvasController::class, 'storeSharedVariable'])->name('shared-variables.server.canvas.store')->middleware('access.team-wide');
        // The rows of the Svelte editor pages (components/env-vars, EnvVarRowUrls): a shared variable of the session team, then its policy.
        Route::post('/variables/{variable_id}/values', [SharedVariablesController::class, 'values'])->whereNumber('variable_id')->name('shared-variables.variable.values');
        Route::post('/variables/{variable_id}/copy', [SharedVariablesController::class, 'copy'])->whereNumber('variable_id')->name('shared-variables.variable.copy');
        Route::post('/variables/{variable_id}/update', [SharedVariablesController::class, 'update'])->whereNumber('variable_id')->name('shared-variables.variable.update');
        Route::post('/variables/{variable_id}/lock', [SharedVariablesController::class, 'lock'])->whereNumber('variable_id')->name('shared-variables.variable.lock');
        Route::post('/variables/{variable_id}/delete', [SharedVariablesController::class, 'delete'])->whereNumber('variable_id')->name('shared-variables.variable.delete');
    });

    Route::prefix('team')->group(function () {
        Route::ui('/', TeamIndex::class, [WebTeamController::class, 'index'])->name('team.index')->middleware('access.team-wide');
        Route::post('/', [WebTeamController::class, 'update'])->name('team.update')->middleware('access.team-wide');
        Route::post('/avatar', [WebTeamController::class, 'storeAvatar'])->name('team.avatar.store')->middleware('access.team-wide');
        Route::delete('/avatar', [WebTeamController::class, 'destroyAvatar'])->name('team.avatar.destroy')->middleware('access.team-wide');
        Route::get('/{team_id}/avatar', TeamAvatarController::class)->whereNumber('team_id')->name('team.avatar');
        Route::ui('/members', TeamMemberIndex::class, [WebTeamMemberController::class, 'index'])->name('team.member.index')->middleware('access.team-wide');
        Route::middleware('access.team-wide')->group(function () {
            Route::post('/members/role', [WebTeamMemberController::class, 'updateRole'])->name('team.member.role');
            Route::post('/members/remove', [WebTeamMemberController::class, 'destroy'])->name('team.member.remove');
            Route::post('/members/access', [WebTeamMemberController::class, 'updateAccess'])->name('team.member.access');
            Route::post('/members/invitation-access', [WebTeamMemberController::class, 'invitationAccess'])->name('team.member.invitation-access');
            Route::post('/members/invitations', [WebTeamMemberController::class, 'invite'])->name('team.member.invite');
            Route::post('/members/invitations/revoke', [WebTeamMemberController::class, 'revokeInvitation'])->name('team.member.invitation.revoke');
        });
        Route::get('/members/{user_id}/avatar', ProfileAvatarController::class)->whereNumber('user_id')->name('team.member.avatar');
        Route::ui('/audit-log', TeamAuditLog::class, [WebTeamAuditLogController::class, 'index'])->name('team.audit-log')->middleware('access.team-wide');
        Route::ui('/image-scanning', TeamImageScanning::class, [ImageScanningSettingsController::class, 'team'])->name('team.image-scanning')->middleware('access.team-wide');
        Route::ui('/admin', TeamAdminView::class, [WebTeamAdminViewController::class, 'index'])->name('team.admin-view')->middleware('access.team-wide');
        Route::post('/admin/users/delete', [WebTeamAdminViewController::class, 'destroy'])->name('team.admin-view.delete')->middleware('access.team-wide');
        Route::ui('/danger', TeamDangerZone::class, [WebTeamDangerZoneController::class, 'index'])->name('team.danger-zone')->middleware('access.team-wide');
        Route::post('/danger/refresh', [WebTeamDangerZoneController::class, 'refresh'])->name('team.danger-zone.refresh')->middleware('access.team-wide');
        Route::post('/danger/delete', [WebTeamDangerZoneController::class, 'destroy'])->name('team.danger-zone.delete')->middleware('access.team-wide');
    });

    Route::ui('/terminal', TerminalIndex::class, [WebTerminalController::class, 'index'])->name('terminal')->middleware('can.access.terminal')->middleware('access.team-wide');
    // Svelte terminal pages (Web\Terminal): targets and session start. Not under a project or server route, so
    // SwitchToResourceTeam does not switch the session team.
    Route::post('/terminal/targets', [WebTerminalController::class, 'targets'])->name('terminal.targets')->middleware('can.access.terminal')->middleware('access.team-wide');
    Route::post('/terminal/connect', [WebTerminalController::class, 'connect'])->name('terminal.connect')->middleware('can.access.terminal')->middleware('access.team-wide');
    Route::prefix('terminal/{type}/{uuid}')->whereIn('type', ['application', 'database', 'service', 'server', 'cluster-application', 'cluster-stack'])->name('terminal.container.')->middleware('can.access.terminal')->controller(ContainerTerminalController::class)->group(function () {
        Route::post('/containers', 'containers')->whereIn('type', ['application', 'database', 'service', 'cluster-application', 'cluster-stack'])->name('containers');
        Route::post('/connect', 'connect')->name('connect');
    });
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

    Route::ui('/projects', ProjectIndex::class, [WebProjectController::class, 'index'])->name('project.index');
    Route::post('/projects', [WebProjectController::class, 'store'])->name('project.index.store');
    Route::ui('/projects/canvas', ProjectsCanvas::class, [WebCanvasController::class, 'projects'])->name('project.canvas.index');
    Route::post('/projects/canvas', [WebCanvasController::class, 'storeProject'])->name('project.canvas.index.store');
    Route::get('/project/{project_uuid}/icon', ProjectIconController::class)->name('project.icon');
    Route::post('/project/{project_uuid}/icon', [ProjectEditController::class, 'storeIcon'])->name('project.icon.store');
    Route::delete('/project/{project_uuid}/icon', [ProjectEditController::class, 'destroyIcon'])->name('project.icon.destroy');
    Route::get('/environments/{environment_uuid}/resources', [EnvironmentResourcesController::class, 'resources'])->name('project.resource.index.rows');
    Route::get('/files/download/{token}', FileBrowserDownloadController::class)->name('project.files.download')->middleware('can.access.terminal');
    Route::prefix('project/{project_uuid}')->group(function () {
        Route::ui('/', ProjectShow::class, [ProjectShowController::class, 'show'])->name('project.show');
        Route::post('/environments', [ProjectShowController::class, 'storeEnvironment'])->name('project.environment.store');
        Route::ui('/canvas', ProjectCanvas::class, [WebCanvasController::class, 'project'])->name('project.canvas');
        Route::post('/canvas/environments', [WebCanvasController::class, 'storeEnvironment'])->name('project.canvas.environment.store');
        Route::ui('/edit', ProjectEdit::class, [ProjectEditController::class, 'show'])->name('project.edit')->middleware('can.update.resource');
        Route::post('/edit', [ProjectEditController::class, 'update'])->name('project.edit.update');
        Route::delete('/', [ProjectEditController::class, 'destroy'])->name('project.destroy');
    });
    Route::prefix('project/{project_uuid}/environment/{environment_uuid}')->group(function () {
        Route::ui('/', ResourceIndex::class, [EnvironmentResourcesController::class, 'show'])->name('project.resource.index');
        Route::prefix('cluster-stack/{stack_uuid}')->middleware('nodes.enabled')->group(function () {
            Route::ui('/', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.show');
            Route::ui('/domains', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.domains');
            Route::ui('/environment-variables', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.environment-variables');
            Route::ui('/storages', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.storages');
            Route::ui('/backups', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.backups');
            Route::ui('/logs', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.logs');
            Route::ui('/terminal', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.terminal')->middleware('can.access.terminal');
            Route::ui('/scheduled-tasks', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.scheduled-tasks');
            Route::ui('/webhooks', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.webhooks');
            Route::ui('/tags', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.tags');
            Route::ui('/deployments', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.deployments');
            Route::ui('/resource-operations', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.resource-operations');
            Route::ui('/danger', ClusterStackShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-stack.danger');
            // The mutation routes of the Svelte sections (App\Http\Controllers\Web\Resource\Sections).
            ResourceSections::routes('cluster-stack');
        });
        Route::prefix('cluster-application/{workload_uuid}')->middleware('nodes.enabled')->group(function () {
            Route::ui('/', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.show');
            Route::ui('/domains', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.domains');
            Route::ui('/ports', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.ports');
            Route::ui('/environment-variables', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.environment-variables');
            Route::ui('/storage', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.storage');
            Route::ui('/advanced', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.advanced');
            Route::ui('/healthcheck', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.healthcheck');
            Route::ui('/resource-limits', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.resource-limits');
            Route::ui('/tags', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.tags');
            Route::ui('/deployments', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.deployments');
            Route::ui('/deployments/{deployment_uuid}', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.deployment.show');
            Route::ui('/builds/{build_uuid}', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.build.show');
            Route::ui('/logs', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.logs');
            Route::ui('/metrics', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.metrics');
            Route::ui('/git-source', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.git-source');
            Route::ui('/servers', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.servers');
            Route::ui('/previews', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.previews');
            Route::ui('/webhooks', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.webhooks');
            Route::ui('/backups', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.backups');
            Route::ui('/backups/{backup_uuid}', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.backup.show');
            Route::ui('/scheduled-tasks', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.scheduled-tasks');
            Route::ui('/terminal', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.terminal')->middleware('can.access.terminal');
            Route::ui('/files', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.files')->middleware('can.access.terminal');
            Route::ui('/resource-operations', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.resource-operations');
            Route::ui('/maintenance', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.maintenance');
            Route::ui('/danger', ClusterApplicationShow::class, [ResourceConfigurationController::class, 'show'])->name('project.cluster-application.danger');
            // The mutation routes of the Svelte sections (App\Http\Controllers\Web\Resource\Sections).
            ResourceSections::routes('cluster-application');
        });
        Route::ui('/clone', ProjectCloneMe::class, [EnvironmentCloneController::class, 'show'])->name('project.clone-me')->middleware('can.create.resources');
        Route::post('/clone', [EnvironmentCloneController::class, 'store'])->name('project.clone-me.store');
        Route::ui('/new', ResourceCreate::class, [ResourceCreateController::class, 'show'])->name('project.resource.create')->middleware('can.create.resources');
        Route::post('/new', [ResourceCreateController::class, 'store'])->name('project.resource.create.store')->middleware('can.create.resources');
        Route::post('/new/choose', [ResourceCreateController::class, 'choose'])->name('project.resource.create.choose')->middleware('can.create.resources');
        Route::post('/new/cluster', [ClusterResourceCreateController::class, 'store'])->name('project.resource.create.cluster.store')->middleware(['can.create.resources', 'nodes.enabled:create']);
        Route::post('/new/cluster/choose', [ClusterResourceCreateController::class, 'choose'])->name('project.resource.create.cluster.choose')->middleware(['can.create.resources', 'nodes.enabled:create']);
        Route::post('/new/cluster/repositories', [ClusterResourceCreateController::class, 'repositories'])->name('project.resource.create.cluster.repositories')->middleware(['can.create.resources', 'nodes.enabled:create']);
        Route::post('/new/cluster/branches', [ClusterResourceCreateController::class, 'branches'])->name('project.resource.create.cluster.branches')->middleware(['can.create.resources', 'nodes.enabled:create']);
        Route::post('/new/cluster/application', [ClusterResourceCreateController::class, 'storeApplication'])->name('project.resource.create.cluster.application')->middleware(['can.create.resources', 'nodes.enabled:create']);
        Route::post('/new/public', [ResourceCreateController::class, 'checkPublicRepository'])->name('project.resource.create.public')->middleware('can.create.resources');
        Route::post('/new/scan', [ResourceCreateController::class, 'scan'])->name('project.resource.create.scan')->middleware('can.create.resources');
        Route::post('/new/config-plan', [ResourceCreateController::class, 'configPlan'])->name('project.resource.create.config-plan')->middleware('can.create.resources');
        Route::post('/new/config-create', [ResourceCreateController::class, 'configCreate'])->name('project.resource.create.config-create')->middleware('can.create.resources');
        Route::post('/new/repositories', [ResourceCreateController::class, 'repositories'])->name('project.resource.create.repositories')->middleware('can.create.resources');
        Route::post('/new/branches', [ResourceCreateController::class, 'branches'])->name('project.resource.create.branches')->middleware('can.create.resources');
        Route::post('/new/application', [ResourceCreateController::class, 'storeApplication'])->name('project.resource.create.application')->middleware('can.create.resources');
        Route::post('/new/static-archive/prepare-s3', [ResourceCreateController::class, 'prepareStaticArchiveUpload'])->name('project.resource.create.static-archive.prepare-s3')->middleware('can.create.resources');
        Route::ui('/edit', EnvironmentEdit::class, [EnvironmentEditController::class, 'show'])->name('project.environment.edit')->middleware('can.update.resource');
        Route::post('/edit', [EnvironmentEditController::class, 'update'])->name('project.environment.update');
        Route::delete('/', [EnvironmentEditController::class, 'destroy'])->name('project.environment.destroy');
        Route::ui('/configuration', EnvironmentConfiguration::class, [EnvironmentConfigurationController::class, 'show'])->name('project.environment.configuration');
        Route::controller(EnvironmentConfigurationController::class)->prefix('configuration')->name('project.environment.configuration.')->group(function () {
            Route::get('/export', 'export')->name('export');
            Route::post('/connect/preview', 'previewConnect')->name('connect.preview');
            Route::post('/connect', 'connect')->name('connect');
            Route::post('/server/preview', 'previewServer')->name('server.preview');
            Route::post('/server', 'changeServer')->name('server');
            Route::post('/auto-apply', 'autoApply')->name('auto-apply');
            Route::post('/suspend', 'suspend')->name('suspend');
            Route::post('/resume/preview', 'previewResume')->name('resume.preview');
            Route::post('/resume', 'resume')->name('resume');
            Route::delete('/', 'disconnect')->name('disconnect');
            Route::post('/revisions/{revision_uuid}/approve', 'approve')->name('approve');
            Route::post('/revisions/{revision_uuid}/release', 'release')->name('release');
            Route::post('/revisions/{revision_uuid}/retry', 'retry')->name('retry');
        });
        Route::ui('/canvas', EnvironmentCanvas::class, [WebCanvasController::class, 'environment'])->name('project.environment.canvas');
    });
    Route::prefix('project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}')->group(function () {
        Route::ui('/', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.configuration');
        Route::ui('/domains', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.domains');
        Route::ui('/maintenance', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.maintenance');
        Route::ui('/swarm', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.swarm');
        Route::ui('/advanced', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.advanced');
        Route::ui('/environment-variables', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.environment-variables');
        Route::ui('/persistent-storage', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.persistent-storage');
        Route::ui('/backups', ApplicationBackupIndex::class, [VolumeBackupController::class, 'applicationIndex'])->name('project.application.backup.index');
        Route::ui('/backups/{backup_uuid}', ApplicationBackupShow::class, [VolumeBackupController::class, 'applicationShow'])->name('project.application.backup.show');
        // S3 and retention settings moved into the general page; keep old links working.
        Route::redirect('/backups/{backup_uuid}/s3', '/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}/backups/{backup_uuid}');
        Route::redirect('/backups/{backup_uuid}/retention', '/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}/backups/{backup_uuid}');
        Route::ui('/backups/{backup_uuid}/executions', ApplicationBackupShow::class, [VolumeBackupController::class, 'applicationShow'])->name('project.application.backup.executions');
        Route::ui('/backups/{backup_uuid}/danger', ApplicationBackupShow::class, [VolumeBackupController::class, 'applicationShow'])->name('project.application.backup.danger');
        // Mutation routes of the Svelte backup pages (w4b-volume-backups).
        VolumeBackupController::routes('application');
        Route::ui('/source', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.source');
        Route::ui('/scaling', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.scaling');
        Route::redirect('/servers', '/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}/scaling');
        Route::ui('/scheduled-tasks', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.scheduled-tasks.show');
        Route::ui('/webhooks', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.webhooks');
        Route::ui('/preview-deployments', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.preview-deployments');
        Route::ui('/healthcheck', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.healthcheck');
        Route::ui('/rollback', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.rollback');
        Route::ui('/resource-limits', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.resource-limits');
        Route::ui('/resource-operations', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.resource-operations');
        Route::ui('/metrics', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.metrics');
        Route::ui('/analytics', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.analytics');
        Route::ui('/vulnerabilities', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.vulnerabilities');
        Route::get('/vulnerabilities/sbom/{scan_uuid}/{format}', ImageScanSbomController::class)->name('project.application.vulnerabilities.sbom');
        Route::ui('/tags', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.tags');
        Route::ui('/danger', ApplicationConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.application.danger');

        Route::ui('/deployment', DeploymentIndex::class, [ResourceDeploymentController::class, 'index'])->name('project.application.deployment.index');
        Route::ui('/deployment/{deployment_uuid}', DeploymentShow::class, [ResourceDeploymentController::class, 'show'])->name('project.application.deployment.show');
        Route::ui('/logs', Logs::class, [ResourceLogsController::class, 'show'])->name('project.application.logs');
        Route::ui('/terminal', ExecuteContainerCommand::class, [ContainerTerminalController::class, 'resource'])->name('project.application.command')->middleware('can.access.terminal');
        Route::ui('/files', FileBrowser::class, [ResourceFileBrowserController::class, 'show'])->name('project.application.files')->middleware('can.access.terminal');
        ResourceFileBrowserController::routes('application');
        // Tasks open in a modal on the list page; keep old links (e.g. notifications) working.
        Route::get('/tasks/{task_uuid}', fn () => redirect()->route('project.application.scheduled-tasks.show', get_route_parameters()))->name('project.application.scheduled-tasks');
        // Mutation routes of the Svelte configuration sections (app/Http/Controllers/Web/Resource/Sections).
        ResourceSections::routes('application');
    });
    Route::prefix('project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}')->group(function () {
        Route::ui('/', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.configuration');
        Route::ui('/environment-variables', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.environment-variables');
        Route::ui('/servers', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.servers');
        // Import opens in a modal on the backups page; keep old links working.
        Route::redirect('/import-backup', '/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}/backups')->name('project.database.import-backup');
        Route::ui('/persistent-storage', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.persistent-storage');
        Route::ui('/healthcheck', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.healthcheck');
        Route::ui('/webhooks', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.webhooks');
        Route::ui('/resource-limits', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.resource-limits');
        Route::ui('/resource-operations', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.resource-operations');
        Route::ui('/metrics', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.metrics');
        Route::ui('/vulnerabilities', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.vulnerabilities');
        Route::get('/vulnerabilities/sbom/{scan_uuid}/{format}', ImageScanSbomController::class)->name('project.database.vulnerabilities.sbom');
        Route::ui('/tags', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.tags');
        Route::ui('/danger', DatabaseConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.database.danger');

        Route::ui('/logs', Logs::class, [ResourceLogsController::class, 'show'])->name('project.database.logs');
        Route::ui('/terminal', ExecuteContainerCommand::class, [ContainerTerminalController::class, 'resource'])->name('project.database.command')->middleware('can.access.terminal');
        Route::ui('/files', FileBrowser::class, [ResourceFileBrowserController::class, 'show'])->name('project.database.files')->middleware('can.access.terminal');
        ResourceFileBrowserController::routes('database');
        Route::ui('/backups', DatabaseBackupIndex::class, [DatabaseBackupsController::class, 'show'])->name('project.database.backup.index');
        // A schedule opens in a modal on the backups page; keep old links to its pages working.
        Route::get('/backups/{backup_uuid}/{section?}', fn (Request $request) => redirect()->route('project.database.backup.index', [
            ...collect($request->route()->parameters())->only(['project_uuid', 'environment_uuid', 'database_uuid'])->all(),
            'schedule' => $request->route('backup_uuid'),
        ]))->whereIn('section', ['executions', 'danger', 's3', 'retention']);
        // Mutation routes of the Svelte configuration sections (app/Http/Controllers/Web/Resource/Sections).
        ResourceSections::routes('database');
    });
    Route::prefix('project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}')->group(function () {
        Route::ui('/', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.configuration');
        Route::ui('/domains', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.domains');
        Route::ui('/maintenance', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.maintenance');
        Route::ui('/logs', Logs::class, [ResourceLogsController::class, 'show'])->name('project.service.logs');
        Route::ui('/analytics', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.analytics');
        Route::ui('/vulnerabilities', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.vulnerabilities');
        Route::get('/vulnerabilities/sbom/{scan_uuid}/{format}', ImageScanSbomController::class)->name('project.service.vulnerabilities.sbom');
        Route::ui('/environment-variables', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.environment-variables');
        Route::ui('/storages', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.storages');
        // Import opens in a modal on the backups page; keep old links working.
        Route::redirect('/import-backup', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/storage-backups')->name('project.service.import-backup');
        Route::redirect('/import-backup/{stack_service_uuid}', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups')->name('project.service.import-backup.database');
        Route::ui('/storage-backups', Index::class, [VolumeBackupController::class, 'serviceIndex'])->name('project.service.volume-backups.index');
        Route::ui('/storage-backups/{backup_uuid}', Show::class, [VolumeBackupController::class, 'serviceShow'])->name('project.service.volume-backups.show');
        // S3 and retention settings moved into the general page; keep old links working.
        Route::redirect('/storage-backups/{backup_uuid}/s3', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/storage-backups/{backup_uuid}');
        Route::redirect('/storage-backups/{backup_uuid}/retention', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/storage-backups/{backup_uuid}');
        Route::ui('/storage-backups/{backup_uuid}/executions', Show::class, [VolumeBackupController::class, 'serviceShow'])->name('project.service.volume-backups.executions');
        Route::ui('/storage-backups/{backup_uuid}/danger', Show::class, [VolumeBackupController::class, 'serviceShow'])->name('project.service.volume-backups.danger');
        // Mutation routes of the Svelte backup pages (w4b-volume-backups).
        VolumeBackupController::routes('service');
        Route::ui('/scheduled-tasks', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.scheduled-tasks.show');
        Route::ui('/webhooks', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.webhooks');
        Route::ui('/resource-operations', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.resource-operations');
        Route::ui('/tags', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.tags');
        Route::ui('/danger', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.danger');
        Route::ui('/template', ServiceConfiguration::class, [ResourceConfigurationController::class, 'show'])->name('project.service.template');
        Route::ui('/terminal', ExecuteContainerCommand::class, [ContainerTerminalController::class, 'resource'])->name('project.service.command')->middleware('can.access.terminal');
        Route::ui('/files', FileBrowser::class, [ResourceFileBrowserController::class, 'show'])->name('project.service.files')->middleware('can.access.terminal');
        ResourceFileBrowserController::routes('service');
        Route::ui('/{stack_service_uuid}/backups', ServiceDatabaseBackups::class, [ServiceDatabaseBackupsController::class, 'show'])->name('project.service.database.backups');
        Route::ui('/{stack_service_uuid}/backups/{backup_uuid}', ServiceDatabaseBackups::class, [ServiceDatabaseBackupsController::class, 'show'])->name('project.service.database.backup.show');
        Route::redirect('/{stack_service_uuid}/backups/{backup_uuid}/s3', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups/{backup_uuid}');
        Route::redirect('/{stack_service_uuid}/backups/{backup_uuid}/retention', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups/{backup_uuid}');
        Route::ui('/{stack_service_uuid}/backups/{backup_uuid}/executions', ServiceDatabaseBackups::class, [ServiceDatabaseBackupsController::class, 'show'])->name('project.service.database.backup.executions');
        Route::ui('/{stack_service_uuid}/backups/{backup_uuid}/danger', ServiceDatabaseBackups::class, [ServiceDatabaseBackupsController::class, 'show'])->name('project.service.database.backup.danger');
        // Not secret-manager/import (SecretManagerController::import, registered below): a redirect answers every method.
        Route::redirect('/{stack_service_uuid}/import', '/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}/{stack_service_uuid}/backups')->where('stack_service_uuid', '(?!secret-manager/)[^/]+')->name('project.service.database.import');
        Route::ui('/{stack_service_uuid}/advanced', ServiceIndex::class, [ServiceStackResourceController::class, 'show'])->name('project.service.index.advanced');
        Route::ui('/{stack_service_uuid}', ServiceIndex::class, [ServiceStackResourceController::class, 'show'])->name('project.service.index');
        // Tasks open in a modal on the list page; keep old links (e.g. notifications) working.
        Route::get('/tasks/{task_uuid}', fn () => redirect()->route('project.service.scheduled-tasks.show', get_route_parameters()))->name('project.service.scheduled-tasks');
        // Mutation routes of the Svelte configuration sections (app/Http/Controllers/Web/Resource/Sections).
        ResourceSections::routes('service');
    });
    // pages/Resource/Deployments.svelte and Deployment.svelte (Livewire Project\Application\Deployment\*): the history,
    // the log polls, and the deployment actions. Not under project/{project_uuid}, like resources/layout below.
    Route::prefix('resources/deployments/{uuid}')->name('resource.deployments.')->controller(ResourceDeploymentController::class)->group(function () {
        Route::get('/', 'history')->name('history');
        Route::get('/{deployment_uuid}', 'state')->name('state');
        Route::post('/{deployment_uuid}/debug', 'debug')->name('debug');
        Route::post('/{deployment_uuid}/cancel', 'cancel')->name('cancel');
        Route::post('/{deployment_uuid}/force-start', 'forceStart')->name('force-start');
        Route::post('/{deployment_uuid}/deploy-anyway', 'deployAnyway')->name('deploy-anyway');
        Route::post('/{deployment_uuid}/export', 'export')->name('export');
        Route::post('/{deployment_uuid}/download-all', 'downloadAll')->name('download-all');
    });
    // Svelte runtime logs page (ResourceLogsController): containers and log reads. Not under project/{project_uuid}:
    // SwitchToResourceTeam must not switch the session team on each stream poll.
    Route::prefix('resources/logs/{type}/{uuid}')->whereIn('type', ['application', 'database', 'service'])->name('resource.logs.')->controller(ResourceLogsController::class)->group(function () {
        Route::post('/targets', 'targets')->name('targets');
        Route::post('/read', 'read')->name('read');
        Route::post('/copy', 'copy')->name('copy');
        Route::post('/download', 'download')->name('download');
        Route::post('/timestamps', 'timestamps')->name('timestamps');
    });
    // Log reads and chart data of the cluster Runtime Logs and Metrics sections. Not under project/{project_uuid} either.
    ClusterLogsSection::readRoutes();
    ClusterMetricsSection::readRoutes();
    // Polled lists of the Svelte storage backup pages (w4b-volume-backups). Not under project/{project_uuid}.
    VolumeBackupController::readRoutes();
    // components/resource/ResourceLayout.svelte (Livewire headings of resources). Not under project/{project_uuid}:
    // SwitchToResourceTeam must not switch the session team on each poll (like servers/layout).
    // pages/Resource/DatabaseBackups.svelte. Not under project/{project_uuid}: SwitchToResourceTeam must not switch
    // the session team on the polls of the executions.
    DatabaseBackupsController::routes();
    // components/database-import (backup import of standalone and service databases). Not under project/{project_uuid}.
    DatabaseImportController::routes();

    Route::prefix('resources/layout/{type}/{uuid}')->whereIn('type', ['application', 'database', 'service', 'cluster-application', 'cluster-stack'])->name('resource.layout.')->controller(ResourceLayoutController::class)->group(function () {
        Route::get('/status', 'status')->name('status');
        Route::get('/section', 'section')->whereIn('type', ['cluster-application', 'cluster-stack'])->name('section');
        Route::get('/activity/{activity}', 'activity')->whereNumber('activity')->whereIn('type', ['application', 'database', 'service'])->name('activity');
        Route::post('/check', 'check')->whereIn('type', ['application', 'database', 'service'])->name('check');
        Route::post('/star', 'star')->name('star');
        Route::post('/actions/{action}', 'action')->name('action');
    });
    // Data of the Svelte Metrics and Analytics sections of a resource (they authorize `view`). Not under
    // project/{project_uuid}, like resources/layout: SwitchToResourceTeam must not switch on each refresh.
    Route::get('/resources/insights/{type}/{uuid}/metrics', [MetricsSection::class, 'data'])->whereIn('type', ['application', 'database'])->name('resource.insights.metrics');
    Route::get('/resources/insights/{type}/{uuid}/analytics', [AnalyticsSection::class, 'data'])->whereIn('type', ['application', 'service'])->name('resource.insights.analytics');
    // The DNS check poll of the Svelte application and service Domains sections (Livewire pollDnsChecks, authorizes `view`).
    Route::post('/resources/domains/{type}/{uuid}/poll', [DomainsSection::class, 'poll'])->whereIn('type', ['application', 'service'])->name('resource.domains.poll');
    // The poll of a running Move to cluster (components/resource/MoveToCluster.svelte, authorizes `update`).
    Route::get('/resources/cluster-move/{type}/{uuid}', [MoveToClusterController::class, 'status'])->whereIn('type', ['application', 'database', 'service'])->name('resource.cluster-move.status')->middleware('nodes.enabled');

    Route::middleware('access.team-wide')->group(function () {
        Route::ui('/servers/new/cluster-server', NodeOnboarding::class, [NodeOnboardingController::class, 'show'])->name('node.onboarding');
        Route::prefix('servers/new/cluster-server')->name('node.onboarding.')->middleware('nodes.enabled:create')->controller(NodeOnboardingController::class)->group(function () {
            Route::post('/connect', 'connect')->name('connect');
            Route::post('/{node_uuid}/install', 'install')->name('install');
            Route::post('/{node_uuid}/retry', 'retry')->name('retry');
            Route::post('/{node_uuid}/image-storage', 'saveImageStorage')->name('image-storage');
        });
        Route::prefix('cluster/{cluster_uuid}')->middleware('nodes.enabled')->group(function () {
            Route::ui('/', NodeClusterShow::class, [ClusterPageController::class, 'show'])->name('node-cluster.show');
            Route::ui('/resources', NodeClusterShow::class, [ClusterPageController::class, 'show'])->name('node-cluster.resources');
            Route::ui('/servers', NodeClusterShow::class, [ClusterPageController::class, 'show'])->name('node-cluster.nodes');
            Route::ui('/firewall', NodeClusterShow::class, [ClusterPageController::class, 'show'])->name('node-cluster.firewall');
            Route::ui('/advanced', NodeClusterShow::class, [ClusterPageController::class, 'show'])->name('node-cluster.advanced');
            Route::ui('/danger', NodeClusterShow::class, [ClusterPageController::class, 'show'])->name('node-cluster.delete');
            // The actions of the Svelte pages (pages/Cluster/*).
            Route::prefix('actions')->name('node-cluster.actions.')->controller(ClusterActionController::class)->group(function () {
                Route::post('/settings', 'saveSettings')->name('settings');
                Route::post('/pressure-policy', 'savePressurePolicy')->name('pressure-policy');
                Route::post('/failover', 'saveFailover')->name('failover');
                Route::post('/image-storage', 'saveImageStorage')->name('image-storage');
                Route::post('/network/reconcile', 'reconcileNetwork')->name('network.reconcile');
                Route::post('/network/repair', 'repairNetwork')->name('network.repair');
                Route::post('/sentinel/upgrade', 'upgradeSentinel')->name('sentinel.upgrade');
                Route::post('/ingress-tls-key/rotate', 'rotateIngressTlsKey')->name('ingress-tls-key.rotate');
                Route::post('/servers', 'assignNode')->name('servers.assign');
                Route::post('/servers/{node_uuid}/ingress', 'setIngress')->name('servers.ingress');
                Route::post('/servers/{node_uuid}/builder', 'setBuilder')->name('servers.builder');
                Route::post('/servers/{node_uuid}/tls-issuer', 'makeTlsIssuer')->name('servers.tls-issuer');
                Route::post('/firewall-rules', 'addFirewallRule')->name('firewall-rules.add');
                Route::post('/firewall-rules/canvas', 'createFirewallRule')->name('firewall-rules.canvas');
                Route::delete('/firewall-rules/{rule_uuid}', 'removeFirewallRule')->name('firewall-rules.remove');
                Route::delete('/cluster', 'destroy')->name('destroy');
            });
        });
        Route::prefix('cluster-server/{node_uuid}')->middleware('nodes.enabled')->group(function () {
            Route::ui('/', NodeShow::class, [NodePageController::class, 'show'])->name('node.show');
            Route::ui('/applications', NodeShow::class, [NodePageController::class, 'show'])->name('node.workloads');
            Route::ui('/containers', NodeShow::class, [NodePageController::class, 'show'])->name('node.containers');
            Route::ui('/sentinel', NodeShow::class, [NodePageController::class, 'show'])->name('node.sentinel');
            Route::ui('/metrics', Metrics::class, [NodePageController::class, 'show'])->name('node.metrics');
            Route::ui('/danger', NodeShow::class, [NodePageController::class, 'show'])->name('node.danger');
            Route::ui('/internal-dns', NodeInternalDns::class, [NodePageController::class, 'show'])->name('node.internal-dns');
            Route::ui('/activity', NodeActivity::class, [NodePageController::class, 'show'])->name('node.activity');
            Route::ui('/logs', NodeLogs::class, [NodePageController::class, 'show'])->name('node.logs');
            Route::ui('/terminal', ExecuteContainerCommand::class, [NodePageController::class, 'show'])->name('node.command')->middleware('can.access.terminal');
            // The actions of the Svelte pages (Web\Cluster\NodePages).
            NodePageController::routes();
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

        Route::ui('/servers', ServerIndex::class, [ServerController::class, 'index'])->name('server.index');
        Route::ui('/servers/canvas', ServerCanvas::class, [WebCanvasController::class, 'servers'])->name('server.canvas.index');
        Route::post('/servers/clusters', [ServerController::class, 'storeCluster'])->name('server.clusters.store')->middleware('nodes.enabled:create');
        // Not under server/{server_uuid}: SwitchToResourceTeam must not switch the session team on each poll.
        Route::get('/servers/dashboard-metrics/{uuid}', [ServerController::class, 'dashboardMetrics'])->name('server.dashboard-metrics');
        Route::get('/servers/address/{uuid}', [ServerController::class, 'address'])->name('server.address');
        // Polls of the Svelte server monitor pages (Sentinel, Metrics). Not under server/{server_uuid}, like dashboard-metrics.
        Route::get('/servers/sentinel-status/{uuid}', [ServerSentinelController::class, 'status'])->name('server.sentinel.status');
        Route::get('/servers/transfer-status/{uuid}', [ServerTransferController::class, 'status'])->name('server.transfer.status');
        Route::get('/servers/metrics-data/{uuid}', [ServerMetricsController::class, 'data'])->name('server.metrics.data');
        Route::prefix('servers/sentinel-logs/{uuid}')->name('server.sentinel-logs.')->controller(ServerSentinelController::class)->group(function () {
            Route::post('/', 'readLogs')->name('logs');
            Route::post('/copy', 'copyLogs')->name('copy');
            Route::post('/download', 'downloadLogs')->name('download');
        });
        // components/server/ServerLayout.svelte (Livewire\Server\Navbar). Not under server/{server_uuid}, like dashboard-metrics.
        Route::prefix('servers/layout/{uuid}')->name('server.layout.')->group(function () {
            Route::get('/status', [ServerLayoutController::class, 'status'])->name('status');
            Route::get('/activity/{activity}', [ServerLayoutController::class, 'activity'])->whereNumber('activity')->name('activity');
            Route::post('/star', [ServerLayoutController::class, 'star'])->name('star');
            Route::post('/proxy/start', [ServerLayoutController::class, 'startProxy'])->name('proxy.start');
            Route::post('/proxy/restart', [ServerLayoutController::class, 'restartProxy'])->name('proxy.restart');
            Route::post('/proxy/stop', [ServerLayoutController::class, 'stopProxy'])->name('proxy.stop');
            Route::post('/proxy/check', [ServerLayoutController::class, 'checkProxy'])->name('proxy.check');
        });
        // Svelte server Security > Vulnerabilities (ServerImageScanningController). Not under server/{server_uuid}, like server.layout.*.
        Route::prefix('servers/image-scanning/{uuid}')->name('server.image-scanning.')->controller(ServerImageScanningController::class)->group(function () {
            Route::get('/', 'state')->name('state');
            Route::post('/enable', 'enable')->name('enable');
            Route::post('/disable', 'disable')->name('disable');
            Route::post('/prepare', 'prepare')->name('prepare');
            Route::post('/delete-data', 'deleteData')->name('delete-data');
            Route::post('/limit', 'limit')->name('limit');
            Route::get('/host', 'host')->name('host');
            Route::get('/host/export', 'hostExport')->name('host.export');
            Route::post('/host/scan', 'hostScan')->name('host.scan');
            Route::post('/host/update-package', 'hostUpdatePackage')->name('host.update-package');
        });
        // Log stream of the Svelte proxy logs page (pages/Server/Proxy/Logs.svelte). Not under server/{server_uuid}, like server.layout.*.
        Route::prefix('servers/proxy-logs/{uuid}')->name('server.proxy-logs.')->controller(ServerProxyLogsController::class)->group(function () {
            Route::post('/', 'logs')->name('logs');
            Route::post('/copy', 'copy')->name('copy');
            Route::post('/download', 'download')->name('download');
        });
        Route::ui('/registries', ServerDockerRegistries::class, [DockerRegistriesController::class, 'index'])->name('registries.index');
        // Svelte registries pages (DockerRegistriesController). Not under server/{server_uuid}, like server.layout.*.
        Route::post('/registries/login', [DockerRegistriesController::class, 'loginOnServers'])->name('registries.login');
        Route::prefix('servers/registries/{uuid}')->name('registries.server.')->controller(DockerRegistriesController::class)->group(function () {
            Route::get('/', 'rows')->name('rows');
            Route::post('/test', 'test')->name('test');
            Route::post('/logout', 'logout')->name('logout');
            Route::post('/login', 'loginOnServer')->name('login');
        });
        Route::ui('/servers/new', ServerCreatePage::class, [ServerCreateController::class, 'show'])->name('server.create')->middleware('can:create,'.Server::class);
        Route::ui('/servers/new/{type}/{token_uuid}', ServerCreatePage::class, [ServerCreateController::class, 'show'])->name('server.create.token')->middleware('can:create,'.Server::class)->whereIn('type', ['hetzner', 'vultr', 'digital-ocean', 'hostinger']);
        Route::ui('/servers/new/{type}', ServerCreatePage::class, [ServerCreateController::class, 'show'])->name('server.create.type')->middleware('can:create,'.Server::class)->whereIn('type', ['hetzner', 'vultr', 'digital-ocean', 'hostinger', 'manual']);
        // pages/Server/Create.svelte (ServerCreateController).
        Route::prefix('servers/new')->name('server.create.')->middleware('can:create,'.Server::class)->controller(ServerCreateController::class)->group(function () {
            Route::post('/manual', 'storeManual')->name('manual.store');
            Route::post('/private-keys/generate', 'generatePrivateKey')->name('private-key.generate');
            Route::post('/private-keys/inspect', 'inspectPrivateKey')->name('private-key.inspect');
            Route::post('/private-keys', 'storePrivateKey')->name('private-key.store');
            Route::post('/{type}/tokens', 'storeToken')->name('token.store')->whereIn('type', ['hetzner', 'vultr', 'digital-ocean', 'hostinger']);
            Route::post('/{type}/{token_uuid}/data', 'providerData')->name('provider-data')->whereIn('type', ['hetzner', 'vultr', 'digital-ocean', 'hostinger']);
            Route::get('/{type}/{token_uuid}/cloud-init-scripts/{id}', 'cloudInitScript')->name('cloud-init-script')->whereIn('type', ['hetzner', 'vultr', 'digital-ocean'])->whereNumber('id');
            Route::post('/{type}/{token_uuid}', 'storeCloud')->name('cloud.store')->whereIn('type', ['hetzner', 'vultr', 'digital-ocean', 'hostinger']);
        });

        Route::prefix('server/{server_uuid}')->group(function () {
            Route::ui('/', ServerShow::class, [ServerShowController::class, 'show'])->name('server.show');
            Route::prefix('general')->name('server.show.')->controller(ServerShowController::class)->group(function () {
                Route::post('/save', 'save')->name('save');
                Route::post('/role', 'role')->name('role');
                Route::post('/validate', 'startValidation')->name('validate');
                Route::post('/validation-step', 'validationStep')->name('validation-step');
                Route::post('/check-localhost', 'checkLocalhost')->name('check-localhost');
                Route::post('/metadata', 'refreshMetadata')->name('metadata');
                Route::post('/provider/status', 'providerStatus')->name('provider-status');
                Route::post('/provider/power-on', 'powerOn')->name('power-on');
                Route::post('/provider/search', 'providerSearch')->name('provider-search');
                Route::post('/provider/link', 'providerLink')->name('provider-link');
                Route::post('/enable-management', 'enableManagement')->name('enable-management');
            });
            Route::prefix('transfer-finish')->name('server.transfer-finish.')->controller(ServerTransferFinishController::class)->group(function () {
                Route::post('/refresh', 'refresh')->name('refresh');
                Route::post('/check-all', 'checkAll')->name('check-all');
                Route::post('/step', 'step')->name('step');
                Route::post('/finish', 'finish')->name('finish');
            });
            Route::ui('/canvas', ServerCanvas::class, [WebCanvasController::class, 'servers'])->name('server.canvas');
            Route::ui('/advanced', ServerAdvanced::class, [ServerAdvancedController::class, 'show'])->name('server.advanced');
            Route::post('/advanced', [ServerAdvancedController::class, 'update'])->name('server.advanced.update');
            Route::ui('/swarm', ServerSwarm::class, [ServerSwarmController::class, 'show'])->name('server.swarm');
            Route::post('/swarm', [ServerSwarmController::class, 'update'])->name('server.swarm.update');
            Route::ui('/sentinel', SentinelShow::class, [ServerSentinelController::class, 'show'])->name('server.sentinel');
            Route::post('/sentinel/save', [ServerSentinelController::class, 'save'])->name('server.sentinel.save');
            Route::post('/sentinel/instant-save', [ServerSentinelController::class, 'instantSave'])->name('server.sentinel.instant-save');
            Route::post('/sentinel/command', [ServerSentinelController::class, 'command'])->name('server.sentinel.command');
            Route::ui('/sentinel/logs', SentinelLogs::class, [ServerSentinelController::class, 'logs'])->name('server.sentinel.logs');
            Route::ui('/private-key', PrivateKeyShow::class, [ServerPrivateKeyController::class, 'show'])->name('server.private-key');
            Route::post('/private-key/use', [ServerPrivateKeyController::class, 'use'])->name('server.private-key.use');
            Route::post('/private-key/check', [ServerPrivateKeyController::class, 'check'])->name('server.private-key.check');
            Route::post('/private-key/generate', [ServerPrivateKeyController::class, 'generate'])->name('server.private-key.generate');
            Route::post('/private-key/inspect', [ServerPrivateKeyController::class, 'inspect'])->name('server.private-key.inspect');
            Route::post('/private-key', [ServerPrivateKeyController::class, 'store'])->name('server.private-key.store');
            Route::ui('/cloud-provider-token', CloudProviderTokenShow::class, [ServerCloudProviderTokenController::class, 'show'])->name('server.cloud-provider-token');
            Route::post('/cloud-provider-token/validate', [ServerCloudProviderTokenController::class, 'validateToken'])->name('server.cloud-provider-token.validate');
            Route::post('/cloud-provider-token/use', [ServerCloudProviderTokenController::class, 'useToken'])->name('server.cloud-provider-token.use');
            Route::post('/cloud-provider-token/tokens', [ServerCloudProviderTokenController::class, 'storeToken'])->name('server.cloud-provider-token.store');
            Route::ui('/ca-certificate', CaCertificateShow::class, [ServerCaCertificateController::class, 'show'])->name('server.ca-certificate');
            Route::post('/ca-certificate', [ServerCaCertificateController::class, 'save'])->name('server.ca-certificate.save');
            Route::post('/ca-certificate/regenerate', [ServerCaCertificateController::class, 'regenerate'])->name('server.ca-certificate.regenerate');
            Route::ui('/resources', ResourcesShow::class, [ServerResourcesController::class, 'show'])->name('server.resources');
            Route::post('/resources/unmanaged', [ServerResourcesController::class, 'unmanaged'])->name('server.resources.unmanaged');
            Route::post('/resources/unmanaged/action', [ServerResourcesController::class, 'containerAction'])->name('server.resources.unmanaged.action');
            Route::ui('/cloudflare-tunnel', CloudflareTunnel::class, [ServerCloudflareTunnelController::class, 'show'])->name('server.cloudflare-tunnel');
            Route::prefix('cloudflare-tunnel')->name('server.cloudflare-tunnel.')->controller(ServerCloudflareTunnelController::class)->group(function () {
                Route::post('/manual', 'manual')->name('manual');
                Route::post('/disable', 'disable')->name('disable');
                Route::post('/update', 'update')->name('update');
                Route::post('/automated', 'automated')->name('automated');
                Route::post('/api', 'api')->name('api');
                Route::post('/replace-dns', 'replaceDns')->name('replace-dns');
                Route::post('/tokens', 'storeToken')->name('tokens');
            });
            Route::ui('/destinations', ServerDestinations::class, [ServerDestinationsController::class, 'show'])->name('server.destinations');
            Route::post('/destinations', [ServerDestinationsController::class, 'store'])->name('server.destinations.store');
            Route::post('/destinations/scan', [ServerDestinationsController::class, 'scan'])->name('server.destinations.scan');
            Route::post('/destinations/add', [ServerDestinationsController::class, 'add'])->name('server.destinations.add');
            Route::ui('/log-drains', LogDrains::class, [ServerLogDrainsController::class, 'show'])->name('server.log-drains');
            Route::post('/log-drains', [ServerLogDrainsController::class, 'submit'])->name('server.log-drains.submit');
            Route::post('/log-drains/instant', [ServerLogDrainsController::class, 'instant'])->name('server.log-drains.instant');
            Route::ui('/metrics', ServerCharts::class, [ServerMetricsController::class, 'show'])->name('server.metrics');
            Route::post('/metrics/settings', [ServerMetricsController::class, 'save'])->name('server.metrics.save');
            Route::post('/metrics/toggle', [ServerMetricsController::class, 'toggle'])->name('server.metrics.toggle');
            Route::ui('/analytics', ServerAnalytics::class, [ServerAnalyticsController::class, 'show'])->name('server.analytics');
            Route::post('/analytics/settings', [ServerAnalyticsController::class, 'save'])->name('server.analytics.save');
            Route::post('/analytics/toggle', [ServerAnalyticsController::class, 'toggle'])->name('server.analytics.toggle');
            Route::ui('/danger', DeleteServer::class, [ServerDangerController::class, 'show'])->name('server.delete');
            Route::delete('/danger', [ServerDangerController::class, 'destroy'])->name('server.delete.destroy');
            Route::ui('/transfer', ServerTransfer::class, [ServerTransferController::class, 'show'])->name('server.transfer');
            Route::post('/transfer/migrate', [ServerTransferController::class, 'migrate'])->name('server.transfer.migrate');
            Route::post('/transfer/back', [ServerTransferController::class, 'transferBack'])->name('server.transfer.back');
            Route::ui('/proxy', ProxyShow::class, [ServerProxyController::class, 'show'])->name('server.proxy');
            Route::prefix('proxy')->name('server.proxy.')->controller(ServerProxyController::class)->group(function () {
                Route::post('/select', 'select')->name('select');
                Route::post('/switch', 'switch')->name('switch');
                Route::post('/settings', 'settings')->name('settings');
                Route::post('/redirect', 'redirect')->name('redirect');
                Route::post('/unknown-host-status', 'unknownHostStatus')->name('unknown-host-status');
                Route::post('/error-page/reset', 'resetErrorPage')->name('error-page.reset');
                Route::post('/save', 'save')->name('save');
                Route::post('/configuration', 'configuration')->name('configuration');
                Route::post('/configuration/reset', 'resetConfiguration')->name('configuration.reset');
                Route::post('/configuration/versions/{version_uuid}/diff', 'versionDiff')->name('configuration.versions.diff');
                Route::post('/configuration/versions/{version_uuid}/restore', 'restoreVersion')->name('configuration.versions.restore');
            });
            Route::ui('/proxy/certificates', ProxyCertificatesShow::class, [ServerProxyCertificatesController::class, 'show'])->name('server.proxy.certificates');
            Route::prefix('proxy/certificates')->name('server.proxy.certificates.')->controller(ServerProxyCertificatesController::class)->group(function () {
                Route::post('/load', 'load')->name('load');
                Route::post('/delete', 'delete')->name('delete');
                Route::post('/delete-unused', 'deleteUnused')->name('delete-unused');
                Route::post('/renew', 'renew')->name('renew');
                Route::post('/backups/restore', 'restoreBackup')->name('backups.restore');
                Route::post('/backups/delete', 'deleteBackup')->name('backups.delete');
            });
            Route::ui('/proxy/dynamic', ProxyDynamicConfigurations::class, [ServerProxyDynamicController::class, 'show'])->name('server.proxy.dynamic-confs');
            Route::prefix('proxy/dynamic')->name('server.proxy.dynamic-confs.')->controller(ServerProxyDynamicController::class)->group(function () {
                Route::post('/list', 'list')->name('list');
                Route::post('/save', 'save')->name('save');
                Route::post('/delete', 'delete')->name('delete');
            });
            Route::ui('/proxy/logs', ProxyLogs::class, [ServerProxyLogsController::class, 'show'])->name('server.proxy.logs');
            Route::ui('/terminal', ExecuteContainerCommand::class, [ContainerTerminalController::class, 'server'])->name('server.command')->middleware('can.access.terminal');
            Route::ui('/docker-cleanup', DockerCleanup::class, [ServerDockerCleanupController::class, 'show'])->name('server.docker-cleanup');
            Route::prefix('docker-cleanup')->name('server.docker-cleanup.')->controller(ServerDockerCleanupController::class)->group(function () {
                Route::post('/', 'update')->name('update');
                Route::post('/run', 'run')->name('run');
                Route::post('/executions', 'executions')->name('executions');
                Route::get('/executions/{execution_uuid}', 'download')->name('download');
            });
            Route::ui('/images', DockerImages::class, [ServerDockerImagesController::class, 'show'])->name('server.docker-images');
            Route::post('/images/list', [ServerDockerImagesController::class, 'list'])->name('server.docker-images.list');
            Route::post('/images/delete', [ServerDockerImagesController::class, 'delete'])->name('server.docker-images.delete');
            Route::ui('/github-runners', GithubRunners::class, [ServerGithubRunnersController::class, 'show'])->name('server.github-runners');
            Route::prefix('github-runners')->name('server.github-runners.')->controller(ServerGithubRunnersController::class)->group(function () {
                Route::post('/', 'save')->name('save');
                Route::post('/toggle', 'toggle')->name('toggle');
                Route::post('/executions', 'executions')->name('executions');
                Route::post('/cancel', 'cancel')->name('cancel');
                Route::post('/sysbox', 'sysbox')->name('sysbox');
                Route::post('/sysbox/install', 'installSysbox')->name('sysbox.install');
            });
            Route::ui('/registries', ServerRegistries::class, [DockerRegistriesController::class, 'show'])->name('server.registries')->middleware('can.update.resource');
            Route::ui('/security', ServerSecurityIndex::class, [ServerSecurityController::class, 'show'])->name('server.security')->middleware('can.update.resource');
            Route::prefix('security')->name('server.security.')->group(function () {
                Route::post('/host-key', [ServerSecurityController::class, 'changeHostKey'])->name('host-key.change');
                Route::post('/terminal', [ServerSecurityController::class, 'toggleTerminal'])->name('terminal.toggle');
                Route::post('/connection', [ServerSecurityController::class, 'connection'])->name('connection');
                Route::post('/post-quantum/check', [ServerSecurityController::class, 'checkPostQuantum'])->name('post-quantum.check');
            });
            Route::ui('/security/patches', ServerSecurityPatches::class, [ServerSecurityPatchesController::class, 'show'])->name('server.security.patches')->middleware('can.update.resource');
            Route::prefix('security/patches')->name('server.security.patches.')->controller(ServerSecurityPatchesController::class)->group(function () {
                Route::post('/', 'save')->name('save');
                Route::post('/state', 'state')->name('state');
                Route::post('/check', 'check')->name('check');
                Route::post('/auto-updates', 'toggleAutomaticSecurityUpdates')->name('auto-updates');
                Route::post('/auto-updates/log', 'automaticUpdatesLog')->name('auto-updates.log');
                Route::post('/update', 'update')->name('update');
                Route::post('/remove-unused', 'removeUnused')->name('remove-unused');
                Route::post('/reboot', 'reboot')->name('reboot');
                Route::post('/test-email', 'testEmail')->name('test-email');
            });
            Route::ui('/security/vulnerabilities', ServerImageScanning::class, [ServerImageScanningController::class, 'show'])->name('server.security.vulnerabilities')->middleware('can.update.resource');
            // Old sub pages. Links in sent notifications still use them.
            Route::get('/security/image-scanning', fn (string $server_uuid) => redirect(route('server.security.vulnerabilities', ['server_uuid' => $server_uuid])))
                ->name('server.security.image-scanning');
            foreach (['terminal-access' => 'server-terminal-access-section', 'host-key' => 'server-host-key-section'] as $page => $section) {
                Route::get("/security/{$page}", fn (string $server_uuid) => redirect(route('server.security', ['server_uuid' => $server_uuid]).'#'.$section))
                    ->name("server.security.{$page}");
            }
        });
        Route::ui('/destinations', DestinationIndex::class, [DestinationController::class, 'index'])->name('destination.index');
        Route::post('/destinations', [DestinationController::class, 'store'])->name('destination.store');
        Route::ui('/destination/{destination_uuid}', DestinationShow::class, [DestinationShowController::class, 'show'])->name('destination.show');
        Route::post('/destination/{destination_uuid}', [DestinationShowController::class, 'update'])->name('destination.update');
        Route::delete('/destination/{destination_uuid}', [DestinationShowController::class, 'destroy'])->name('destination.destroy');
        Route::ui('/destination/{destination_uuid}/danger', DestinationShow::class, [DestinationShowController::class, 'show'])->name('destination.danger');
        Route::ui('/destination/{destination_uuid}/resources', DestinationResources::class, [DestinationShowController::class, 'resources'])->name('destination.resources');

        // Route::get('/security', fn () => view('security.index'))->name('security.index');
        Route::ui('/security/private-key', SecurityPrivateKeyIndex::class, [SecurityPrivateKeyController::class, 'index'])->name('security.private-key.index');
        Route::prefix('security/private-keys')->name('security.private-key.')->controller(SecurityPrivateKeyController::class)->group(function () {
            Route::post('/', 'store')->name('store');
            Route::post('/generate', 'generate')->name('generate');
            Route::post('/cleanup', 'cleanup')->name('cleanup');
            Route::post('/inspect', 'inspect')->name('inspect');
            Route::get('/{key_uuid}/editor', 'editor')->name('editor');
            Route::post('/{key_uuid}', 'update')->name('update');
            Route::post('/{key_uuid}/delete', 'destroy')->name('destroy');
            Route::post('/{key_uuid}/reveal', 'reveal')->name('reveal');
            Route::post('/{key_uuid}/rotate', 'rotate')->name('rotate');
        });
        // The key page was merged into the list; keep old bookmarks working.
        Route::get('/security/private-key/{private_key_uuid}', fn () => redirect()->route('security.private-key.index'))
            ->name('security.private-key.show');
        // Route::get('/security/private-key/new', SecurityPrivateKeyCreate::class)->name('security.private-key.create');

        Route::ui('/security/cloud-tokens', CloudTokens::class, [SecurityCloudTokenController::class, 'index'])->name('security.cloud-tokens');
        Route::ui('/security/integration-tokens', IntegrationTokens::class, [SecurityIntegrationTokenController::class, 'index'])->name('security.integration-tokens');
        Route::ui('/security/registry-credentials', RegistryCredentials::class, [SecurityRegistryCredentialController::class, 'index'])->name('security.registry-credentials');
        Route::prefix('security/registry-credentials')->name('security.registry-credentials.')->middleware('nodes.enabled:create')->controller(SecurityRegistryCredentialController::class)->group(function () {
            Route::post('/', 'store')->name('store');
            Route::post('/{registry_credential_uuid}', 'update')->name('update');
            Route::delete('/{registry_credential_uuid}', 'destroy')->name('destroy');
        });
        Route::ui('/security/cloud-tokens/{cloud_token_uuid}', SecurityCloudProviderTokenShow::class, [SecurityCloudTokenController::class, 'show'])->name('security.cloud-tokens.show');
        Route::ui('/security/cloud-init-scripts', CloudInitScripts::class, [SecurityCloudInitScriptController::class, 'index'])->name('security.cloud-init-scripts');
        Route::ui('/security/cloud-init-scripts/{cloud_init_script_uuid}', SecurityCloudInitScriptShow::class, [SecurityCloudInitScriptController::class, 'show'])->name('security.cloud-init-scripts.show');
        Route::prefix('security/cloud-tokens')->name('security.cloud-tokens.')->controller(SecurityCloudTokenController::class)->group(function () {
            Route::post('/', 'store')->name('store');
            Route::post('/{token_uuid}', 'update')->name('update');
            Route::post('/{token_uuid}/validate', 'check')->name('validate');
            Route::post('/{token_uuid}/delete', 'destroy')->name('destroy');
        });
        Route::prefix('security/integration-tokens')->name('security.integration-tokens.')->controller(SecurityIntegrationTokenController::class)->group(function () {
            Route::post('/', 'store')->name('store');
            Route::post('/{token_uuid}', 'update')->name('update');
            Route::post('/{token_uuid}/zones', 'refreshZones')->name('zones');
            Route::post('/{token_uuid}/delete', 'destroy')->name('destroy');
        });
        Route::prefix('security/cloud-init-scripts')->name('security.cloud-init-scripts.')->controller(SecurityCloudInitScriptController::class)->group(function () {
            Route::post('/', 'store')->name('store');
            Route::post('/{script_uuid}', 'update')->name('update');
            Route::post('/{script_uuid}/delete', 'destroy')->name('destroy');
        });
    });
    Route::ui('/security/api-tokens', ApiTokens::class, [SecurityApiTokenController::class, 'index'])->name('security.api-tokens');
    Route::prefix('security/api-tokens')->name('security.api-tokens.')->controller(SecurityApiTokenController::class)->group(function () {
        Route::post('/', 'store')->name('store');
        Route::post('/{token_id}', 'update')->whereNumber('token_id')->name('update');
        Route::post('/{token_id}/pause', 'pause')->whereNumber('token_id')->name('pause');
        Route::post('/{token_id}/roll', 'roll')->whereNumber('token_id')->name('roll');
        Route::post('/{token_id}/revoke', 'revoke')->whereNumber('token_id')->name('revoke');
        Route::post('/publishers', 'storePublisher')->name('publishers.store');
        Route::post('/publishers/{publisher_id}/delete', 'destroyPublisher')->whereNumber('publisher_id')->name('publishers.destroy');
    });
});

Route::middleware(['auth'])->group(function () {
    Route::ui('/select-team', SelectTeam::class, [SelectTeamController::class, 'show'])->name('team.select');
    Route::post('/select-team', [SelectTeamController::class, 'store'])->name('team.select.store');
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
    Route::ui('/sources', SourceIndex::class, [SourceController::class, 'index'])->name('source.all');
    // The "New source" dialogs of the Svelte Sources page (Livewire\Source\{Github,Gitlab,Gitea}\Create).
    Route::post('/sources/{provider}', [SourceController::class, 'store'])->whereIn('provider', ['github', 'gitlab', 'gitea'])->name('source.create');
    Route::ui('/source/github/{github_app_uuid}', GitHubChange::class, [GithubAppController::class, 'show'])->name('source.github.show');
    Route::ui('/source/github/{github_app_uuid}/danger', GitHubChange::class, [GithubAppController::class, 'show'])->name('source.github.danger');
    Route::ui('/source/github/{github_app_uuid}/permissions', GitHubChange::class, [GithubAppController::class, 'show'])->name('source.github.permissions');
    Route::ui('/source/github/{github_app_uuid}/resources', GitHubChange::class, [GithubAppController::class, 'show'])->name('source.github.resources');
    // The actions of the Svelte GitHub App page (Livewire\Source\Github\Change). POST: SwitchToResourceTeam does not switch.
    Route::prefix('/source/github/{github_app_uuid}')->name('source.github.')->controller(GithubAppController::class)->group(function () {
        Route::post('/save', 'save')->name('save');
        Route::post('/check-permissions', 'checkPermissions')->name('check-permissions');
        Route::post('/test-connection', 'testConnection')->name('test-connection');
        Route::post('/sync-name', 'syncName')->name('sync-name');
        Route::post('/manual', 'manual')->name('manual');
        Route::delete('/', 'destroy')->name('delete');
    });
    Route::ui('/source/gitlab/{gitlab_app_uuid}', GitLabChange::class, [GitOAuthSourceController::class, 'showGitlab'])->name('source.gitlab.show');
    Route::ui('/source/gitea/{gitea_app_uuid}', GiteaChange::class, [GitOAuthSourceController::class, 'showGitea'])->name('source.gitea.show');
    // The actions of the Svelte GitLab and Gitea pages (Livewire\Source\Gitlab\Change, Livewire\Source\Gitea\Change).
    foreach (['gitlab', 'gitea'] as $gitOAuthSource) {
        Route::prefix("/source/{$gitOAuthSource}/{{$gitOAuthSource}_app_uuid}")->name("source.{$gitOAuthSource}.")->controller(GitOAuthSourceController::class)
            ->group(function () {
                Route::post('/save', 'save')->name('save');
                Route::post('/system-wide', 'systemWide')->name('system-wide');
                Route::post('/redirect-uri', 'redirectUri')->name('redirect-uri');
                Route::post('/test-connection', 'testConnection')->name('test-connection');
                Route::delete('/', 'destroy')->name('delete');
            });
    }
});

Route::middleware(['auth'])->group(function () {
    Route::post('/upload/backup/{databaseUuid}', [UploadController::class, 'upload'])->name('upload.backup');
    Route::post('/upload/cluster-database/{workloadUuid}', [NodeDatabaseUploadController::class, 'upload'])->name('upload.cluster-database')->middleware('nodes.enabled');
    Route::post('/upload/static-archive', [UploadController::class, 'uploadStaticArchive'])->name('upload.static-archive');
    Route::get('/download/backup/{executionId}', function () {
        try {
            $exeuctionId = request()->route('executionId');
            $execution = ScheduledDatabaseBackupExecution::where('id', $exeuctionId)->first();
            $execution_team_id = $execution?->scheduledDatabaseBackup?->database?->team()?->id;
            // The same answer for a backup of another team, so that the numbers of the backups stay private.
            if (is_null($execution_team_id) || ! auth()->user()->teams()->whereKey($execution_team_id)->exists()) {
                return response()->json(['message' => 'Backup not found.'], 404);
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
                ->find(request()->route('executionId'));
            $execution_team_id = $execution?->scheduledVolumeBackup?->team_id;
            if (is_null($execution_team_id) || ! auth()->user()->teams()->whereKey($execution_team_id)->exists()) {
                return response()->json(['message' => 'Backup not found.'], 404);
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
