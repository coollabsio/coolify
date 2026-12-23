<?php

namespace App\Actions\Server\GithubRunners;

use App\Enums\GithubRunnerStatus;
use App\Models\Server;
use Illuminate\Database\Eloquent\Builder;

/**
 * The search and the status filter of the "Runner history" list of a server (Livewire\Server\GithubRunnerExecutions
 * and Web\Server\ServerGithubRunnersController). The caller authorizes `view` on the server.
 */
class ListGithubRunnerExecutions
{
    public const DEFAULT_PER_PAGE = 25;

    public const MAX_PER_PAGE = 100;

    /** @var array<string, array<int, GithubRunnerStatus>> */
    public const STATUS_FILTERS = [
        'active' => [GithubRunnerStatus::Queued, GithubRunnerStatus::Provisioning, GithubRunnerStatus::Idle, GithubRunnerStatus::Running],
        'completed' => [GithubRunnerStatus::Completed],
        'failed' => [GithubRunnerStatus::Failed, GithubRunnerStatus::TimedOut],
        'cancelled' => [GithubRunnerStatus::Cancelled],
    ];

    /**
     * An unknown status filter shows every status.
     */
    public static function status(mixed $status): string
    {
        return is_string($status) && array_key_exists($status, self::STATUS_FILTERS) ? $status : 'all';
    }

    public static function perPage(mixed $perPage): int
    {
        return max(1, min(self::MAX_PER_PAGE, (int) $perPage));
    }

    public static function isFiltered(string $search, string $status): bool
    {
        return trim($search) !== '' || $status !== 'all';
    }

    /**
     * The runners that match the search (repository, workflow, or job name) and the status filter, newest first.
     */
    public static function query(Server $server, string $search, string $status): Builder
    {
        $search = trim($search);
        $pattern = '%'.addcslashes(mb_strtolower($search), '%_\\').'%';
        $statuses = self::STATUS_FILTERS[$status] ?? null;

        return CancelGithubRunnerExecution::query($server)
            ->when($statuses, fn (Builder $query) => $query->whereIn('status', $statuses))
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $query) => $query
                ->whereRaw("LOWER(repository_full_name) LIKE ? ESCAPE '\\'", [$pattern])
                ->orWhereRaw("LOWER(workflow_name) LIKE ? ESCAPE '\\'", [$pattern])
                ->orWhereRaw("LOWER(job_name) LIKE ? ESCAPE '\\'", [$pattern])))
            ->latest('id');
    }
}
