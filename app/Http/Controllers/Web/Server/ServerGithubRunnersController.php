<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\GithubRunners\CancelGithubRunnerExecution;
use App\Actions\Server\GithubRunners\ListGithubRunnerExecutions;
use App\Actions\Server\GithubRunners\SaveGithubRunnerConfig;
use App\Actions\Server\GithubRunners\ToggleGithubRunners;
use App\Actions\Server\InstallSysbox;
use App\Enums\GithubRunnerDockerMode;
use App\Enums\GithubRunnerStatus;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Models\GithubApp;
use App\Models\GithubRunnerExecution;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "GitHub Runners" page of a server (Livewire\Server\GithubRunners with its
 * Livewire\Server\GithubRunnerExecutions list and Livewire\Server\SysboxStatus).
 */
class ServerGithubRunnersController extends Controller
{
    use AnswersWithServerPage;

    /** The filter and pager inputs of the runner history (executionPage()). */
    private const EXECUTION_INPUTS = ['search', 'status', 'page', 'perPage'];

    /**
     * @param  array<string, mixed>|null  $form  the form after a refused save (the Livewire properties); null: the saved values
     * @param  array<string, string>  $errors
     */
    public function show(Request $request, string $server_uuid, ?array $form = null, array $errors = []): Response|RedirectResponse
    {
        // Livewire mount(): a missing server, or one that the user cannot view, opens the server list; the
        // Coolify host has no runners.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (! $server || Gate::denies('view', $server)) {
            return redirect()->route('server.index');
        }
        if ($server->isLocalhost()) {
            return redirect()->route('server.show', ['server_uuid' => $server->uuid]);
        }
        $parameters = ['server_uuid' => $server->uuid];
        $config = $server->githubRunnerConfig()->first();
        $enabled = (bool) $config?->is_enabled;
        $canBuild = $server->canBuildApplications();

        $props = [
            'title' => Str::limit($server->name, 10).' > GitHub Runners | Coolify',
            ...ServerLayout::props($server, $request),
            'canUpdate' => Gate::allows('update', $server),
            'canBuild' => $canBuild,
            'isBuildServer' => $server->isBuildServer(),
            'enabled' => $enabled,
            'apps' => SaveGithubRunnerConfig::githubApps($server)
                ->map(fn (GithubApp $app): array => [
                    'value' => $app->id,
                    'label' => $app->name.' ('.$app->organization.')',
                    'missing' => $app->missingRunnerRequirements(),
                    // Livewire @can('view', $this->selectedApp): the links to the App.
                    'links' => Gate::allows('view', $app) ? [
                        'github' => getPermissionsPath($app),
                        'permissions' => route('source.github.permissions', ['github_app_uuid' => $app->uuid], absolute: false),
                    ] : null,
                ])->values()->all(),
            'form' => $form ?? SaveGithubRunnerConfig::values($server),
            'runnerImagePlaceholder' => (string) config('constants.github_runner.image'),
            'sysboxVersion' => (string) config('constants.github_runner.sysbox.version'),
            // Livewire GithubRunnerExecutions: the first page, in the page size of `runnersPerPage` in the URL.
            'executions' => $canBuild && $enabled ? $this->executionPage($server, ['perPage' => $request->query('runnersPerPage', ListGithubRunnerExecutions::DEFAULT_PER_PAGE)]) : null,
            'urls' => [
                'general' => route('server.show', $parameters, absolute: false),
                'save' => route('server.github-runners.save', $parameters, absolute: false),
                'toggle' => route('server.github-runners.toggle', $parameters, absolute: false),
                'executions' => route('server.github-runners.executions', $parameters, absolute: false),
                'cancel' => route('server.github-runners.cancel', $parameters, absolute: false),
                'sysbox' => route('server.github-runners.sysbox', $parameters, absolute: false),
                'sysboxInstall' => route('server.github-runners.sysbox.install', $parameters, absolute: false),
            ],
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/GithubRunners', $props);
    }

    /**
     * Livewire GithubRunners::submit(): validation errors show under the fields, other errors as a toast.
     */
    public function save(Request $request, string $server_uuid): Response|RedirectResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $input = collect(SaveGithubRunnerConfig::DEFAULTS)
            ->map(fn ($default, string $field) => is_scalar($request->input($field)) ? $request->input($field) : null)
            ->all();
        $page = fn (?array $form, array $errors = []) => $this->show($this->pageRequest($request, 'server.github-runners'), $server_uuid, $form, $errors);

        try {
            $warnings = $this->saveConfig($server, $input);
        } catch (AuthorizationException $e) {
            // Livewire authorizes the App outside its try block: a 403.
            throw $e;
        } catch (ValidationException $e) {
            return $page($input, collect($e->errors())->map(fn (array $messages): string => $messages[0])->all());
        } catch (\Throwable $e) {
            $this->flashToast('error', e($e->getMessage()));

            return $page($input);
        }
        // Livewire dispatches the warnings, then the success toast.
        Inertia::flash('toasts', [...$warnings, ['type' => 'success', 'title' => 'Success', 'description' => 'GitHub runner settings saved.']]);

        return $page(null);
    }

    /**
     * Livewire GithubRunners::toggleEnabled(): the first enable saves the default settings (submit()).
     */
    public function toggle(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $toasts = [];
        try {
            $config = $server->githubRunnerConfig()->first();
            if (! $config) {
                $toasts = $this->saveConfig($server, SaveGithubRunnerConfig::values($server));
                $toasts[] = ['type' => 'success', 'title' => 'Success', 'description' => 'GitHub runner settings saved.'];
            } else {
                $result = ToggleGithubRunners::run($server, $config);
                $toasts = [...$this->warningToasts($result['warnings']), ['type' => 'success', 'title' => 'Success', 'description' => e($result['message'])]];
            }
        } catch (\Throwable $e) {
            $toasts[] = ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())];
        }

        return response()->json(['toasts' => $toasts]);
    }

    /**
     * Livewire GithubRunnerExecutions (wire:poll.10s on the first page, the search, the status filter, and the pager).
     * POST, so that SwitchToResourceTeam does not switch the team on each poll.
     */
    public function executions(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('view', $server);

        return response()->json(['executions' => $this->executionPage($server, $request->only(self::EXECUTION_INPUTS))]);
    }

    /**
     * Livewire GithubRunnerExecutions::cancel(), confirmed in the dialog (no password).
     */
    public function cancel(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $executionId = (int) $request->validate(['execution' => ['required', 'integer']])['execution'];
        try {
            $cancelled = CancelGithubRunnerExecution::run($server, $executionId);
        } catch (ModelNotFoundException) {
            abort(404);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())], 'executions' => $this->executionPage($server, $request->only(self::EXECUTION_INPUTS))]);
        }

        return response()->json([
            'toast' => $cancelled ? ['type' => 'success', 'title' => 'Success', 'description' => 'Runner cancelled.'] : null,
            'executions' => $this->executionPage($server, $request->only(self::EXECUTION_INPUTS)),
        ]);
    }

    /**
     * Livewire SysboxStatus::checkSysbox() (over SSH, read only).
     */
    public function sysbox(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('view', $server);

        return response()->json(['installed' => InstallSysbox::isInstalled($server)]);
    }

    /**
     * Livewire SysboxStatus::installSysbox(): the client follows the activity in the process dialog.
     */
    public function installSysbox(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        try {
            $activity = InstallSysbox::run($server);
        } catch (\Throwable $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        return response()->json(['activityId' => $activity->id]);
    }

    /**
     * Livewire GithubRunners::submit() after authorize('update', $server): validate, labels, App, Sysbox, save.
     *
     * @param  array<string, mixed>  $input
     * @return list<array{type: string, title: string, description: string}> the warning toasts
     *
     * @throws ValidationException
     */
    private function saveConfig(Server $server, array $input): array
    {
        $validated = Validator::make($input, SaveGithubRunnerConfig::rules($server))->validate();
        $labels = SaveGithubRunnerConfig::parseLabels((string) $validated['labels']);
        $githubApp = SaveGithubRunnerConfig::githubApps($server)->firstWhere('id', (int) $validated['githubAppId']);
        $this->authorize('update', $githubApp);
        if ($validated['dockerMode'] === GithubRunnerDockerMode::Sysbox->value && ! InstallSysbox::isInstalled($server)) {
            throw ValidationException::withMessages(['dockerMode' => 'Sysbox is not installed on this server. Install it, then save again.']);
        }
        $values = [...SaveGithubRunnerConfig::DEFAULTS, ...array_intersect_key($input, SaveGithubRunnerConfig::DEFAULTS), ...$validated];
        foreach (['maxRunners', 'capacityWaitTimeout', 'idleTimeout', 'jobTimeout'] as $field) {
            $values[$field] = (int) $values[$field];
        }
        foreach (['isDedicated', 'allowPullRequests'] as $field) {
            $values[$field] = filter_var($values[$field], FILTER_VALIDATE_BOOLEAN);
        }

        return $this->warningToasts(SaveGithubRunnerConfig::run($server, $githubApp, $values, $labels));
    }

    /**
     * @param  list<string>  $warnings
     * @return list<array{type: string, title: string, description: string}>
     */
    private function warningToasts(array $warnings): array
    {
        return array_map(fn (string $warning): array => ['type' => 'warning', 'title' => 'Warning', 'description' => e($warning)], $warnings);
    }

    /**
     * One page of the runner history for the `search`, `status`, `page`, and `perPage` inputs. A page after the last
     * one shows the last page (Livewire render()).
     *
     * @param  array<string, mixed>  $input
     * @return array{rows: list<array<string, mixed>>, search: string, status: string, page: int, perPage: int, lastPage: int, from: int, to: int, total: int, hasAnyRunner: bool}
     */
    private function executionPage(Server $server, array $input): array
    {
        $search = is_string($input['search'] ?? null) ? $input['search'] : '';
        $status = ListGithubRunnerExecutions::status($input['status'] ?? null);
        $perPage = ListGithubRunnerExecutions::perPage(is_scalar($input['perPage'] ?? null) ? $input['perPage'] : ListGithubRunnerExecutions::DEFAULT_PER_PAGE);
        $page = max(1, is_scalar($input['page'] ?? null) ? (int) $input['page'] : 1);
        $executions = ListGithubRunnerExecutions::query($server, $search, $status)->paginate($perPage, page: $page);
        if ($executions->currentPage() > $executions->lastPage()) {
            $executions = ListGithubRunnerExecutions::query($server, $search, $status)->paginate($perPage, page: $executions->lastPage());
        }

        return [
            'rows' => $this->executionRows($executions->getCollection()),
            'search' => $search,
            'status' => $status,
            'page' => $executions->currentPage(),
            'perPage' => $perPage,
            'lastPage' => $executions->lastPage(),
            'from' => $executions->firstItem() ?? 0,
            'to' => $executions->lastItem() ?? 0,
            'total' => $executions->total(),
            'hasAnyRunner' => ListGithubRunnerExecutions::isFiltered($search, $status)
                ? CancelGithubRunnerExecution::query($server)->exists()
                : $executions->total() > 0,
        ];
    }

    /**
     * @param  Collection<int, GithubRunnerExecution>  $executions
     * @return list<array<string, mixed>>
     */
    private function executionRows(Collection $executions): array
    {
        return $executions
            ->map(fn (GithubRunnerExecution $execution): array => [
                'id' => $execution->id,
                'uuid' => $execution->uuid,
                'statusLabel' => $execution->status->label(),
                'statusType' => match ($execution->status) {
                    GithubRunnerStatus::Completed => $execution->conclusion === 'success' ? 'success' : 'neutral',
                    GithubRunnerStatus::Failed, GithubRunnerStatus::TimedOut => 'error',
                    GithubRunnerStatus::Cancelled => 'neutral',
                    default => 'warning',
                },
                'repository' => $execution->repository_full_name ?? 'Unknown repository',
                'job' => collect([$execution->workflow_name, $execution->job_name])->filter()->implode(' / '),
                'createdAt' => $execution->created_at->toIso8601String(),
                'createdTitle' => $execution->created_at->toDayDateTimeString(),
                'createdAgo' => $execution->created_at->diffForHumans(),
                'details' => collect([
                    $execution->duration() ? 'ran '.$execution->duration() : null,
                    $execution->conclusion,
                    $execution->error_message,
                ])->filter()->implode(' · '),
                'url' => $execution->workflowJobUrl(),
                'active' => $execution->isActive(),
            ])->values()->all();
    }
}
