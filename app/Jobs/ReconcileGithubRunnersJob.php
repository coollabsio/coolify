<?php

namespace App\Jobs;

use App\Enums\GithubRunnerStatus;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\Server;
use App\Services\GithubRunner\GithubRunnerContainer;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeUnique;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Collection;

/**
 * Compares runner executions with the runner containers on each runner server. It cleans up
 * stopped and orphaned runners, applies the wait, idle, and job timeouts, and restarts
 * provisioning for queued executions whose dispatch was lost.
 *
 * The scheduled job (without a server) does not connect to a server. It queues one job for each
 * runner server, so a server that does not answer delays only its own runners.
 */
class ReconcileGithubRunnersJob implements ShouldBeUnique, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    public $tries = 1;

    public $timeout = 300;

    private const PROVISIONING_TIMEOUT_MINUTES = 20;

    private const DEFAULT_CAPACITY_WAIT_TIMEOUT_MINUTES = 60;

    /** Local wait for the container list: its remote limit of 20 s, the 5 s kill-after, and the SSH setup. */
    private const LIST_TIMEOUT_SECONDS = 30;

    /** Time for the removal of all orphaned runners of one run. The next run removes the ones that are left. */
    private const CLEANUP_DEADLINE_SECONDS = 60;

    /**
     * The server to reconcile, or null for the scheduled job of the instance. A normal property with a default,
     * so a job that was queued before this property existed unserializes with null.
     */
    public ?int $serverId = null;

    public function __construct(?int $serverId = null)
    {
        $this->serverId = $serverId;
        $this->onQueue('high');
    }

    /**
     * One lock for the scheduled job and one for each server, so a slow server does not collect a job every minute.
     */
    public function uniqueId(): string
    {
        return (string) $this->serverId;
    }

    public function uniqueFor(): int
    {
        return $this->timeout;
    }

    public function handle(): void
    {
        if ($this->serverId !== null) {
            $server = Server::query()->with('settings')->find($this->serverId);
            if ($server?->isFunctional()) {
                $this->reconcileServer($server);
            }

            return;
        }

        $this->serversToReconcile()
            ->with('settings')
            ->get()
            ->filter(fn (Server $server) => $server->isFunctional())
            ->each(fn (Server $server) => self::dispatch($server->id));

        $this->removeRunnersOfDeletedServers();
        $this->reconcileQueued();
    }

    /**
     * Servers with enabled runners or with executions that still occupy a runner. Disabling keeps
     * running jobs, so a disabled server is reconciled until its last runner is done. The server ids
     * come from one UNION: an OR of two EXISTS subqueries makes Postgres estimate a per-server scan
     * of the executions and spend most of the query time on JIT compilation.
     *
     * @return Builder<Server>
     */
    public function serversToReconcile(): Builder
    {
        return Server::query()->whereIn('id', GithubRunnerConfig::query()
            ->select('server_id')
            ->where('is_enabled', true)
            ->union(GithubRunnerExecution::query()
                ->select('server_id')
                ->whereIn('status', GithubRunnerStatus::occupying())));
    }

    /**
     * Removes executions that still occupy a runner of a deleted server (for example a server deleted
     * without model events), because they block deleting the GitHub App.
     */
    private function removeRunnersOfDeletedServers(): void
    {
        GithubRunnerExecution::deleteAndDeregister(
            GithubRunnerExecution::query()
                ->whereNull('server_id')
                ->whereIn('status', GithubRunnerStatus::occupying())
        );
    }

    private function reconcileServer(Server $server): void
    {
        // One attempt: the job runs again in a minute.
        $output = instant_remote_process([remoteCommandWithTimeout(GithubRunnerContainer::listCommand())], $server, false, timeout: self::LIST_TIMEOUT_SECONDS, maxAttempts: 1);
        if ($output === null) {
            return;
        }
        [$containers, $otherServerUuids] = $this->parseContainers($output, $server->uuid);

        $executions = GithubRunnerExecution::query()
            ->where('server_id', $server->id)
            ->whereIn('status', GithubRunnerStatus::occupying())
            ->with('config')
            ->get();

        foreach ($executions as $execution) {
            $failure = $this->failureFor($execution, $containers->get($execution->uuid, []));
            if ($failure) {
                $execution->finish(...$failure);
                CleanupGithubRunnerJob::dispatch($execution->id);
            }
        }

        // The removals share one deadline, so the number of orphaned runners does not change how long the job can take.
        $deadline = now()->getTimestamp() + self::CLEANUP_DEADLINE_SECONDS;
        foreach ($this->orphanUuids($containers->keys()->diff($executions->pluck('uuid'))->diff($otherServerUuids)) as $uuid) {
            $remaining = $deadline - now()->getTimestamp();
            if ($remaining < 1) {
                break;
            }
            instant_remote_process(GithubRunnerContainer::cleanupCommands($uuid), $server, false, timeout: $remaining, maxAttempts: 1);
        }

        // Servers validated before Coolify collected server details have no architecture, so their runners
        // would refuse each job that asks for one. Last, so a slow answer does not delay the cleanup.
        if ($server->architecture() === null) {
            $server->gatherServerMetadata();
        }
    }

    /**
     * Containers without an execution that occupies a runner. One host can be added as more than
     * one server, so the list of a host also has the runners of the other servers on it.
     *
     * @param  Collection<int, string>  $uuids
     * @return Collection<int, string>
     */
    private function orphanUuids(Collection $uuids): Collection
    {
        if ($uuids->isEmpty()) {
            return $uuids;
        }

        $occupied = GithubRunnerExecution::query()
            ->whereIn('uuid', $uuids)
            ->whereIn('status', GithubRunnerStatus::occupying())
            ->pluck('uuid');

        return $uuids->diff($occupied);
    }

    /**
     * @param  array<string, string>  $containerStates  container name => state
     * @return array{0: GithubRunnerStatus, 1: string}|null
     */
    private function failureFor(GithubRunnerExecution $execution, array $containerStates): ?array
    {
        if ($execution->status === GithubRunnerStatus::Provisioning) {
            return $execution->updated_at->lt(now()->subMinutes(self::PROVISIONING_TIMEOUT_MINUTES))
                ? [GithubRunnerStatus::Failed, 'Provisioning did not finish in '.self::PROVISIONING_TIMEOUT_MINUTES.' minutes.']
                : null;
        }

        $state = $containerStates[GithubRunnerContainer::nameFor($execution->uuid)] ?? null;
        if (! in_array($state, ['running', 'restarting', 'paused'], true)) {
            return [GithubRunnerStatus::Failed, 'The runner container stopped before GitHub reported a job result.'];
        }

        $config = $execution->config;
        if ($execution->status === GithubRunnerStatus::Idle && $config
            && ($execution->ready_at ?? $execution->updated_at)->lt(now()->subMinutes($config->idle_timeout))) {
            return [GithubRunnerStatus::Cancelled, "No job was assigned to the runner within {$config->idle_timeout} minutes."];
        }

        if ($execution->status === GithubRunnerStatus::Running && $config
            && ($execution->started_at ?? $execution->updated_at)->lt(now()->subMinutes($config->job_timeout))) {
            return [GithubRunnerStatus::TimedOut, "The job ran longer than {$config->job_timeout} minutes."];
        }

        return null;
    }

    /**
     * Also returns the execution uuids of runners that another server started. Another Coolify
     * instance that uses the same host has its own server uuid and its own database, so only that
     * server may remove them. Runners without a server label are older than the label.
     *
     * @return array{0: Collection<string, array<string, string>>, 1: Collection<int, string>} [execution uuid => [container name => state], execution uuids of other servers]
     */
    private function parseContainers(string $output, string $serverUuid): array
    {
        $containers = collect();
        $otherServerUuids = collect();
        foreach (preg_split('/\R/', trim($output)) as $line) {
            $parts = preg_split('/\s+/', trim($line));
            if (! in_array(count($parts), [3, 4], true) || ! preg_match('/\A[a-z0-9]+\z/', $parts[0])) {
                continue;
            }
            [$uuid, $name, $state] = $parts;
            $containers->put($uuid, [...$containers->get($uuid, []), $name => $state]);
            if (isset($parts[3]) && $parts[3] !== $serverUuid) {
                $otherServerUuids->push($uuid);
            }
        }

        return [$containers, $otherServerUuids->unique()->values()];
    }

    private function reconcileQueued(): void
    {
        $queued = GithubRunnerExecution::query()
            ->where('status', GithubRunnerStatus::Queued)
            ->get()
            ->groupBy('github_app_id');

        foreach ($queued as $githubAppId => $executions) {
            // Disabled configurations count too: disabling pauses admission, it does not drop the queue.
            $timeout = (int) (GithubRunnerConfig::query()
                ->where('github_app_id', $githubAppId)
                ->max('capacity_wait_timeout') ?? self::DEFAULT_CAPACITY_WAIT_TIMEOUT_MINUTES);

            foreach ($executions as $execution) {
                if (($execution->queued_at ?? $execution->created_at)->lt(now()->subMinutes($timeout))) {
                    $execution->finish(GithubRunnerStatus::TimedOut, "No runner server had free capacity within {$timeout} minutes.");
                }
            }

            ProvisionGithubRunnerJob::dispatchQueued($githubAppId);
        }
    }
}
