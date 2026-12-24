<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Enums\NodeWorkloadAction;
use App\Models\NodeWorkload;
use App\Support\ClusterPreviews;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use RuntimeException;
use Throwable;

/**
 * The Previews tab of a Git cluster application (decision 0025), laid out like the v4 Previews tab:
 * the preview settings, the URL template, a manual deploy, and one card per preview.
 */
class Previews extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    public bool $isPreviewDeploymentsEnabled = false;

    public bool $isPrDeploymentsPublicEnabled = false;

    public bool $previewUsesProductionValues = true;

    public string $previewUrlTemplate = NodeWorkload::DEFAULT_PREVIEW_URL_TEMPLATE;

    public string $pullRequestNumber = '';

    /**
     * Open pull requests of a GitHub App source, as in v4. Locked: a deploy takes the link from here.
     *
     * @var list<array{number: int, title: string, html_url: string, from_fork: bool}>
     */
    #[Locked]
    public array $pullRequests = [];

    #[Locked]
    public ?int $rateLimitRemaining = null;

    /** @var array<string, string> The domain field of each preview, by preview uuid. */
    public array $previewDomains = [];

    /** Why the last manual deploy has no domain. */
    public ?string $domainError = null;

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        abort_unless($workload->canHavePreviews(), 404);
        $this->workload = $workload;
        $this->fillSettings();
    }

    public function togglePreviewDeployments(): void
    {
        $this->isPreviewDeploymentsEnabled = ! $this->workload->preview_deployments_enabled;
        $this->savePreviewSettings();
    }

    public function savePreviewSettings(): void
    {
        try {
            $this->authorize('update', $this->workload);
            $this->validate([
                'isPreviewDeploymentsEnabled' => ['boolean'],
                'isPrDeploymentsPublicEnabled' => ['boolean'],
                'previewUsesProductionValues' => ['boolean'],
            ]);
            $this->workload->update([
                'preview_deployments_enabled' => $this->isPreviewDeploymentsEnabled,
                'fork_preview_deployments_enabled' => $this->isPrDeploymentsPublicEnabled,
                'preview_uses_production_values' => $this->previewUsesProductionValues,
            ]);
            $this->dispatch('success', ClusterPreviews::SETTINGS_SAVED);
        } catch (Throwable $exception) {
            $this->fillSettings();

            handleError($exception, $this);
        }
    }

    public function saveUrlTemplate(): void
    {
        try {
            $this->authorize('update', $this->workload);
            $this->previewUrlTemplate = ClusterPreviews::saveUrlTemplate($this->workload, $this->previewUrlTemplate);
            $this->dispatch('success', ClusterPreviews::TEMPLATE_SAVED);
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function resetUrlTemplate(): void
    {
        $this->previewUrlTemplate = NodeWorkload::DEFAULT_PREVIEW_URL_TEMPLATE;
        $this->saveUrlTemplate();
    }

    /** A manual deploy is the decision of the user, so it gets the values of a same-repository pull request, as in v4. */
    public function deployPullRequest(): void
    {
        $this->domainError = null;
        try {
            $this->authorize('update', $this->workload);
            $number = (int) $this->validate(['pullRequestNumber' => ['required', 'integer', 'min:1', 'max:2147483647']])['pullRequestNumber'];
            ['message' => $message, 'domainError' => $this->domainError] = ClusterPreviews::deploy($this->workload, $number, null, auth()->user());
            $this->pullRequestNumber = '';
            $this->dispatch('success', $message);
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    /** The open pull requests of the repository, read through its GitHub App, GitLab, or Gitea source. */
    public function loadPullRequests(): void
    {
        try {
            $this->authorize('update', $this->workload);
            $this->rateLimitRemaining = null;
            ['pullRequests' => $this->pullRequests, 'rateLimitRemaining' => $this->rateLimitRemaining] = ClusterPreviews::openPullRequests($this->workload);
        } catch (Throwable $exception) {
            $this->rateLimitRemaining = 0;
            handleError($exception, $this);
        }
    }

    /** Deploys a loaded pull request. Like the manual deploy, it is the decision of the user (v4). */
    public function deployLoadedPullRequest(int $number): void
    {
        $this->domainError = null;
        try {
            $this->authorize('update', $this->workload);
            $pullRequest = collect($this->pullRequests)->firstWhere('number', $number)
                ?? throw new RuntimeException("Pull request #{$number} is not in the loaded list. Load the pull requests again.");
            ['message' => $message, 'domainError' => $this->domainError] = ClusterPreviews::deploy($this->workload, $number, $pullRequest['html_url'], auth()->user());
            $this->dispatch('success', $message);
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    /** Builds the latest commit of the stored ref again. The domains of the preview stay as they are. */
    public function redeploy(string $previewUuid): void
    {
        try {
            $preview = ClusterPreviews::preview($this->workload, $previewUuid, 'deploy', auth()->user());
            $this->dispatch('success', ClusterPreviews::redeploy($this->workload, $preview, auth()->user()));
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function stop(string $previewUuid): void
    {
        $this->queueLifecycle($previewUuid, NodeWorkloadAction::STOP);
    }

    public function start(string $previewUuid): void
    {
        $this->queueLifecycle($previewUuid, NodeWorkloadAction::START);
    }

    public function delete(string $previewUuid): void
    {
        try {
            $preview = ClusterPreviews::preview($this->workload, $previewUuid, 'delete', auth()->user());
            $this->dispatch('success', ClusterPreviews::delete($preview, auth()->user()));
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function saveDomains(string $previewUuid): void
    {
        $field = "previewDomains.{$previewUuid}";
        try {
            $preview = ClusterPreviews::preview($this->workload, $previewUuid, 'update', auth()->user());
            $this->previewDomains[$previewUuid] = ClusterPreviews::saveDomains($this->workload, $preview, (string) ($this->previewDomains[$previewUuid] ?? ''), auth()->user());
            $this->resetErrorBag($field);
            $this->dispatch('success', ClusterPreviews::DOMAINS_SAVED);
        } catch (ValidationException $exception) {
            $this->addError($field, collect($exception->errors())->flatten()->first());
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function render(): View
    {
        $previews = ClusterPreviews::cards($this->workload);
        // A new preview gets its field; an edited field keeps its draft across the poll.
        foreach ($previews as $preview) {
            $this->previewDomains[$preview['uuid']] ??= $preview['domains'];
        }
        $this->previewDomains = array_intersect_key($this->previewDomains, array_flip(array_column($previews, 'uuid')));

        return view('livewire.project.cluster-application.previews', [
            'previews' => $previews,
            'routeParameters' => ['project_uuid' => $this->workload->project->uuid, 'environment_uuid' => $this->workload->environment->uuid],
        ]);
    }

    private function queueLifecycle(string $previewUuid, NodeWorkloadAction $action): void
    {
        try {
            $preview = ClusterPreviews::preview($this->workload, $previewUuid, 'deploy', auth()->user());
            $this->dispatch('info', ClusterPreviews::queueLifecycle($preview, $action, auth()->user()));
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    private function fillSettings(): void
    {
        $this->workload->refresh();
        $this->fill(ClusterPreviews::settings($this->workload));
    }
}
