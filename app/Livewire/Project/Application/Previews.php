<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\ApproveForkPreviewCommit;
use App\Actions\Application\Preview\AddApplicationPreview;
use App\Actions\Application\Preview\DeleteApplicationPreview;
use App\Actions\Application\Preview\DeployApplicationPreview;
use App\Actions\Application\Preview\SavePreviewDockerTag;
use App\Actions\Application\Preview\SavePreviewSettings;
use App\Actions\Application\Preview\StopApplicationPreviewDeployment;
use App\Models\Application;
use App\Support\ValidationPatterns;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Component;

class Previews extends Component
{
    use AuthorizesRequests;

    protected $listeners = ['previewDomainsChanged' => 'refreshPreviewDomains'];

    public Application $application;

    public bool $isPreviewDeploymentsEnabled = false;

    public bool $isPrDeploymentsPublicEnabled = false;

    public bool $isPrDeploymentsPublicApprovalRequired = true;

    public bool $useProductionValuesInPreviews = true;

    public string $deployment_uuid;

    public array $parameters;

    public Collection $pull_requests;

    public int $rate_limit_remaining;

    public array $previewDockerTags = [];

    public ?string $manualPullRequestId = null;

    public ?string $manualDockerTag = null;

    protected function rules(): array
    {
        return [
            'previewDockerTags.*' => ValidationPatterns::dockerImageTagRules(),
            'manualPullRequestId' => 'integer|min:1|nullable',
            'manualDockerTag' => ValidationPatterns::dockerImageTagRules(),
        ];
    }

    protected function validationAttributes(): array
    {
        return ['previewDockerTags.*' => 'docker tag'];
    }

    public function mount()
    {
        $this->isPreviewDeploymentsEnabled = $this->application->settings->is_preview_deployments_enabled;
        $this->isPrDeploymentsPublicEnabled = $this->application->settings->is_pr_deployments_public_enabled ?? false;
        $this->isPrDeploymentsPublicApprovalRequired = $this->application->settings->is_pr_deployments_public_approval_required ?? true;
        $this->useProductionValuesInPreviews = $this->application->settings->use_production_values_in_previews ?? true;
        $this->pull_requests = collect();
        $this->parameters = get_route_parameters();
        $this->syncDockerTags();
    }

    public function savePreviewSettings(): void
    {
        $this->authorize('update', $this->application);
        $this->validate([
            'isPreviewDeploymentsEnabled' => 'boolean',
            'isPrDeploymentsPublicEnabled' => 'boolean',
            'useProductionValuesInPreviews' => 'boolean',
        ]);

        SavePreviewSettings::run($this->application, $this->isPreviewDeploymentsEnabled, $this->isPrDeploymentsPublicEnabled, $this->useProductionValuesInPreviews);

        $this->dispatch('success', 'Settings saved.');
        $this->dispatch('configurationChanged');
    }

    /**
     * Saves only the fork approval policy, so that a stale value in another save cannot turn approval off.
     */
    public function saveForkApprovalSetting(): void
    {
        $this->authorize('update', $this->application);
        $this->validate(['isPrDeploymentsPublicApprovalRequired' => 'boolean']);

        SavePreviewSettings::make()->saveForkApproval($this->application, $this->isPrDeploymentsPublicApprovalRequired);

        $this->dispatch('success', 'Settings saved.');
        $this->dispatch('configurationChanged');
    }

    public function togglePreviewDeployments(): void
    {
        $this->authorize('update', $this->application);

        $this->isPreviewDeploymentsEnabled = ! $this->isPreviewDeploymentsEnabled;
        $this->savePreviewSettings();
    }

    private function syncDockerTags(): void
    {
        $this->previewDockerTags = [];
        foreach ($this->application->previews as $preview) {
            $this->previewDockerTags[$preview->id] = $preview->docker_registry_image_tag;
        }
    }

    public function refreshPreviewDomains(): void
    {
        $this->application->refresh();
        $this->syncDockerTags();
    }

    public function load_prs()
    {
        try {
            $this->authorize('update', $this->application);
            if (! $this->application->isGithubAppSource()) {
                throw new \Exception('Loading pull requests is only supported for GitHub App sources.');
            }
            ['rate_limit_remaining' => $rate_limit_remaining, 'data' => $data] = githubApi(source: $this->application->source, endpoint: '/repos/'.gitRepositorySlug($this->application->git_repository).'/pulls');
            $this->rate_limit_remaining = $rate_limit_remaining;
            $this->pull_requests = $data->sortBy('number')->values();
        } catch (\Throwable $e) {
            $this->rate_limit_remaining = 0;

            return handleError($e, $this);
        }
    }

    public function save_preview(int $preview_id)
    {
        try {
            $this->authorize('update', $this->application);
            $preview = $this->application->previews->find($preview_id);

            if (! $preview) {
                throw new \Exception('Preview not found');
            }

            $this->validateOnly("previewDockerTags.{$preview->id}");
            SavePreviewDockerTag::run($preview, $this->previewDockerTags[$preview->id] ?? null);
            $this->dispatch('success', 'Preview saved.<br><br>Do not forget to redeploy the preview to apply the changes.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function add(int $pull_request_id, ?string $pull_request_html_url = null, ?string $docker_registry_image_tag = null)
    {
        try {
            $this->authorize('update', $this->application);
            $this->ensurePullRequestId($pull_request_id);
            AddApplicationPreview::validateInput($pull_request_html_url, $docker_registry_image_tag);
            $this->setDeploymentUuid();
            AddApplicationPreview::run($this->application, $pull_request_id, $pull_request_html_url, $docker_registry_image_tag);
            $this->syncDockerTags();
            if ($this->application->build_pack !== 'dockercompose') {
                $this->dispatch('update_links');
                $this->dispatch('success', 'Preview added.');
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function force_deploy_without_cache(int $pull_request_id, ?string $pull_request_html_url = null)
    {
        try {
            $this->authorize('deploy', $this->application);

            $dockerRegistryImageTag = DeployApplicationPreview::existingDockerTag($this->application, $pull_request_id);

            $this->deploy($pull_request_id, $pull_request_html_url, force_rebuild: true, docker_registry_image_tag: $dockerRegistryImageTag);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function add_and_deploy(int $pull_request_id, ?string $pull_request_html_url = null, ?string $docker_registry_image_tag = null)
    {
        try {
            $this->authorize('deploy', $this->application);
            $this->authorize('update', $this->application);

            $this->add($pull_request_id, $pull_request_html_url, $docker_registry_image_tag);
            $this->deploy($pull_request_id, $pull_request_html_url, force_rebuild: false, docker_registry_image_tag: $docker_registry_image_tag);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function deploy(int $pull_request_id, ?string $pull_request_html_url = null, bool $force_rebuild = false, ?string $docker_registry_image_tag = null)
    {
        try {
            $this->authorize('deploy', $this->application);
            $this->ensurePullRequestId($pull_request_id);
            $result = DeployApplicationPreview::run($this->application, $pull_request_id, $pull_request_html_url, $force_rebuild, $docker_registry_image_tag);
            $this->deployment_uuid = $result['deployment_uuid'];
            $this->parameters['deployment_uuid'] = $this->deployment_uuid;
            if ($result['status'] === 'queue_full') {
                $this->dispatch('error', 'Deployment queue full', $result['message']);

                return;
            }
            if ($result['status'] === 'skipped') {
                $this->dispatch('success', 'Deployment skipped', $result['message']);

                return;
            }

            return redirect()->route('project.application.deployment.show', [
                'project_uuid' => $this->parameters['project_uuid'],
                'application_uuid' => $this->parameters['application_uuid'],
                'deployment_uuid' => $this->deployment_uuid,
                'environment_uuid' => $this->parameters['environment_uuid'],
            ]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * An admin approves the reviewed commit of a fork pull request and deploys it.
     */
    public function approveForkCommit(int $previewId, string $commit): void
    {
        $preview = $this->application->previews()->whereKey($previewId)->firstOrFail();
        $this->authorize('approve', $preview);

        try {
            $result = ApproveForkPreviewCommit::run($preview, $commit);
            $this->application->refresh();
            if ($result['status'] === 'queue_full') {
                $this->dispatch('error', 'Deployment queue full', $result['message']);

                return;
            }
            if ($result['status'] === 'skipped') {
                $this->dispatch('success', 'Deployment skipped', $result['message']);

                return;
            }

            $this->redirectRoute('project.application.deployment.show', [
                'project_uuid' => $this->application->environment->project->uuid,
                'application_uuid' => $this->application->uuid,
                'deployment_uuid' => $result['deployment_uuid'],
                'environment_uuid' => $this->application->environment->uuid,
            ]);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    /** Number 0 stands for the production deployment, so a preview action must not use it. */
    private function ensurePullRequestId(int $pullRequestId): void
    {
        if ($pullRequestId < 1) {
            throw new \InvalidArgumentException('The pull request number must be at least 1.');
        }
    }

    protected function setDeploymentUuid()
    {
        $this->deployment_uuid = new_public_id();
        $this->parameters['deployment_uuid'] = $this->deployment_uuid;
    }

    public function addDockerImagePreview()
    {
        $this->authorize('deploy', $this->application);
        $this->manualPullRequestId = filled($this->manualPullRequestId) ? trim($this->manualPullRequestId) : null;
        $this->manualDockerTag = filled($this->manualDockerTag) ? trim($this->manualDockerTag) : null;
        $this->validateOnly('manualPullRequestId');
        $this->validateOnly('manualDockerTag');

        if ($this->application->build_pack !== 'dockerimage') {
            $this->dispatch('error', 'Manual Docker Image previews are only available for Docker Image applications.');

            return;
        }

        if ($this->manualPullRequestId === null || str($this->manualDockerTag)->isEmpty()) {
            $this->dispatch('error', 'Both pull request id and docker tag are required.');

            return;
        }

        $this->add_and_deploy((int) $this->manualPullRequestId, null, $this->manualDockerTag);

        $this->manualPullRequestId = null;
        $this->manualDockerTag = null;
    }

    public function stop(int $pull_request_id)
    {
        try {
            $this->authorize('deploy', $this->application);
            $this->ensurePullRequestId($pull_request_id);
            StopApplicationPreviewDeployment::run($this->application, $pull_request_id);
            $this->dispatch('containerStatusUpdated');
            $this->dispatch('success', 'Preview Deployment stopped.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function delete(int $pull_request_id)
    {
        try {
            $this->authorize('delete', $this->application);
            $preview = DeleteApplicationPreview::run($this->application, $pull_request_id);

            if (! $preview) {
                $this->dispatch('error', 'Preview not found.');

                return;
            }

            unset($this->previewDockerTags[$preview->id]);
            $this->dispatch('update_links');
            $this->dispatch('success', 'Preview deletion started. It may take a few moments to complete.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
