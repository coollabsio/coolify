<?php

namespace App\Livewire\Project\Application\Deployment;

use App\Actions\Application\EnsurePullRequestPreview;
use App\Enums\ApplicationDeploymentStatus;
use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\EnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Services\DeployTriggers\PullRequestContext;
use App\Services\ImageScan\SecurityCard;
use App\Services\ProjectConfig\ManagedResources;
use App\Services\Security\SensitiveDataRedactor;
use App\Traits\AuditsApplicationSettings;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Computed;
use Livewire\Component;
use Throwable;

class Show extends Component
{
    use AuditsApplicationSettings, AuthorizesRequests;

    public Application $application;

    public ApplicationDeploymentQueue $application_deployment_queue;

    public string $deployment_uuid;

    public string $horizon_job_status;

    public $isKeepAliveOn = true;

    public bool $is_debug_enabled = false;

    public bool $fullscreen = false;

    private bool $deploymentFinishedDispatched = false;

    /**
     * @var array{known: list<string>, locked: list<string>}|null
     */
    private ?array $displayRedactionSecrets = null;

    public function getListeners()
    {
        return [
            'refreshQueue',
        ];
    }

    public function mount(string $project_uuid, string $environment_uuid, string $application_uuid, string $deployment_uuid)
    {
        $deploymentUuid = $deployment_uuid;

        $project = currentTeam()->load(['projects'])->projects->where('uuid', $project_uuid)->first();
        if (! $project) {
            return redirect()->route('dashboard');
        }
        $environment = $project->load(['environments'])->environments->where('uuid', $environment_uuid)->first();
        if (! $environment) {
            abort(404);
        }
        $environment->load(['applications']);
        $application = $environment->applications->where('uuid', $application_uuid)->first();
        if (! $application) {
            return redirect()->route('dashboard');
        }
        $application_deployment_queue = ApplicationDeploymentQueue::where('deployment_uuid', $deploymentUuid)
            ->where('application_id', $application->id)
            ->first();
        if (! $application_deployment_queue) {
            return redirect()->route('project.application.deployment.index', [
                'project_uuid' => $project->uuid,
                'environment_uuid' => $environment->uuid,
                'application_uuid' => $application->uuid,
            ]);
        }
        $this->application = $application;
        $this->application_deployment_queue = $application_deployment_queue;
        $this->horizon_job_status = $this->application_deployment_queue->getHorizonJobStatus();
        $this->deployment_uuid = $deploymentUuid;
        $this->is_debug_enabled = ! auth()->user()->can('update', $this->application)
            ? false
            : $this->application->settings->is_debug_enabled;
        $this->isKeepAliveOn();
    }

    /**
     * Deploys the commit of a skipped push without evaluating it again.
     */
    public function deploySkippedPush(): mixed
    {
        try {
            $this->authorize('deploy', $this->application);
            $row = $this->application_deployment_queue->refresh();
            // A preview that was skipped for another reason, such as a fork pull request, is not deployed here.
            if ($row->status !== ApplicationDeploymentStatus::SKIPPED->value || ! is_array($row->trigger_reason)) {
                $this->dispatch('error', 'Only a push that deploy triggers skipped can be deployed anyway.');

                return null;
            }
            if (data_get($row->trigger_reason, 'pull_request_closed')) {
                $this->dispatch('error', 'The pull request is closed.');

                return null;
            }
            if (! $this->isNewestDeployment()) {
                $this->dispatch('error', 'A newer deployment exists.');

                return null;
            }

            $pullRequestId = (int) $row->pull_request_id;
            $gitType = $row->git_type;
            if ($pullRequestId > 0) {
                // Deploy triggers evaluate only pull requests from the same repository.
                $existing = ApplicationPreview::query()->where('application_id', $this->application->id)->where('pull_request_id', $pullRequestId)->first();
                $gitType ??= $existing?->git_type;
                EnsurePullRequestPreview::run($this->application, new PullRequestContext(
                    number: $pullRequestId,
                    targetBranch: (string) $this->application->git_branch,
                    isFork: (bool) $existing?->is_fork_pull_request,
                    gitType: (string) $gitType,
                    htmlUrl: $existing?->pull_request_html_url ?? data_get($row->trigger_reason, 'pull_request_html_url'),
                ), $row->commit);
            }

            $deploymentUuid = new_public_id();
            $result = queue_application_deployment(
                application: $this->application,
                deployment_uuid: $deploymentUuid,
                pull_request_id: $pullRequestId,
                commit: $row->commit,
                git_type: $gitType,
                replaces_skipped: $row,
            );
            if ($result['status'] === 'stale') {
                $this->dispatch('error', 'A newer deployment exists.', $result['message']);

                return null;
            }
            if ($result['status'] === 'queue_full') {
                $this->dispatch('error', 'Deployment queue full', $result['message']);

                return null;
            }

            return redirectRoute($this, 'project.application.deployment.show', [
                'project_uuid' => $this->application->environment->project->uuid,
                'environment_uuid' => $this->application->environment->uuid,
                'application_uuid' => $this->application->uuid,
                'deployment_uuid' => $result['deployment_uuid'] ?? $deploymentUuid,
            ]);
        } catch (Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Only the newest row of the application or pull request can deploy anyway: an older commit would roll back.
     */
    #[Computed]
    public function isNewestDeployment(): bool
    {
        $latestId = ApplicationDeploymentQueue::query()
            ->where('application_id', $this->application->id)
            ->where('pull_request_id', $this->application_deployment_queue->pull_request_id)
            ->max('id');

        return (int) $latestId === (int) $this->application_deployment_queue->id;
    }

    /**
     * Swap the logs viewer to another deployment of this application without a page load.
     */
    public function selectDeployment(string $deploymentUuid): void
    {
        $deployment = ApplicationDeploymentQueue::where('deployment_uuid', $deploymentUuid)
            ->where('application_id', $this->application->id)
            ->first();
        if (! $deployment) {
            return;
        }

        $this->application_deployment_queue = $deployment;
        $this->deployment_uuid = $deploymentUuid;
        $this->horizon_job_status = $deployment->getHorizonJobStatus();
        $this->isKeepAliveOn();

        $this->dispatch('deploymentSelected', deploymentUuid: $deploymentUuid)->to(Index::class);

        $url = route('project.application.deployment.show', [
            'project_uuid' => $this->application->environment->project->uuid,
            'environment_uuid' => $this->application->environment->uuid,
            'application_uuid' => $this->application->uuid,
            'deployment_uuid' => $deploymentUuid,
        ]);
        $this->js('history.replaceState(history.state, "", '.json_encode($url).')');
    }

    public function toggleDebug()
    {
        try {
            $this->authorize('update', $this->application);
            $this->application->settings->is_debug_enabled = ! $this->application->settings->is_debug_enabled;
            $this->saveApplicationSettingsWithAudit($this->application);
            $this->is_debug_enabled = $this->application->settings->is_debug_enabled;
            $this->application_deployment_queue->refresh();
        } catch (Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Queue the blocked deployment again for the same commit, with the image scan gate bypassed.
     */
    public function deployAnyway()
    {
        $this->authorize('update', $this->application);

        try {
            $deployment = ApplicationDeploymentQueue::query()
                ->whereKey($this->application_deployment_queue->getKey())
                ->where('application_id', $this->application->id)
                ->firstOrFail();

            if (! $deployment->isImageScanBlocked()) {
                $this->dispatch('error', 'This deployment was not blocked.');

                return;
            }

            $latestDeploymentId = ApplicationDeploymentQueue::query()
                ->where('application_id', $this->application->id)
                ->where('pull_request_id', $deployment->pull_request_id)
                ->where('status', '!=', ApplicationDeploymentStatus::SKIPPED->value)
                ->max('id');
            if ((int) $latestDeploymentId !== (int) $deployment->id) {
                $this->dispatch('error', 'A newer deployment exists.');

                return;
            }

            // The same server and destination as the blocked deployment, and the image it blocked.
            $server = $this->application->deploymentServer($deployment);
            $destination = $server === null ? null : StandaloneDocker::query()
                ->whereKey($deployment->destination_id)
                ->where('server_id', $server->id)
                ->first();
            $pinnedImage = data_get($deployment->scan_gate_result, 'repo_digest');

            $deploymentUuid = new_public_id();
            $result = queue_application_deployment(
                application: $this->application,
                deployment_uuid: $deploymentUuid,
                pull_request_id: $deployment->pull_request_id,
                commit: $deployment->commit,
                force_rebuild: false,
                git_type: $deployment->git_type,
                server: $server,
                destination: $destination,
                only_this_server: (bool) $deployment->only_this_server,
                docker_registry_image_tag: $deployment->docker_registry_image_tag,
                scan_gate_bypassed_by: auth()->id(),
                scan_gate_pinned_image: $this->application->build_pack === 'dockerimage' && is_string($pinnedImage) ? $pinnedImage : null,
            );
            if ($result['status'] !== 'queued') {
                $this->dispatch('error', 'Deploy did not start.', $result['message']);

                return;
            }

            $this->dispatch('success', 'Deploy started.');

            return redirectRoute($this, 'project.application.deployment.show', [
                'project_uuid' => $this->application->environment->project->uuid,
                'environment_uuid' => $this->application->environment->uuid,
                'application_uuid' => $this->application->uuid,
                'deployment_uuid' => $deploymentUuid,
            ]);
        } catch (Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Gate result of the shown deployment, for the log toolbar. Null when the gate passed or did not run. `action` is
     * the sentence of the action that fixes the blocked image, from the Security page.
     *
     * @return array{result: array<string, mixed>, blocked: bool, action: ?string}|null
     */
    public function getImageScanGateProperty(): ?array
    {
        $deployment = $this->application_deployment_queue;
        if (! $deployment->isImageScanBlocked() && ! $deployment->isImageScanSkipped()) {
            return null;
        }

        return [
            'result' => $deployment->scan_gate_result,
            'blocked' => $deployment->isImageScanBlocked(),
            'action' => $deployment->isImageScanBlocked() ? SecurityCard::gateAction($this->application, $deployment)['sentence'] ?? null : null,
        ];
    }

    public function refreshQueue()
    {
        $this->application_deployment_queue->refresh();
    }

    private function isKeepAliveOn()
    {
        $this->isKeepAliveOn = ! $this->isDeploymentDone();
    }

    /**
     * Read from the stored status, not from the public $isKeepAliveOn, which the browser can change.
     */
    private function isDeploymentDone(): bool
    {
        return in_array(data_get($this->application_deployment_queue, 'status'), [ApplicationDeploymentStatus::FINISHED->value, ApplicationDeploymentStatus::FAILED->value, ApplicationDeploymentStatus::SKIPPED->value], true);
    }

    public function polling()
    {
        $this->application_deployment_queue->refresh();
        $this->horizon_job_status = $this->application_deployment_queue->getHorizonJobStatus();
        $this->isKeepAliveOn();

        // Dispatch event when deployment finishes to stop auto-scroll (only once)
        if (! $this->isKeepAliveOn && ! $this->deploymentFinishedDispatched) {
            $this->deploymentFinishedDispatched = true;
            $this->dispatch('deploymentFinished');
        }
    }

    /**
     * The Source page URL when a git command of Coolify failed because the Git host sent another SSH host key.
     * Only failed deployments are checked, so the logs are not searched on each poll of a running deployment.
     */
    public function getHostKeyChangedSourceUrlProperty(): ?string
    {
        if ($this->application_deployment_queue->status !== ApplicationDeploymentStatus::FAILED->value
            || ! str_contains((string) $this->application_deployment_queue->logs, ApplicationDeploymentJob::GIT_HOST_KEY_CHANGED_HINT)) {
            return null;
        }

        return route('project.application.source', [
            'project_uuid' => $this->application->environment->project->uuid,
            'environment_uuid' => $this->application->environment->uuid,
            'application_uuid' => $this->application->uuid,
        ]);
    }

    /**
     * The displayed log lines, with secrets hidden. Lines stored before write-time redaction can still hold values.
     * Remote secrets are fetched only for deployments that are done, so a poll does not call the secret manager. A running
     * deployment writes redacted lines already. A done one can hold an older value that was moved to a secret manager later.
     * A private key spans many lines, so its block becomes one redacted line, as in the export.
     */
    public function getLogLinesProperty(): Collection
    {
        $secrets = $this->displayRedactionSecrets ??= $this->logRedactionSecrets(resolveRemoteSecrets: $this->isDeploymentDone());
        $redactor = app(SensitiveDataRedactor::class);
        $insidePrivateKey = false;

        return decode_remote_command_output($this->application_deployment_queue)
            ->map(function (array $line) use ($redactor, $secrets, &$insidePrivateKey): ?array {
                $text = (string) $line['line'];
                if ($insidePrivateKey) {
                    if (preg_match('/-----END [A-Z ]*PRIVATE KEY-----/', $text, $end, PREG_OFFSET_CAPTURE) !== 1) {
                        return null;
                    }
                    $insidePrivateKey = false;
                    $text = substr($text, $end[0][1] + strlen($end[0][0]));
                    if (trim($text) === '') {
                        return null;
                    }
                }
                if (preg_match('/-----BEGIN [A-Z ]*PRIVATE KEY-----(?!.*-----END [A-Z ]*PRIVATE KEY-----)/', $text, $begin, PREG_OFFSET_CAPTURE) === 1) {
                    $insidePrivateKey = true;
                    $text = substr($text, 0, $begin[0][1]).REDACTED;
                }
                $line['line'] = $redactor->redactText($text, $secrets['known'], $secrets['locked']);

                return $line;
            })
            ->filter()
            ->values();
    }

    /**
     * The displayed log lines that match the search, with secrets hidden.
     */
    public function exportLogs(bool $withTimestamps = true, string $search = ''): string
    {
        $this->authorize('view', $this->application);

        $search = mb_strtolower(trim($search));
        $lines = $this->logLines
            ->map(fn (array $line): array => [
                'timestamp' => $line['timestamp'],
                'text' => $this->exportLineText($line),
            ])
            ->filter(fn (array $line): bool => $search === '' || str_contains(mb_strtolower($line['timestamp'].' '.$line['text']), $search))
            ->map(fn (array $line): string => $withTimestamps ? $line['timestamp'].' '.$line['text'] : $line['text'])
            ->join("\n");

        return sanitizeLogsForExport($lines, $this->logRedactionSecrets());
    }

    /**
     * Every log line, also the debug lines, with secrets hidden.
     */
    public function downloadAllLogs(): string
    {
        if (! $this->canDownloadAllLogs()) {
            abort(403);
        }

        $logs = decode_remote_command_output($this->application_deployment_queue, includeAll: true)
            ->map(fn (array $line): string => $line['timestamp'].' '.($line['hidden'] ? '[DEBUG] ' : '').$this->exportLineText($line))
            ->join("\n");

        return sanitizeLogsForExport($logs, $this->logRedactionSecrets());
    }

    /**
     * @param  array{line: string, command?: bool|null}  $line
     */
    private function exportLineText(array $line): string
    {
        return (! empty($line['command']) ? '[CMD]: ' : '').trim($line['line']);
    }

    /**
     * @return array{known: list<string>, locked: list<string>}
     */
    private function logRedactionSecrets(bool $resolveRemoteSecrets = true): array
    {
        $secrets = EnvironmentVariable::logRedactionSecretsFor(
            $this->application,
            includePreview: (int) $this->application_deployment_queue->pull_request_id !== 0,
            resolveRemoteSecrets: $resolveRemoteSecrets,
        );
        if (auth()->user()?->cannot('update', $this->application)) {
            $secrets['known'] = array_values(array_merge($secrets['known'], $this->commandAndConfigurationValues()));
        }

        return $secrets;
    }

    /**
     * The commands and configuration of the application (Application::COMMAND_AND_CONFIGURATION_ATTRIBUTES), as the
     * deployment writes them into commands and error messages: as stored, on one line, and escaped for `sh -c '...'`.
     * Only users who can change the application may read them.
     *
     * @return list<string>
     */
    private function commandAndConfigurationValues(): array
    {
        return collect(Application::COMMAND_AND_CONFIGURATION_ATTRIBUTES)
            ->map(fn (string $attribute) => trim((string) $this->application->getAttribute($attribute)))
            ->filter()
            ->flatMap(function (string $value): array {
                $oneLine = str_replace(["\r\n", "\r", "\n"], ' ', $value);

                return [$value, $oneLine, str_replace("'", "'\\''", $oneLine)];
            })
            ->unique()
            ->values()
            ->all();
    }

    /**
     * Debug lines can contain secrets, so only users who can edit the application may download them.
     * The coolify.json read-only lock does not hide them.
     */
    public function canDownloadAllLogs(): bool
    {
        return ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->application);
    }

    public function render()
    {
        return view('livewire.project.application.deployment.show');
    }
}
