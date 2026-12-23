<?php

namespace App\Actions\Server\GithubRunners;

use App\Enums\GithubRunnerStatus;
use App\Jobs\CleanupGithubRunnerJob;
use App\Jobs\ProvisionGithubRunnerJob;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\Server;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Starts or stops taking workflow jobs on a server that has a runner configuration ("Enable runners" / "Disable
 * runners" of Livewire\Server\GithubRunners and Web\Server\ServerGithubRunnersController). Disabling removes the
 * idle runners so that GitHub cannot give them new jobs; running jobs continue until they finish. The caller
 * authorizes `update` on the server; enabling authorizes `update` on the GitHub App here.
 */
class ToggleGithubRunners
{
    use AsAction;

    /**
     * @param  (\Closure(string): mixed)|null  $onWarning  Gets each warning before the change (then it is not returned), so
     *                                                     it also shows when the change fails.
     * @return array{message: string, warnings: list<string>}
     */
    public function handle(Server $server, GithubRunnerConfig $config, ?\Closure $onWarning = null): array
    {
        if ($config->is_enabled) {
            $config->update(['is_enabled' => false]);
            auditLog('ui.server.github_runners.disabled', SaveGithubRunnerConfig::auditContext($server));
            $config->executions()->where('status', GithubRunnerStatus::Idle)->get()
                ->each(function (GithubRunnerExecution $execution) {
                    $execution->finish(GithubRunnerStatus::Cancelled, 'Runners were disabled on this server.');
                    CleanupGithubRunnerJob::dispatch($execution->id);
                });

            return ['message' => 'GitHub runners disabled. Running jobs continue until they finish.', 'warnings' => []];
        }

        if (! $server->canBuildApplications()) {
            throw new \RuntimeException(SaveGithubRunnerConfig::NEEDS_BUILD_ROLE_MESSAGE);
        }
        Gate::authorize('update', $config->githubApp);
        $warnings = SaveGithubRunnerConfig::prepareRunnerGroup($config->githubApp);
        if ($onWarning !== null) {
            array_map($onWarning, $warnings);
            $warnings = [];
        }
        $config->update(['is_enabled' => true]);
        auditLog('ui.server.github_runners.enabled', SaveGithubRunnerConfig::auditContext($server));
        ProvisionGithubRunnerJob::dispatchQueued($config->github_app_id);

        return ['message' => 'GitHub runners enabled.', 'warnings' => $warnings];
    }
}
