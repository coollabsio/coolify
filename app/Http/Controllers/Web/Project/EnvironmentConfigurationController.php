<?php

namespace App\Http\Controllers\Web\Project;

use App\Enums\ConfigRevisionStatus;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Jobs\PlanEnvironmentConfigJob;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\Project;
use App\Services\ProjectConfig\ConfigLinks;
use App\Services\ProjectConfig\ConfigPlan;
use App\Services\ProjectConfig\ConfigPlanView;
use App\Services\ProjectConfig\EnvironmentConfigurationPage;
use App\Support\ProjectBreadcrumbs;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The Svelte (Inertia) version of the "Config as code" page of an environment (Livewire\Project\EnvironmentConfiguration).
 * Both use EnvironmentConfigurationPage. Each Livewire action is a JSON endpoint with the same authorization: `view` on
 * the environment, then a team admin of its team for the link actions, `update` for a retry, and `delete` (with the
 * password) for an approval. A refused authorization is 403; other failures are an error toast, like handleError().
 */
class EnvironmentConfigurationController extends Controller
{
    use ToastsHandledErrors;

    /**
     * Same lookup as the Livewire mount(): a project of the current team (SwitchToResourceTeam has switched to the team
     * of the project when the user is a member of it) and its environment, else 404; then `viewConfiguration` on the environment.
     */
    public function show(Request $request, string $project_uuid, string $environment_uuid): Response
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->firstOrFail();
        $environment = $project->environments()->where('uuid', $environment_uuid)->firstOrFail();
        $this->authorize('viewConfiguration', $environment);

        return $this->page($request, $project, $environment);
    }

    /** Export (downloadExport()): the coolify.json file with the current settings, for a team admin. */
    public function export(Request $request, string $project_uuid, string $environment_uuid): StreamedResponse
    {
        $environment = $this->find($request, $project_uuid, $environment_uuid);
        $this->authorizeTeamAdmin($environment);
        $file = EnvironmentConfigurationPage::exportFile($environment);

        return response()->streamDownload(fn () => print ($file), 'coolify.json', ['Content-Type' => 'application/json']);
    }

    /**
     * Show plan of the "Connect repository" dialog (previewConnect()). A validation error or a file that cannot be
     * read is the `error` of the answer.
     *
     * @return JsonResponse {plan: {commit: ?string, errors: list<array{path: string, message: string}>, groups: list<array<string, mixed>>}|null, error: ?string}
     */
    public function previewConnect(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $environment = $this->find($request, $project_uuid, $environment_uuid);
        $this->authorizeTeamAdmin($environment);

        return $this->planAnswer(function () use ($request, $environment): array {
            return EnvironmentConfigurationPage::previewConnect($environment, $request->user(), EnvironmentConfigurationPage::connectData($environment, $this->connectInput($request)));
        });
    }

    /** Connect (connect()): saves the link and plans the file. */
    public function connect(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $environment = $this->find($request, $project_uuid, $environment_uuid);
        $this->authorizeTeamAdmin($environment);

        return $this->run(function () use ($request, $environment): string {
            $link = app(ConfigLinks::class)->create($request->user(), (int) $environment->project->team_id, EnvironmentConfigurationPage::connectData($environment, $this->connectInput($request)));
            PlanEnvironmentConfigJob::dispatch($link, 'link');

            return 'Connected. Coolify reads the file now.';
        });
    }

    /**
     * Show plan of the "Change server" dialog (previewServerChange()).
     *
     * @return JsonResponse {plan: {errors: list<array{path: string, message: string}>, warnings: list<string>, groups: list<array<string, mixed>>}|null, error: ?string}
     */
    public function previewServer(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [$environment, $link] = $this->findLinkForAdmin($request, $project_uuid, $environment_uuid);

        return $this->planAnswer(fn (): array => app(ConfigLinks::class)->previewServerChange($link, $request->user(), EnvironmentConfigurationPage::serverData($environment, $request->string('destination_uuid')->toString() ?: null)));
    }

    /**
     * Change server (changeServer()). `latestRevision` is the newest revision before the change: the page polls until
     * a newer one exists, also when the page did not show the newest one yet.
     */
    public function changeServer(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [$environment, $link] = $this->findLinkForAdmin($request, $project_uuid, $environment_uuid);

        $latestRevision = $link->revisions()->latest('id')->value('uuid');
        $answer = $this->run(function () use ($request, $environment, $link): string {
            app(ConfigLinks::class)->changeServer($link, $request->user(), EnvironmentConfigurationPage::serverData($environment, $request->string('destination_uuid')->toString() ?: null));

            return 'Server changed. Coolify plans the file again. Resources that move wait for approval.';
        });

        return $answer->setData([...$answer->getData(true), 'latestRevision' => $latestRevision]);
    }

    /** Apply safe changes automatically (setAutoApply()). */
    public function autoApply(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [, $link] = $this->findLinkForAdmin($request, $project_uuid, $environment_uuid);

        return $this->run(function () use ($request, $link): ?string {
            app(ConfigLinks::class)->setAutoApply($link, $request->user(), $request->boolean('auto_apply'));

            return null;
        });
    }

    /** Disconnect (disconnect(), the ModalConfirmation contract). */
    public function disconnect(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [, $link] = $this->findLinkForAdmin($request, $project_uuid, $environment_uuid);

        return $this->run(function () use ($request, $link): string {
            app(ConfigLinks::class)->disconnect($link, $request->user());

            return 'Disconnected. The resources stay and can be edited in Coolify.';
        });
    }

    /** Pause sync (suspend()). */
    public function suspend(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [, $link] = $this->findLinkForAdmin($request, $project_uuid, $environment_uuid);

        return $this->run(function () use ($request, $link): string {
            app(ConfigLinks::class)->suspend($link, $request->user());

            return 'Link suspended. Settings can be edited in Coolify again.';
        });
    }

    /**
     * Resume sync (previewResume()): the plan of the latest file, not stored.
     *
     * @return JsonResponse {groups: list<array<string, mixed>>}
     */
    public function previewResume(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [, $link] = $this->findLinkForAdmin($request, $project_uuid, $environment_uuid);
        try {
            $plan = app(ConfigLinks::class)->resume($link, $request->user(), false);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
        $changes = $plan instanceof ConfigPlan ? ($plan->toArray()['changes'] ?? []) : [];

        return response()->json(['groups' => ConfigPlanView::groups($changes)]);
    }

    /** Resume and apply (confirmResume()). */
    public function resume(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [, $link] = $this->findLinkForAdmin($request, $project_uuid, $environment_uuid);

        return $this->run(function () use ($request, $link): string {
            app(ConfigLinks::class)->resume($link, $request->user(), true);

            return 'Link resumed. coolify.json manages this environment again.';
        });
    }

    /**
     * Approve and apply (approve(), the ModalConfirmation contract): `delete` on the environment and the password.
     * `delete_data` lists the removed resources whose data the approval deletes.
     */
    public function approve(Request $request, string $project_uuid, string $environment_uuid, string $revision_uuid): JsonResponse
    {
        $environment = $this->find($request, $project_uuid, $environment_uuid);
        $this->authorize('delete', $environment);
        ensurePasswordConfirmation($request->input('password'));
        $revision = EnvironmentConfigurationPage::revision($environment, $revision_uuid);
        $deleteData = array_values(array_filter((array) $request->input('delete_data', []), 'is_string'));

        $error = EnvironmentConfigurationPage::approve($revision, $request->user(), $deleteData);
        if ($error !== null) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($error)]]);
        }

        return $this->toast('Plan approved. Coolify applies it now.');
    }

    /** Release (release()): marks a revision that is stuck in applying as failed. */
    public function release(Request $request, string $project_uuid, string $environment_uuid, string $revision_uuid): JsonResponse
    {
        [$environment] = $this->findLinkForAdmin($request, $project_uuid, $environment_uuid);
        $revision = EnvironmentConfigurationPage::revision($environment, $revision_uuid);

        return $this->run(function () use ($request, $revision): ?string {
            app(ConfigLinks::class)->release($revision, $request->user());

            return null;
        });
    }

    /** Retry / Try again (retry()): `update` on the environment. */
    public function retry(Request $request, string $project_uuid, string $environment_uuid, string $revision_uuid): JsonResponse
    {
        $environment = $this->find($request, $project_uuid, $environment_uuid);
        $this->authorize('update', $environment);
        $revision = EnvironmentConfigurationPage::revision($environment, $revision_uuid);

        return $this->run(function () use ($request, $revision): string {
            app(ConfigLinks::class)->retry($revision, $request->user());

            return 'Coolify plans the file again.';
        });
    }

    /**
     * The environment of the page, in the teams of the user (404 for another team), not in the session team: like the
     * Livewire component, the page keeps the environment that it opened after a team switch in another tab. Then `view`.
     */
    private function find(Request $request, string $projectUuid, string $environmentUuid): Environment
    {
        $project = Project::query()
            ->whereIn('team_id', $request->user()->teams()->pluck('teams.id'))
            ->where('uuid', $projectUuid)
            ->firstOrFail();
        $environment = $project->environments()->where('uuid', $environmentUuid)->firstOrFail();
        $this->authorize('view', $environment);

        return $environment;
    }

    /**
     * The environment and its link, for a team admin of the environment's team (403), else 404 without a link.
     *
     * @return array{0: Environment, 1: EnvironmentConfigLink}
     */
    private function findLinkForAdmin(Request $request, string $projectUuid, string $environmentUuid): array
    {
        $environment = $this->find($request, $projectUuid, $environmentUuid);
        $this->authorizeTeamAdmin($environment);

        return [$environment, EnvironmentConfigurationPage::link($environment) ?? abort(404)];
    }

    private function authorizeTeamAdmin(Environment $environment): void
    {
        abort_unless(auth()->user()->isAdminOfTeam((int) $environment->project->team_id), 403, 'Only a team admin can do this.');
    }

    /**
     * @return array{source_type: ?string, source_uuid: ?string, repository: ?string, branch: ?string, file_path: ?string, destination_uuid: ?string}
     */
    private function connectInput(Request $request): array
    {
        $string = fn (string $key): ?string => is_scalar($request->input($key)) ? (string) $request->input($key) : null;

        return [
            'source_type' => $string('source_type'),
            'source_uuid' => $string('source_uuid'),
            'repository' => $string('repository'),
            'branch' => $string('branch'),
            'file_path' => $string('file_path'),
            'destination_uuid' => $string('destination_uuid'),
        ];
    }

    /**
     * Runs an action and answers with its success toast (none for a null message), or with the error toast of
     * handleError().
     *
     * @param  callable(): ?string  $action
     */
    private function run(callable $action): JsonResponse
    {
        try {
            $message = $action();
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $message === null ? response()->json([]) : $this->toast($message);
    }

    /**
     * A plan preview: the plan with its change groups (values shown, as for a team admin), or the error.
     *
     * @param  callable(): array{plan: ?array<string, mixed>, error: ?string}  $preview
     */
    private function planAnswer(callable $preview): JsonResponse
    {
        try {
            ['plan' => $plan, 'error' => $error] = $preview();
        } catch (ValidationException $e) {
            return response()->json(['plan' => null, 'error' => collect($e->errors())->flatten()->first()]);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json([
            'plan' => $plan === null ? null : [
                'commit' => isset($plan['commit']) ? substr((string) $plan['commit'], 0, 7) : null,
                'errors' => array_values($plan['errors'] ?? []),
                'warnings' => array_values($plan['warnings'] ?? []),
                'groups' => ConfigPlanView::groups($plan['changes'] ?? []),
            ],
            'error' => $error,
        ]);
    }

    private function toast(string $message): JsonResponse
    {
        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => e($message)]]);
    }

    private function errorToast(\Throwable $e): JsonResponse
    {
        return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $this->handledErrorMessage($e)]]);
    }

    private function page(Request $request, Project $project, Environment $environment): Response
    {
        $user = $request->user();
        $state = EnvironmentConfigurationPage::state($environment, $user);
        $link = $state['link'];
        $isTeamAdmin = $state['isTeamAdmin'];
        $groups = fn (array $changes): array => ConfigPlanView::groups($isTeamAdmin ? $changes : ConfigPlanView::withoutValues(['changes' => $changes])['changes']);
        $parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid];
        $url = fn (string $name, array $extra = []): string => route("project.environment.configuration.{$name}", [...$parameters, ...$extra], absolute: false);
        $canUpdate = $user->can('update', $environment);
        $latest = $state['latest'];
        $waiting = $state['waiting'];

        return Inertia::render('Project/EnvironmentConfiguration', [
            'title' => str($environment->name)->limit(10).' > Config as code | Coolify',
            'environment' => ['uuid' => $environment->uuid, 'name' => $environment->name],
            'link' => $link === null ? null : [
                'isGit' => $link->isGit(),
                'isSuspended' => $link->isSuspended(),
                'repository' => $link->repository,
                'branch' => $link->branch,
                'filePath' => $link->file_path,
                'server' => $link->readServer ? [
                    'name' => $link->readServer->name,
                    'network' => $link->destination && $link->readServer->destinations()->count() > 1 ? $link->destination->network : null,
                ] : null,
                'lastApplied' => $link->lastAppliedRevision ? [
                    'commit' => substr((string) $link->lastAppliedRevision->commit_sha, 0, 7) ?: 'from the API',
                    'ago' => $link->lastAppliedRevision->applied_at?->diffForHumans(),
                ] : null,
                'autoApply' => (bool) $link->auto_apply,
            ],
            'status' => $state['status'],
            'polls' => EnvironmentConfigurationPage::polls($link, $state['status']),
            'latest' => $latest === null ? null : [
                'uuid' => $latest->uuid,
                'error' => $latest->error,
                'canRetry' => $latest->file_contents !== null,
                'missingRequired' => (object) ($latest->plan['missing_required'] ?? []),
                'warnings' => array_values(array_map(fn ($warning): string => str_replace(' is not managed by coolify.json.', '', (string) $warning), $latest->plan['warnings'] ?? [])),
            ],
            'waiting' => $waiting === null ? null : [
                'uuid' => $waiting->uuid,
                'commit' => $waiting->commit_sha ? substr($waiting->commit_sha, 0, 7) : null,
                'changeCount' => count($waiting->plan['changes'] ?? []),
                'groups' => $groups($waiting->plan['changes'] ?? []),
            ],
            'revisions' => $state['revisions']->map(fn (EnvironmentConfigRevision $revision): array => [
                'uuid' => $revision->uuid,
                'status' => $revision->status->value,
                'statusLabel' => ucfirst(str_replace('_', ' ', $revision->status->value)),
                'statusType' => match ($revision->status) {
                    ConfigRevisionStatus::Applied => 'success',
                    ConfigRevisionStatus::Failed => 'error',
                    ConfigRevisionStatus::WaitingApproval => 'warning',
                    default => 'neutral',
                },
                'pulse' => in_array($revision->status, [ConfigRevisionStatus::Applying, ConfigRevisionStatus::Planned], true),
                'commit' => $revision->commit_sha ? substr($revision->commit_sha, 0, 7) : null,
                'changeCount' => count($revision->plan['changes'] ?? []),
                'trigger' => ['api' => 'API', 'push' => 'Push', 'link' => 'Link', 'retry' => 'Retry'][$revision->trigger] ?? $revision->trigger,
                'createdAt' => (string) $revision->created_at,
                'createdAgo' => $revision->created_at?->diffForHumans(),
                'error' => $revision->error,
                'groups' => $groups($revision->plan['changes'] ?? []),
                'canRelease' => $revision->status === ConfigRevisionStatus::Applying && $isTeamAdmin,
                'canRetry' => $revision->status === ConfigRevisionStatus::Failed && $revision->file_contents !== null && $canUpdate,
            ])->values()->all(),
            'isTeamAdmin' => $isTeamAdmin,
            'canApprove' => $state['canApprove'],
            'webhook' => $state['webhook'],
            'connectServers' => $state['connectServers'],
            'connectSources' => (object) $state['connectSources'],
            'urls' => [
                'export' => $url('export'),
                'previewConnect' => $url('connect.preview'),
                'connect' => $url('connect'),
                'previewServer' => $url('server.preview'),
                'changeServer' => $url('server'),
                'autoApply' => $url('auto-apply'),
                'disconnect' => $url('disconnect'),
                'suspend' => $url('suspend'),
                'previewResume' => $url('resume.preview'),
                'resume' => $url('resume'),
                'approve' => $url('approve', ['revision_uuid' => '__revision__']),
                'release' => $url('release', ['revision_uuid' => '__revision__']),
                'retry' => $url('retry', ['revision_uuid' => '__revision__']),
            ],
            'breadcrumbs' => ProjectBreadcrumbs::forEnvironment($project, $environment),
        ]);
    }
}
