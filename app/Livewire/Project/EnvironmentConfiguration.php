<?php

namespace App\Livewire\Project;

use App\Jobs\PlanEnvironmentConfigJob;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\Project;
use App\Services\ProjectConfig\ConfigLinks;
use App\Services\ProjectConfig\ConfigPlan;
use App\Services\ProjectConfig\EnvironmentConfigurationPage;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The coolify.json state of one environment: link, revisions, plan, approval, suspend, export. The logic is in
 * EnvironmentConfigurationPage, which the Svelte version (Web\Project\EnvironmentConfigurationController) also uses.
 */
class EnvironmentConfiguration extends Component
{
    use AuthorizesRequests;

    public Project $project;

    #[Locked]
    public int $environmentId;

    /** @var list<string> keys of removed resources whose data the approval deletes */
    public array $deleteData = [];

    public ?array $resumePlan = null;

    public bool $resumeModalOpen = false;

    public bool $autoApply = true;

    /** After a server change of a Git link, the latest revision id before the change. The page polls until a newer revision exists. */
    #[Locked]
    public ?int $awaitingPlanAfter = null;

    public string $connectSourceType = 'public';

    public ?string $connectSourceUuid = null;

    public string $connectRepository = '';

    public string $connectBranch = 'main';

    public string $connectFilePath = 'coolify.json';

    /** The destination uuid. The form lists destinations, so a server with several networks needs no second field. */
    public ?string $connectDestinationUuid = null;

    /** The destination uuid of the server that the link should use. */
    public ?string $serverDestinationUuid = null;

    #[Locked]
    public ?array $serverPlan = null;

    #[Locked]
    public ?string $serverError = null;

    #[Locked]
    public ?array $connectPlan = null;

    #[Locked]
    public ?string $connectError = null;

    public function mount(string $project_uuid, string $environment_uuid): void
    {
        $this->project = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->firstOrFail();
        $environment = $this->project->environments()->where('uuid', $environment_uuid)->firstOrFail();
        $this->authorize('viewConfiguration', $environment);
        $this->environmentId = $environment->id;
        $this->autoApply = (bool) ($this->link()?->auto_apply ?? true);
    }

    public function saveAutoApply(): void
    {
        $this->setAutoApply($this->autoApply);
        $this->autoApply = (bool) ($this->link()?->auto_apply ?? true);
    }

    private function environment(): Environment
    {
        return Environment::query()->findOrFail($this->environmentId);
    }

    private function link(): ?EnvironmentConfigLink
    {
        return EnvironmentConfigLink::query()->where('environment_id', $this->environmentId)->first();
    }

    private function revision(string $uuid): EnvironmentConfigRevision
    {
        return EnvironmentConfigurationPage::revision($this->environment(), $uuid);
    }

    private function authorizeTeamAdmin(EnvironmentConfigLink $link): void
    {
        abort_unless(auth()->user()->isAdminOfTeam($link->teamId()), 403, 'Only a team admin can do this.');
    }

    public function approve(string $revisionUuid, string $password = ''): mixed
    {
        try {
            $this->authorize('delete', $this->environment());
            if (! verifyPasswordConfirmation($password, $this)) {
                return 'The provided password is incorrect.';
            }
            $error = EnvironmentConfigurationPage::approve($this->revision($revisionUuid), auth()->user(), $this->deleteData);
            if ($error !== null) {
                $this->dispatch('error', $error);

                return false;
            }
            $this->deleteData = [];
            $this->dispatch('success', 'Plan approved. Coolify applies it now.');

            return true;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * @return array{project: string, environment: string, mode: string, repository: string, branch: string, file_path: string, source_type: string, source_uuid: ?string, server_uuid: string, destination_uuid: string}
     */
    private function connectData(): array
    {
        return EnvironmentConfigurationPage::connectData($this->environment(), [
            'repository' => $this->connectRepository,
            'branch' => $this->connectBranch,
            'file_path' => $this->connectFilePath,
            'source_type' => $this->connectSourceType,
            'source_uuid' => $this->connectSourceUuid,
            'destination_uuid' => $this->connectDestinationUuid,
        ]);
    }

    public function previewConnect(): void
    {
        $this->connectPlan = null;
        $this->connectError = null;
        try {
            $environment = $this->environment();
            $teamId = (int) $environment->project->team_id;
            $this->authorizeTeamAdminOf($teamId);
            ['plan' => $this->connectPlan, 'error' => $this->connectError] = EnvironmentConfigurationPage::previewConnect($environment, auth()->user(), $this->connectData());
        } catch (ValidationException $e) {
            $this->connectError = collect($e->errors())->flatten()->first();
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function connect(): void
    {
        try {
            $environment = $this->environment();
            $teamId = (int) $environment->project->team_id;
            $this->authorizeTeamAdminOf($teamId);
            $link = app(ConfigLinks::class)->create(auth()->user(), $teamId, $this->connectData());
            PlanEnvironmentConfigJob::dispatch($link, 'link');
            $this->reset('connectPlan', 'connectError');
            $this->dispatch('close-modal');
            $this->dispatch('success', 'Connected. Coolify reads the file now.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    /**
     * @return array{server_uuid: string, destination_uuid: string}
     */
    private function serverData(): array
    {
        return EnvironmentConfigurationPage::serverData($this->environment(), $this->serverDestinationUuid, 'serverDestinationUuid');
    }

    public function previewServerChange(): void
    {
        $this->serverPlan = null;
        $this->serverError = null;
        try {
            $link = $this->link() ?? abort(404);
            ['plan' => $this->serverPlan, 'error' => $this->serverError] = app(ConfigLinks::class)->previewServerChange($link, auth()->user(), $this->serverData());
        } catch (ValidationException $e) {
            $this->serverError = collect($e->errors())->flatten()->first();
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function changeServer(): void
    {
        try {
            $link = $this->link() ?? abort(404);
            $latestId = (int) $link->revisions()->max('id');
            app(ConfigLinks::class)->changeServer($link, auth()->user(), $this->serverData());
            $this->awaitingPlanAfter = $link->isGit() ? $latestId : null;
            $this->reset('serverPlan', 'serverError', 'serverDestinationUuid');
            $this->dispatch('close-modal');
            $this->dispatch('success', 'Server changed. Coolify plans the file again. Resources that move wait for approval.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function disconnect(): void
    {
        try {
            $link = $this->link() ?? abort(404);
            app(ConfigLinks::class)->disconnect($link, auth()->user());
            $this->dispatch('success', 'Disconnected. The resources stay and can be edited in Coolify.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function setAutoApply(bool $autoApply): void
    {
        try {
            $link = $this->link() ?? abort(404);
            app(ConfigLinks::class)->setAutoApply($link, auth()->user(), $autoApply);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    private function authorizeTeamAdminOf(int $teamId): void
    {
        abort_unless(auth()->user()->isAdminOfTeam($teamId), 403, 'Only a team admin can do this.');
    }

    public function suspend(): void
    {
        try {
            $link = $this->link() ?? abort(404);
            $this->authorizeTeamAdmin($link);
            app(ConfigLinks::class)->suspend($link, auth()->user());
            $this->dispatch('success', 'Link suspended. Settings can be edited in Coolify again.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function previewResume(): void
    {
        try {
            $link = $this->link() ?? abort(404);
            $this->authorizeTeamAdmin($link);
            $plan = app(ConfigLinks::class)->resume($link, auth()->user(), false);
            $this->resumePlan = $plan instanceof ConfigPlan ? $plan->toArray() : ['changes' => []];
            $this->resumeModalOpen = true;
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function confirmResume(): void
    {
        try {
            $link = $this->link() ?? abort(404);
            $this->authorizeTeamAdmin($link);
            app(ConfigLinks::class)->resume($link, auth()->user(), true);
            $this->resumePlan = null;
            $this->resumeModalOpen = false;
            $this->dispatch('success', 'Link resumed. coolify.json manages this environment again.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function release(string $revisionUuid): void
    {
        try {
            $link = $this->link() ?? abort(404);
            $this->authorizeTeamAdmin($link);
            app(ConfigLinks::class)->release($this->revision($revisionUuid), auth()->user());
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function retry(string $revisionUuid): void
    {
        try {
            $this->authorize('update', $this->environment());
            app(ConfigLinks::class)->retry($this->revision($revisionUuid), auth()->user());
            $this->dispatch('success', 'Coolify plans the file again.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function downloadExport(): ?StreamedResponse
    {
        try {
            $environment = $this->environment();
            $this->authorize('view', $environment);
            // Commands and Compose files can hold credentials.
            $this->authorizeTeamAdminOf((int) $environment->project->team_id);
            $file = EnvironmentConfigurationPage::exportFile($environment);

            return response()->streamDownload(fn () => print ($file), 'coolify.json', ['Content-Type' => 'application/json']);
        } catch (\Throwable $e) {
            handleError($e, $this);

            return null;
        }
    }

    public function render()
    {
        $environment = $this->environment();
        $this->authorize('viewConfiguration', $environment);
        $state = EnvironmentConfigurationPage::state($environment, auth()->user());
        if ($this->awaitingPlanAfter !== null && ($state['revisions']->first()?->id ?? 0) > $this->awaitingPlanAfter) {
            $this->awaitingPlanAfter = null;
        }

        return view('livewire.project.environment-configuration', [
            'environment' => $environment,
            ...$state,
            'polls' => $this->awaitingPlanAfter !== null || EnvironmentConfigurationPage::polls($state['link'], $state['status']),
        ]);
    }
}
