<?php

namespace App\Queue;

use App\Actions\Application\LoadComposeFile;
use App\Actions\Application\StopApplication;
use App\Actions\Application\StopApplicationOneServer;
use App\Actions\Application\StopApplicationPreview;
use App\Actions\Database\RestartDatabase;
use App\Actions\Database\StartDatabase;
use App\Actions\Database\StartDatabaseProxy;
use App\Actions\Database\StopDatabase;
use App\Actions\Database\StopDatabaseProxy;
use App\Actions\Docker\GetContainersStatus;
use App\Actions\Proxy\StartProxy;
use App\Actions\Proxy\StopProxy;
use App\Actions\Server\CleanupDocker;
use App\Actions\Server\DeleteServer;
use App\Actions\Server\StartLogDrain;
use App\Actions\Server\StartSentinel;
use App\Actions\Server\StopLogDrain;
use App\Actions\Server\StopSentinel;
use App\Actions\Server\ValidateServer;
use App\Actions\Service\DeployServiceApplication;
use App\Actions\Service\RestartService;
use App\Actions\Service\RestartServiceApplication;
use App\Actions\Service\StartService;
use App\Actions\Service\StopService;
use App\Actions\Service\StopServiceApplication;
use App\Actions\Shared\DeleteScheduledVolumeBackup;
use App\Events\ApplicationConfigurationChanged;
use App\Events\ApplicationStatusChanged;
use App\Events\ApplicationStopFailed;
use App\Events\BackupCreated;
use App\Events\CloudflareTunnelChanged;
use App\Events\CloudflareTunnelConfigured;
use App\Events\DatabaseImportFinished;
use App\Events\DatabaseProxyStopped;
use App\Events\DatabaseStatusChanged;
use App\Events\DeploymentLogUpdated;
use App\Events\DeploymentQueueChanged;
use App\Events\DnsRecordConfigurationFinished;
use App\Events\DockerCleanupDone;
use App\Events\FileStorageChanged;
use App\Events\ImageScanUpdated;
use App\Events\ProxyStatusChanged;
use App\Events\ProxyStatusChangedUI;
use App\Events\ScheduledTaskDone;
use App\Events\SentinelRestarted;
use App\Events\SentinelSynchronized;
use App\Events\ServerPackagesUpdateFinished;
use App\Events\ServerPatchCheckFinished;
use App\Events\ServerValidated;
use App\Events\ServiceChecked;
use App\Events\ServiceStartFinished;
use App\Events\ServiceStatusChanged;
use App\Events\TestEvent;
use App\Events\TransferFinishChanged;
use App\Jobs\ApiTokenExpirationWarningJob;
use App\Jobs\ApplicationDeploymentJob;
use App\Jobs\ApplicationPullRequestUpdateJob;
use App\Jobs\ApplyEnvironmentConfigJob;
use App\Jobs\AutoUpgradeSentinelJob;
use App\Jobs\CancelSupersededDeploymentJob;
use App\Jobs\CheckAndStartSentinelJob;
use App\Jobs\CheckClusterMoveForwardsJob;
use App\Jobs\CheckDomainDnsJob;
use App\Jobs\CheckForUpdatesJob;
use App\Jobs\CheckHelperImageJob;
use App\Jobs\CheckMissingDatabaseBackupsJob;
use App\Jobs\CheckMissingVolumeBackupsJob;
use App\Jobs\CheckRestoredServerIpJob;
use App\Jobs\CheckServerAfterRebootJob;
use App\Jobs\CheckTraefikVersionForServerJob;
use App\Jobs\CheckTraefikVersionJob;
use App\Jobs\CheckTransferFinishStepsJob;
use App\Jobs\CleanupGithubRunnerJob;
use App\Jobs\CleanupHelperContainersJob;
use App\Jobs\CleanupInstanceStuffsJob;
use App\Jobs\CleanupNodeImagesJob;
use App\Jobs\CleanUpNodeWorkloadMoveJob;
use App\Jobs\CleanupOrphanedPreviewContainersJob;
use App\Jobs\CloseServerDataDirectoryJob;
use App\Jobs\CommentConfigPlanJob;
use App\Jobs\CompleteNodeClusterLeaveJob;
use App\Jobs\ConfigureDnsRecordJob;
use App\Jobs\CoolifyTask;
use App\Jobs\DatabaseBackupJob;
use App\Jobs\DatabaseStartJob;
use App\Jobs\DeleteExpiredNodeVolumeCopiesJob;
use App\Jobs\DeleteFileDownloadJob;
use App\Jobs\DeleteNodePreviewCommentJob;
use App\Jobs\DeleteNodeStackJob;
use App\Jobs\DeleteNodeWorkloadJob;
use App\Jobs\DeleteResourceJob;
use App\Jobs\DeployDockerfileWorkloadJob;
use App\Jobs\DeployNodeStackJob;
use App\Jobs\DeployNodeWorkloadJob;
use App\Jobs\DeployRailpackWorkloadJob;
use App\Jobs\DeregisterGithubRunnerJob;
use App\Jobs\DistributeFluxTrustBundleJob;
use App\Jobs\DockerCleanupJob;
use App\Jobs\EndRedisSessionsJob;
use App\Jobs\FailOverNodeJob;
use App\Jobs\FinalizeResourceMigrationJob;
use App\Jobs\GithubAppPermissionJob;
use App\Jobs\HostPathCloneJob;
use App\Jobs\ImageRescanJob;
use App\Jobs\ImageScanAlertCheckJob;
use App\Jobs\ImageScanDigestJob;
use App\Jobs\ImportNodeDatabaseJob;
use App\Jobs\InspectNodeClusterNetworksJob;
use App\Jobs\ManageNodeWorkloadJob;
use App\Jobs\MigrateServerToInstanceJob;
use App\Jobs\MoveNodeWorkloadJob;
use App\Jobs\MoveV4ResourceToClusterJob;
use App\Jobs\NotifyNodeHealthJob;
use App\Jobs\NotifyNodeWorkloadStoppedJob;
use App\Jobs\NotifyResourceStoppedJob;
use App\Jobs\OnboardNodeJob;
use App\Jobs\PlanEnvironmentConfigJob;
use App\Jobs\PrepareFileDownloadJob;
use App\Jobs\PrepareImageScannerJob;
use App\Jobs\ProcessGithubPullRequestWebhook;
use App\Jobs\ProcessNodeBuildQueueJob;
use App\Jobs\ProvisionGithubRunnerJob;
use App\Jobs\PullChangelog;
use App\Jobs\PullSentinelReportJob;
use App\Jobs\PullTemplatesFromCDN;
use App\Jobs\PurgeMovedV4ResourcesJob;
use App\Jobs\PushServerUpdateJob;
use App\Jobs\ReconcileGithubRunnersJob;
use App\Jobs\ReconcileNodeClusterNetworkJob;
use App\Jobs\RecoverStaleNodeOperationsJob;
use App\Jobs\RefreshCandidatesJob;
use App\Jobs\RefreshConnectedNodesJob;
use App\Jobs\RefreshDefaultRedirectJob;
use App\Jobs\RefreshImageScanSummariesJob;
use App\Jobs\RefreshNodeContainersJob;
use App\Jobs\RefreshNodeInformationJob;
use App\Jobs\RegenerateSslCertJob;
use App\Jobs\ReleaseManagedDnsRecordsJob;
use App\Jobs\ReleaseRemovedDnsHostnamesJob;
use App\Jobs\RemoveClosedNodePreviewsJob;
use App\Jobs\RemoveContainerJob;
use App\Jobs\RemoveNodeWorkloadReplicaJob;
use App\Jobs\RemoveRotatedAuthorizedKeyJob;
use App\Jobs\RenewNodeDatabaseSslCertificatesJob;
use App\Jobs\RenewTraefikCertificateJob;
use App\Jobs\RestartProxyJob;
use App\Jobs\RestoreNodeDatabaseJob;
use App\Jobs\RevalidateUnusableS3StoragesJob;
use App\Jobs\RotatePrivateKeyJob;
use App\Jobs\RunNodePostDeploymentCommandJob;
use App\Jobs\ScanHostPackagesJob;
use App\Jobs\ScanResourceImagesJob;
use App\Jobs\ScheduledJobManager;
use App\Jobs\ScheduledTaskJob;
use App\Jobs\SendMessageToDiscordJob;
use App\Jobs\SendMessageToGotifyJob;
use App\Jobs\SendMessageToNtfyJob;
use App\Jobs\SendMessageToPushoverJob;
use App\Jobs\SendMessageToSlackJob;
use App\Jobs\SendMessageToTelegramJob;
use App\Jobs\SendVerificationEmailJob;
use App\Jobs\SendWebhookJob;
use App\Jobs\ServerAutoSecurityUpdatesCheckJob;
use App\Jobs\ServerCheckJob;
use App\Jobs\ServerCloudProviderStatusCheckJob;
use App\Jobs\ServerConnectionCheckJob;
use App\Jobs\ServerFilesFromServerJob;
use App\Jobs\ServerLimitCheckJob;
use App\Jobs\ServerManagerJob;
use App\Jobs\ServerPatchCheckJob;
use App\Jobs\ServerStorageCheckJob;
use App\Jobs\ServerStorageSaveJob;
use App\Jobs\StripeProcessJob;
use App\Jobs\SubscriptionCheckoutReminderJob;
use App\Jobs\SubscriptionInvoiceFailedJob;
use App\Jobs\SyncGithubDeploymentJob;
use App\Jobs\SyncNodeClusterDnsRecordsJob;
use App\Jobs\SyncNodeWorkloadSetJob;
use App\Jobs\UpdateCoolifyJob;
use App\Jobs\UpdateNodePreviewCommentJob;
use App\Jobs\UpdateStripeCustomerEmailJob;
use App\Jobs\UpgradeClusterSentinelJob;
use App\Jobs\UpgradeNodeSentinelJob;
use App\Jobs\ValidateAndInstallServerJob;
use App\Jobs\ValidateNewCloudServerJob;
use App\Jobs\VerifyStripeSubscriptionStatusJob;
use App\Jobs\VolumeBackupJob;
use App\Jobs\VolumeBackupRecoveryJob;
use App\Jobs\VolumeCloneJob;
use App\Models\ApplicationDeploymentQueue;
use App\Notifications\ApiTokenExpiringNotification;
use App\Notifications\ApiTokenFailingNotification;
use App\Notifications\Application\DeploymentFailed;
use App\Notifications\Application\DeploymentSuccess;
use App\Notifications\Application\PreviewApprovalRequired;
use App\Notifications\Application\RestartLimitReached;
use App\Notifications\Application\StatusChanged as ApplicationStopped;
use App\Notifications\Channels\EmailChannel;
use App\Notifications\Channels\TransactionalEmailChannel;
use App\Notifications\Container\ContainerRestarted;
use App\Notifications\Database\BackupFailed as DatabaseBackupFailed;
use App\Notifications\Database\BackupMissing;
use App\Notifications\Database\BackupSuccess as DatabaseBackupSuccess;
use App\Notifications\Database\BackupSuccessWithS3Warning;
use App\Notifications\ImageScan\ExploitedProblemFound;
use App\Notifications\ImageScan\VulnerabilityDigest;
use App\Notifications\Internal\GeneralNotification;
use App\Notifications\Node\ClusterDeploymentFailed;
use App\Notifications\Node\ClusterDeploymentSuccess;
use App\Notifications\Node\ClusterMoveDnsPending;
use App\Notifications\Node\ClusterNetworkRecovered;
use App\Notifications\Node\ClusterNetworkUnhealthy;
use App\Notifications\Node\Failover as NodeFailover;
use App\Notifications\Node\Reachable as NodeReachable;
use App\Notifications\Node\Unreachable as NodeUnreachable;
use App\Notifications\ProjectConfig\ConfigApplyFailed;
use App\Notifications\ProjectConfig\ConfigApprovalNeeded;
use App\Notifications\ScheduledJobRecovered;
use App\Notifications\ScheduledTask\TaskFailed;
use App\Notifications\ScheduledTask\TaskSuccess;
use App\Notifications\Server\AutomaticSecurityUpdatesFinished;
use App\Notifications\Server\CloudServerDeletionFailed;
use App\Notifications\Server\DockerCleanupFailed;
use App\Notifications\Server\DockerCleanupSuccess;
use App\Notifications\Server\ForceDisabled;
use App\Notifications\Server\ForceEnabled;
use App\Notifications\Server\HetznerDeletionFailed;
use App\Notifications\Server\HighDiskUsage;
use App\Notifications\Server\HostKeyChanged;
use App\Notifications\Server\Reachable;
use App\Notifications\Server\ServerPatchCheck;
use App\Notifications\Server\TraefikVersionOutdated;
use App\Notifications\Server\Unreachable;
use App\Notifications\SslExpirationNotification;
use App\Notifications\Test as TestNotification;
use App\Notifications\TransactionalEmails\EmailChangeVerification;
use App\Notifications\TransactionalEmails\InvitationLink;
use App\Notifications\TransactionalEmails\ResetPassword;
use App\Notifications\TransactionalEmails\Test as TransactionalEmailTest;
use App\Notifications\VolumeBackup\BackupFailed as VolumeBackupFailed;
use App\Notifications\VolumeBackup\BackupMissing as VolumeBackupMissing;
use App\Notifications\VolumeBackup\BackupSuccess as VolumeBackupSuccess;
use App\Notifications\VolumeBackup\RecoveryFailed;
use App\Services\ImageScan\Finding;
use App\Services\ImageScan\SecurityAction;
use BackedEnum;
use Carbon\CarbonInterface;
use Illuminate\Contracts\Queue\Job;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Foundation\Bus\PendingDispatch;
use Illuminate\Notifications\Notification;
use Illuminate\Queue\Attributes\DeleteWhenMissingModels;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Crypt;
use InvalidArgumentException;
use Lorisleiva\Actions\Decorators\JobDecorator;
use ReflectionClass;
use ReflectionMethod;
use ReflectionNamedType;
use ReflectionParameter;
use ReflectionUnionType;
use Spatie\Activitylog\Models\Activity;
use Stripe\Event;
use Throwable;

/**
 * Dispatches a job that the Go backend queued (backend/internal/handoff).
 *
 * Go writes `App\Queue\GoHandoff@handle` with JSON data, so it never writes serialized PHP. This class calls
 * `dispatch()` like the PHP controller does, so the job class keeps its own queue, tries, timeout, and unique lock.
 * A notification goes to its `notifiable` argument, for example a team.
 */
final class GoHandoff
{
    /**
     * Jobs, actions, events, and notifications that a Go route or job starts. Every job with a Go handler is also
     * here, because PHP runs it when the Go worker cannot. Add one line for each new class.
     *
     * @var list<class-string>
     */
    public const ALLOWED = [
        LoadComposeFile::class,
        StopApplication::class,
        StopApplicationOneServer::class,
        RestartDatabase::class,
        StartDatabase::class,
        StartDatabaseProxy::class,
        StopDatabase::class,
        StopDatabaseProxy::class,
        DeployServiceApplication::class,
        RestartService::class,
        RestartServiceApplication::class,
        StartService::class,
        StopService::class,
        StopServiceApplication::class,
        CleanupDocker::class,
        DeleteServer::class,
        ApplicationStopFailed::class,
        CloudflareTunnelChanged::class,
        DatabaseImportFinished::class,
        DatabaseProxyStopped::class,
        DatabaseStatusChanged::class,
        DeploymentLogUpdated::class,
        DeploymentQueueChanged::class,
        ProxyStatusChanged::class,
        ProxyStatusChangedUI::class,
        DockerCleanupDone::class,
        ServerPackagesUpdateFinished::class,
        ServiceStartFinished::class,
        ServiceStatusChanged::class,
        ApplyEnvironmentConfigJob::class,
        ApplicationDeploymentJob::class,
        ApplicationPullRequestUpdateJob::class,
        CancelSupersededDeploymentJob::class,
        CheckRestoredServerIpJob::class,
        CheckServerAfterRebootJob::class,
        CheckTraefikVersionForServerJob::class,
        CheckTraefikVersionJob::class,
        CheckTransferFinishStepsJob::class,
        CleanupGithubRunnerJob::class,
        CleanupHelperContainersJob::class,
        CleanupOrphanedPreviewContainersJob::class,
        CloseServerDataDirectoryJob::class,
        CommentConfigPlanJob::class,
        CoolifyTask::class,
        DatabaseStartJob::class,
        DeleteResourceJob::class,
        CheckDomainDnsJob::class,
        ConfigureDnsRecordJob::class,
        GoVolumeTransfer::class,
        HostPathCloneJob::class,
        PlanEnvironmentConfigJob::class,
        PrepareImageScannerJob::class,
        ProcessGithubPullRequestWebhook::class,
        ProvisionGithubRunnerJob::class,
        RegenerateSslCertJob::class,
        RenewNodeDatabaseSslCertificatesJob::class,
        RestoreNodeDatabaseJob::class,
        ImportNodeDatabaseJob::class,
        ReconcileGithubRunnersJob::class,
        RecoverStaleNodeOperationsJob::class,
        RefreshNodeContainersJob::class,
        SyncNodeWorkloadSetJob::class,
        DeployNodeWorkloadJob::class,
        ManageNodeWorkloadJob::class,
        DeleteNodeWorkloadJob::class,
        DeployNodeStackJob::class,
        DeleteNodeStackJob::class,
        InspectNodeClusterNetworksJob::class,
        ReconcileNodeClusterNetworkJob::class,
        OnboardNodeJob::class,
        RefreshNodeInformationJob::class,
        RefreshConnectedNodesJob::class,
        UpgradeNodeSentinelJob::class,
        UpgradeClusterSentinelJob::class,
        CompleteNodeClusterLeaveJob::class,
        AutoUpgradeSentinelJob::class,
        DeployDockerfileWorkloadJob::class,
        DeployRailpackWorkloadJob::class,
        ProcessNodeBuildQueueJob::class,
        CleanupNodeImagesJob::class,
        NotifyNodeHealthJob::class,
        NotifyNodeWorkloadStoppedJob::class,
        DeleteExpiredNodeVolumeCopiesJob::class,
        UpdateNodePreviewCommentJob::class,
        DeleteNodePreviewCommentJob::class,
        RemoveClosedNodePreviewsJob::class,
        CheckClusterMoveForwardsJob::class,
        CleanUpNodeWorkloadMoveJob::class,
        DistributeFluxTrustBundleJob::class,
        FailOverNodeJob::class,
        MoveNodeWorkloadJob::class,
        MoveV4ResourceToClusterJob::class,
        PurgeMovedV4ResourcesJob::class,
        RemoveNodeWorkloadReplicaJob::class,
        RunNodePostDeploymentCommandJob::class,
        SyncNodeClusterDnsRecordsJob::class,
        NodeFailover::class,
        ClusterMoveDnsPending::class,
        ReleaseManagedDnsRecordsJob::class,
        ReleaseRemovedDnsHostnamesJob::class,
        DnsRecordConfigurationFinished::class,
        FileStorageChanged::class,
        FinalizeResourceMigrationJob::class,
        DeregisterGithubRunnerJob::class,
        DockerCleanupJob::class,
        EndRedisSessionsJob::class,
        GithubAppPermissionJob::class,
        RemoveContainerJob::class,
        RenewTraefikCertificateJob::class,
        RestartProxyJob::class,
        RevalidateUnusableS3StoragesJob::class,
        PrepareFileDownloadJob::class,
        RemoveRotatedAuthorizedKeyJob::class,
        RotatePrivateKeyJob::class,
        ScanHostPackagesJob::class,
        ScanResourceImagesJob::class,
        SendMessageToDiscordJob::class,
        SendMessageToGotifyJob::class,
        SendMessageToNtfyJob::class,
        SendMessageToPushoverJob::class,
        SendMessageToSlackJob::class,
        SendMessageToTelegramJob::class,
        SendWebhookJob::class,
        ServerConnectionCheckJob::class,
        SyncGithubDeploymentJob::class,
        VolumeBackupJob::class,
        VolumeCloneJob::class,
        ContainerRestarted::class,
        DeploymentFailed::class,
        GeneralNotification::class,
        ForceDisabled::class,
        ServerFilesFromServerJob::class,
        ServerLimitCheckJob::class,
        ServerStorageCheckJob::class,
        ServerStorageSaveJob::class,
        StripeProcessJob::class,
        SubscriptionCheckoutReminderJob::class,
        SubscriptionInvoiceFailedJob::class,
        UpdateStripeCustomerEmailJob::class,
        VerifyStripeSubscriptionStatusJob::class,
        CloudServerDeletionFailed::class,
        HetznerDeletionFailed::class,
        HighDiskUsage::class,
        HostKeyChanged::class,
        Reachable::class,
        Unreachable::class,
        StopLogDrain::class,
        StopSentinel::class,
        ScheduledTaskJob::class,
        CheckMissingDatabaseBackupsJob::class,
        CheckMissingVolumeBackupsJob::class,
        ScheduledTaskDone::class,
        BackupCreated::class,
        ScheduledJobRecovered::class,
        TaskFailed::class,
        TaskSuccess::class,
        BackupMissing::class,
        VolumeBackupMissing::class,
        StartLogDrain::class,
        StartProxy::class,
        StopProxy::class,
        StartSentinel::class,
        ValidateServer::class,
        RefreshImageScanSummariesJob::class,
        ValidateAndInstallServerJob::class,
        ValidateNewCloudServerJob::class,
        SentinelSynchronized::class,
        CheckAndStartSentinelJob::class,
        PullSentinelReportJob::class,
        PushServerUpdateJob::class,
        ImageRescanJob::class,
        ImageScanAlertCheckJob::class,
        ImageScanDigestJob::class,
        ServerAutoSecurityUpdatesCheckJob::class,
        ServerCheckJob::class,
        ServerCloudProviderStatusCheckJob::class,
        ServerManagerJob::class,
        ServerPatchCheckJob::class,
        DatabaseBackupFailed::class,
        DatabaseBackupSuccess::class,
        BackupSuccessWithS3Warning::class,
        DatabaseBackupJob::class,
        ApiTokenExpiringNotification::class,
        ApiTokenFailingNotification::class,
        DeploymentSuccess::class,
        PreviewApprovalRequired::class,
        RestartLimitReached::class,
        ApplicationStopped::class,
        ExploitedProblemFound::class,
        VulnerabilityDigest::class,
        ConfigApplyFailed::class,
        ConfigApprovalNeeded::class,
        ClusterDeploymentFailed::class,
        ClusterDeploymentSuccess::class,
        ClusterNetworkUnhealthy::class,
        ClusterNetworkRecovered::class,
        NodeReachable::class,
        NodeUnreachable::class,
        AutomaticSecurityUpdatesFinished::class,
        DockerCleanupFailed::class,
        DockerCleanupSuccess::class,
        ForceEnabled::class,
        ServerPatchCheck::class,
        TraefikVersionOutdated::class,
        SslExpirationNotification::class,
        TestNotification::class,
        EmailChangeVerification::class,
        InvitationLink::class,
        ResetPassword::class,
        TransactionalEmailTest::class,
        VolumeBackupFailed::class,
        VolumeBackupSuccess::class,
        RecoveryFailed::class,
        StopApplicationPreview::class,
        MigrateServerToInstanceJob::class,
        NotifyResourceStoppedJob::class,
        RefreshCandidatesJob::class,
        RefreshDefaultRedirectJob::class,
        ServiceChecked::class,
        GetContainersStatus::class,
        VolumeBackupRecoveryJob::class,
        ApplicationConfigurationChanged::class,
        ApplicationStatusChanged::class,
        CloudflareTunnelConfigured::class,
        TestEvent::class,
        ImageScanUpdated::class,
        SentinelRestarted::class,
        ServerPatchCheckFinished::class,
        ServerValidated::class,
        TransferFinishChanged::class,
        CleanupInstanceStuffsJob::class,
        DeleteFileDownloadJob::class,
        ScheduledJobManager::class,
        DeleteScheduledVolumeBackup::class,
        ApiTokenExpirationWarningJob::class,
        CheckForUpdatesJob::class,
        CheckHelperImageJob::class,
        PullChangelog::class,
        SendVerificationEmailJob::class,
        UpdateCoolifyJob::class,
        PullTemplatesFromCDN::class,
    ];

    /** @var array<string, Model> */
    private array $models = [];

    /**
     * @param  array{class: string, args: string, queue?: string, delay?: int}  $data
     */
    public function handle(Job $job, array $data): void
    {
        $class = $data['class'];
        if (! in_array($class, self::ALLOWED, true)) {
            throw new InvalidArgumentException("Go cannot dispatch [{$class}].");
        }

        try {
            $named = json_decode(Crypt::decryptString($data['args']), true, flags: JSON_THROW_ON_ERROR);
            // Go queued the other channels already, and only the email is left.
            $onlyEmail = Arr::pull($named, 'onlyChannel') === 'email';
            $arguments = $this->arguments($class, $named);
        } catch (ModelNotFoundException $e) {
            // The model is gone before the job runs. SerializesModels deletes or fails the job for the same reason.
            $this->deletesWhenModelsAreMissing($class) ? $job->delete() : $job->fail($e);

            return;
        }

        if (is_subclass_of($class, Notification::class)) {
            $notifiable = array_shift($arguments);
            $notification = new $class(...$arguments);
            if ($onlyEmail) {
                $channel = str_starts_with($class, 'App\\Notifications\\TransactionalEmails\\') && ! method_exists($notifiable, 'getRecipients')
                    ? TransactionalEmailChannel::class : EmailChannel::class;
                $notifiable->notifyNow($notification, [$channel]);
            } else {
                $notifiable->notify($notification);
            }
            $job->delete();

            return;
        }

        try {
            $pending = $class::dispatch(...$arguments);
        } catch (Throwable $e) {
            if ($class !== ApplicationDeploymentJob::class) {
                throw $e;
            }
            // The constructor refused the deployment, as in queue_application_deployment(). It must not stay in progress.
            fail_undispatchable_deployment(ApplicationDeploymentQueue::query()->findOrFail($arguments[0]), $e);
            $job->delete();

            return;
        }
        if ($pending instanceof PendingDispatch) {
            if (isset($data['queue'])) {
                $pending->onQueue($data['queue']);
            }
            if (isset($data['delay'])) {
                $pending->delay($data['delay']);
            }
        }
        // The destructor of PendingDispatch queues the job. Delete this one only after that.
        unset($pending);

        $job->delete();
    }

    /**
     * Put the named arguments in the order of the signature. A skipped argument gets its default only when a later
     * one is present, so an action receives the same parameters as from a positional PHP call.
     *
     * @param  class-string  $class
     * @param  array<string, mixed>  $named
     * @return list<mixed>
     */
    private function arguments(string $class, array $named): array
    {
        $arguments = [];
        $defaults = [];
        if (is_subclass_of($class, Notification::class)) {
            $arguments[] = $this->model(...($named['notifiable'] ?? throw new InvalidArgumentException("Missing notifiable for [{$class}].")));
            unset($named['notifiable']);
        }
        foreach ($this->parameters($class) as $parameter) {
            $name = $parameter->getName();
            if (array_key_exists($name, $named)) {
                array_push($arguments, ...$defaults);
                $arguments[] = $this->value($parameter, $named[$name]);
                $defaults = [];
                unset($named[$name]);

                continue;
            }
            if (! $parameter->isDefaultValueAvailable()) {
                throw new InvalidArgumentException("Missing argument [{$name}] for [{$class}].");
            }
            $defaults[] = $parameter->getDefaultValue();
        }
        if ($named !== []) {
            throw new InvalidArgumentException('Unknown arguments ['.implode(', ', array_keys($named))."] for [{$class}].");
        }

        return $arguments;
    }

    /**
     * @param  class-string  $class
     * @return list<ReflectionParameter>
     */
    private function parameters(string $class): array
    {
        // An action gets the parameters of asJob() or handle(). Jobs and events get the ones of the constructor.
        if (! method_exists($class, 'makeJob')) {
            return (new ReflectionClass($class))->getConstructor()?->getParameters() ?? [];
        }
        $parameters = (new ReflectionMethod($class, method_exists($class, 'asJob') ? 'asJob' : 'handle'))->getParameters();
        if (isset($parameters[0]) && collect($this->types($parameters[0]))->contains(fn (string $type) => is_a($type, JobDecorator::class, true))) {
            array_shift($parameters);
        }

        return $parameters;
    }

    private function value(ReflectionParameter $parameter, mixed $value): mixed
    {
        if ($parameter->getDeclaringClass()?->getName() === StripeProcessJob::class) {
            return Event::constructFrom($value);
        }
        if ($parameter->getDeclaringClass()?->getName() === ExploitedProblemFound::class && $parameter->getName() === 'problems') {
            return array_map(fn (array $problem): array => [...$problem, 'finding' => Finding::fromArray($problem['finding']), 'action' => SecurityAction::fromArray($problem['action'] ?? [])], $value);
        }
        if (is_array($value) && count($value) === 2 && isset($value['model'], $value['id'])) {
            // PHP passes one object for two arguments. Horizon compares the models of a job, and two copies of a server have
            // settings that refer back to them, which PHP cannot compare.
            return $this->models["{$value['model']}:{$value['id']}"] ??= $this->model($value['model'], $value['id']);
        }
        if (is_array($value) && array_is_list($value) && isset($value[0]['model'], $value[0]['id'])) {
            return collect($value)->map(function (array $entry): Model {
                $model = $this->model($entry['model'], $entry['id']);
                foreach (Arr::except($entry, ['model', 'id']) as $name => $extra) {
                    $model->{$name} = $extra;
                }

                return $model;
            });
        }
        if (is_array($value)) {
            foreach ($this->types($parameter) as $type) {
                if (str_starts_with($type, 'App\\Notifications\\Dto\\')) {
                    return $this->message($type, $value);
                }
            }
        }
        if (is_string($value) || is_int($value)) {
            foreach ($this->types($parameter) as $type) {
                if (is_subclass_of($type, BackedEnum::class)) {
                    return $type::from($value);
                }
                if (is_a($type, CarbonInterface::class, true)) {
                    return $type::parse($value, 'UTC');
                }
            }
        }

        return $value;
    }

    /**
     * Build the message of a notification channel from its public properties. Discord keeps its fields private.
     *
     * @param  class-string  $class
     * @param  array<string, mixed>  $values
     */
    private function message(string $class, array $values): object
    {
        $names = array_map(fn (ReflectionParameter $parameter) => $parameter->getName(), $this->parameters($class));
        $message = new $class(...array_intersect_key($values, array_flip($names)));
        foreach (array_diff_key($values, array_flip($names)) as $name => $value) {
            if ($name === 'fields') {
                array_map(fn (array $field) => $message->addField(...$field), $value ?? []);
            } elseif (property_exists($message, $name)) {
                $message->{$name} = $value;
            }
        }

        return $message;
    }

    private function model(string $model, int $id): Model
    {
        $class = $model === 'Activity' ? Activity::class : 'App\\Models\\'.$model;
        if (preg_match('/^[A-Za-z]+$/', $model) !== 1 || ! is_subclass_of($class, Model::class)) {
            throw new InvalidArgumentException("Unknown model [{$model}].");
        }

        // The query that SerializesModels uses. It also finds a soft-deleted model.
        return (new $class)->newQueryForRestoration($id)->useWritePdo()->firstOrFail();
    }

    /**
     * @return list<string>
     */
    private function types(ReflectionParameter $parameter): array
    {
        $type = $parameter->getType();
        $types = $type instanceof ReflectionUnionType ? $type->getTypes() : [$type];

        return array_values(array_map(fn (ReflectionNamedType $type) => $type->getName(), array_filter($types, fn ($type) => $type instanceof ReflectionNamedType)));
    }

    /**
     * @param  class-string  $class
     */
    private function deletesWhenModelsAreMissing(string $class): bool
    {
        $reflection = new ReflectionClass($class);

        return $reflection->getDefaultProperties()['deleteWhenMissingModels']
            ?? $reflection->getAttributes(DeleteWhenMissingModels::class) !== [];
    }
}
