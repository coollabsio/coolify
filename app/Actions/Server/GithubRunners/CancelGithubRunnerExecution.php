<?php

namespace App\Actions\Server\GithubRunners;

use App\Enums\GithubRunnerStatus;
use App\Jobs\CleanupGithubRunnerJob;
use App\Models\GithubRunnerExecution;
use App\Models\Server;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Cancels a runner of the "Recent runners" list of a server (Livewire\Server\GithubRunnerExecutions::cancel() and
 * Web\Server\ServerGithubRunnersController::cancel()). The caller authorizes `update` on the server.
 */
class CancelGithubRunnerExecution
{
    use AsAction;

    /**
     * @return bool false when the runner had finished already
     *
     * @throws ModelNotFoundException when the runner is not in the list of the server
     */
    public function handle(Server $server, int $executionId): bool
    {
        $execution = self::query($server)->whereKey($executionId)->firstOrFail();
        if (! $execution->isActive()) {
            return false;
        }
        $hadServer = $execution->server_id !== null;
        $execution->finish(GithubRunnerStatus::Cancelled, 'Cancelled by a user.');
        if ($hadServer) {
            CleanupGithubRunnerJob::dispatch($execution->id);
        }

        return true;
    }

    /**
     * Runners of this server, plus queued jobs of its GitHub App that wait for free capacity.
     */
    public static function query(Server $server): Builder
    {
        $githubAppId = $server->githubRunnerConfig()->value('github_app_id');

        return GithubRunnerExecution::query()->where(function (Builder $query) use ($server, $githubAppId) {
            $query->where('server_id', $server->id);
            if ($githubAppId) {
                $query->orWhere(fn (Builder $queued) => $queued
                    ->whereNull('server_id')
                    ->where('status', GithubRunnerStatus::Queued)
                    ->where('github_app_id', $githubAppId));
            }
        });
    }
}
