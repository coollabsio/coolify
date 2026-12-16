<?php

namespace App\Services\DeployTriggers;

use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Services\DeployTriggers\Contract\ApplicationDecision;
use App\Services\DeployTriggers\Contract\Sha;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/**
 * Persists push decisions: folded skipped rows, base commits, trigger sets, and scans.
 */
class TriggerRecorder
{
    public const SKIPPED_LOG_LIMIT = 20;

    /**
     * @param  PullRequestContext|null  $pullRequest  the pull request of the push; a skip of a pull request never touches the application
     */
    public function recordSkip(Application $application, ?ApplicationPreview $preview, ApplicationDecision $decision, string $after, ?string $readBase, bool $baseIsStored, ?string $commitMessage, ?PullRequestContext $pullRequest = null): ApplicationDeploymentQueue
    {
        $pullRequestId = $preview?->pull_request_id ?? $pullRequest?->number ?? 0;
        $row = DB::transaction(function () use ($application, $preview, $decision, $after, $readBase, $baseIsStored, $commitMessage, $pullRequest, $pullRequestId): ApplicationDeploymentQueue {
            $baseTarget = $preview ?? ($pullRequestId > 0 ? null : $application);
            // A skip decided without a base (from the files of the push only) does not tell what is deployed.
            if ($baseIsStored && $readBase !== null && $baseTarget !== null) {
                $this->advanceBase($baseTarget, $readBase, $after);
            }

            $newest = ApplicationDeploymentQueue::query()
                ->where('application_id', $application->id)
                ->where('pull_request_id', $pullRequestId)
                ->orderByDesc('id')
                ->lockForUpdate()
                ->first();

            // Only fold into a push that deploy triggers skipped, not into a preview skipped for another reason.
            $row = $newest?->status === ApplicationDeploymentStatus::SKIPPED->value && is_array($newest->trigger_reason)
                ? $newest
                : $this->newSkippedRow($application, $pullRequestId, $after, $preview?->git_type ?? $pullRequest?->gitType);

            $row->forceFill([
                'commit' => $after,
                'commit_message' => $commitMessage ?? $row->commit_message,
                'trigger_reason' => [...$decision->toTriggerReason($after), 'pull_request_html_url' => $preview?->pull_request_html_url ?? $pullRequest?->htmlUrl],
                'skipped_count' => ($row->skipped_count ?? 0) + 1,
                'first_skipped_commit' => $row->first_skipped_commit ?? $after,
                'finished_at' => Carbon::now(),
            ])->save();

            $row->addLogEntry("Skipped {$after}: {$decision->reason}");
            $this->trimLogs($row);

            return $row;
        });

        // The pull request can close between the check of EvaluatePush and this commit, after the scan of
        // ClosedPullRequests::markClosed(). The row is committed before this check, so one of the two flags it.
        if ($pullRequestId > 0 && ClosedPullRequests::isClosed($application->id, $pullRequestId)) {
            ClosedPullRequests::flagSkippedRows($application->id, $pullRequestId);
        }

        return $row->refresh();
    }

    /**
     * @param  array<string, mixed>|null  $triggerSet  null keeps the stored set (a failed evaluation)
     */
    public function storeTriggerSet(Application $application, ?ApplicationPreview $preview, ?array $triggerSet, string $evaluatedCommit, string $configFingerprint, ?string $lastError = null, bool $dryRun = false): void
    {
        $target = $preview ?? $application;
        $set = $triggerSet ?? ($target->trigger_set ?? []);
        if ($triggerSet !== null) {
            $set['evaluated_commit'] = $evaluatedCommit;
            $set['config_fingerprint'] = $configFingerprint;
        }
        $set['evaluated_at'] = Carbon::now()->toIso8601String();
        $set['last_error'] = $lastError;
        $set['last_error_dry_run'] = $lastError !== null && $dryRun;

        $target->forceFill(['trigger_set' => $set])->saveQuietly();
    }

    /**
     * The base moves to the deployed commit once every destination of the deployment finished.
     *
     * @param  bool  $everyDestinationQueued  for a parent deployment: every additional destination accepted its deployment
     */
    public function recordSuccessfulDeployment(ApplicationDeploymentQueue $deployment, bool $everyDestinationQueued = true): void
    {
        $isChild = filled($deployment->parent_deployment_uuid);
        $parentUuid = $isChild ? $deployment->parent_deployment_uuid : $deployment->deployment_uuid;
        // A child can finish before its parent queued every destination, so children wait for the parent's marker.
        $marker = "deploy-triggers:destinations-queued:{$parentUuid}";
        if ($isChild ? ! Cache::has($marker) : ! $everyDestinationQueued) {
            return;
        }
        if (! $isChild) {
            Cache::put($marker, true, now()->addDay());
        }

        $group = ApplicationDeploymentQueue::query()
            ->where(fn ($query) => $query->where('deployment_uuid', $parentUuid)->orWhere('parent_deployment_uuid', $parentUuid))
            ->get(['id', 'status', 'commit', 'restart_only', 'only_this_server', 'pull_request_id', 'application_id', 'deployment_uuid']);
        $parent = $group->firstWhere('deployment_uuid', $parentUuid) ?? $deployment;

        if ($parent->restart_only || ! Sha::isValid($parent->commit)
            || $group->contains(fn (ApplicationDeploymentQueue $row): bool => $row->status !== ApplicationDeploymentStatus::FINISHED->value)) {
            return;
        }

        $application = Application::query()->withoutGlobalScopes()->find($parent->application_id);
        // A redeploy of one destination leaves the other destinations on their older commit.
        if (! $application || ($parent->only_this_server && $application->additional_servers()->exists())) {
            return;
        }

        DB::transaction(function () use ($parent): void {
            $target = (int) $parent->pull_request_id === 0
                ? Application::query()->withoutGlobalScopes()->whereKey($parent->application_id)->lockForUpdate()->first()
                : ApplicationPreview::query()->where('application_id', $parent->application_id)->where('pull_request_id', $parent->pull_request_id)->lockForUpdate()->first();

            // A newer deployment that finished first owns the base: a late completion must not move it back.
            if (! $target || $this->hasNewerFinishedDeployment($parent)) {
                return;
            }

            $target->forceFill(['trigger_base_commit' => $parent->commit])->saveQuietly();
        });
    }

    private function hasNewerFinishedDeployment(ApplicationDeploymentQueue $parent): bool
    {
        return ApplicationDeploymentQueue::query()
            ->where('application_id', $parent->application_id)
            ->where('pull_request_id', $parent->pull_request_id)
            ->where('id', '>', $parent->id)
            ->whereNull('parent_deployment_uuid')
            ->where('status', ApplicationDeploymentStatus::FINISHED->value)
            ->where(fn ($query) => $query->where('restart_only', false)->orWhereNull('restart_only'))
            ->exists();
    }

    private function advanceBase(Application|ApplicationPreview $target, ?string $readBase, string $after): void
    {
        $locked = $target::query()->withoutGlobalScopes()->whereKey($target->getKey())->lockForUpdate()->first();
        if (! $locked || $locked->trigger_base_commit !== $readBase) {
            return;
        }

        $locked->forceFill(['trigger_base_commit' => $after])->saveQuietly();
        $target->setRawAttributes($locked->getAttributes(), sync: true);
    }

    private function newSkippedRow(Application $application, int $pullRequestId, string $after, ?string $gitType): ApplicationDeploymentQueue
    {
        $uuid = new_public_id();
        $server = $application->destination?->server;

        return ApplicationDeploymentQueue::create([
            'application_id' => $application->id,
            'application_name' => $application->name,
            'deployment_uuid' => $uuid,
            'deployment_url' => parse_url($application->link()."/deployment/{$uuid}", PHP_URL_PATH),
            'pull_request_id' => $pullRequestId,
            'server_id' => $server?->id,
            'server_name' => $server?->name,
            'destination_id' => $application->destination?->id,
            'status' => ApplicationDeploymentStatus::SKIPPED->value,
            'is_webhook' => true,
            'commit' => $after,
            'git_type' => $gitType,
        ]);
    }

    private function trimLogs(Model $row): void
    {
        $logs = json_decode((string) $row->logs, true);
        if (! is_array($logs) || count($logs) <= self::SKIPPED_LOG_LIMIT) {
            return;
        }

        $kept = array_values(array_slice($logs, -self::SKIPPED_LOG_LIMIT));
        foreach ($kept as $index => $entry) {
            $kept[$index]['order'] = $index + 1;
        }
        ApplicationDeploymentQueue::query()->whereKey($row->getKey())->update(['logs' => json_encode($kept, JSON_THROW_ON_ERROR)]);
    }
}
