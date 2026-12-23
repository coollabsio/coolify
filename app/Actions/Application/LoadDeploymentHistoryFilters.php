<?php

namespace App\Actions\Application;

use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The filter options of the deployment history (Livewire Project\Application\Deployment\Index and its Svelte page
 * App\Http\Controllers\Web\Resource\DeploymentController): the statuses, sources, servers, and pull requests that
 * the deployments of the application have.
 */
class LoadDeploymentHistoryFilters
{
    use AsAction;

    /**
     * @return array{
     *     pullRequestOptions: list<array{value: string, label: string}>,
     *     statusFilterOptions: list<array{value: string, label: string}>,
     *     sourceFilterOptions: list<array{value: string, label: string}>,
     *     serverFilterOptions: list<array{value: string, label: string}>,
     * }
     */
    public function handle(Application $application, ?string $pullRequestId = null): array
    {
        return [
            'pullRequestOptions' => $this->pullRequestOptions($application, $pullRequestId),
            ...$this->deploymentFilterOptions($application),
        ];
    }

    /**
     * @return list<array{value: string, label: string}>
     */
    private function pullRequestOptions(Application $application, ?string $pullRequestId): array
    {
        $pullRequestIds = ApplicationDeploymentQueue::query()
            ->where('application_id', $application->id)
            ->where('pull_request_id', '>', 0)
            ->distinct()
            ->pluck('pull_request_id')
            ->merge($application->previews()->pluck('pull_request_id'))
            ->map(fn ($pullRequestId) => (string) $pullRequestId)
            ->unique()
            ->sortByDesc(fn (string $pullRequestId) => (int) $pullRequestId)
            ->values();

        if ($pullRequestId && ! $pullRequestIds->contains($pullRequestId)) {
            $pullRequestIds->prepend($pullRequestId);
        }

        return collect([
            ['value' => '', 'label' => 'All deployments'],
        ])
            ->concat($pullRequestIds->map(fn ($pullRequestId) => [
                'value' => $pullRequestId,
                'label' => "Pull request #{$pullRequestId}",
            ]))
            ->all();
    }

    /**
     * @return array{statusFilterOptions: list<array{value: string, label: string}>, sourceFilterOptions: list<array{value: string, label: string}>, serverFilterOptions: list<array{value: string, label: string}>}
     */
    private function deploymentFilterOptions(Application $application): array
    {
        $statuses = ApplicationDeploymentQueue::query()
            ->where('application_id', $application->id)
            ->distinct()
            ->pluck('status');

        $statusLabels = [
            ApplicationDeploymentStatus::FINISHED->value => 'Success',
            ApplicationDeploymentStatus::FAILED->value => 'Failed',
            ApplicationDeploymentStatus::IN_PROGRESS->value => 'In progress',
            ApplicationDeploymentStatus::QUEUED->value => 'Queued',
            ApplicationDeploymentStatus::CANCELLED_BY_USER->value => 'Cancelled',
            ApplicationDeploymentStatus::SKIPPED->value => 'Skipped',
        ];

        $statusFilterOptions = collect($statusLabels)
            ->filter(fn (string $label, string $status) => $statuses->contains($status))
            ->map(fn (string $label, string $status) => [
                'value' => "status:{$status}",
                'label' => $label,
            ])
            ->values()
            ->all();

        $sourceKeys = ApplicationDeploymentQueue::query()
            ->where('application_id', $application->id)
            ->selectRaw("
                CASE
                    WHEN pull_request_id > 0 THEN 'pull-request'
                    WHEN is_webhook THEN 'webhook'
                    WHEN rollback THEN 'rollback'
                    WHEN is_mcp THEN 'mcp'
                    WHEN is_api THEN 'api'
                    ELSE 'manual'
                END AS source_key
            ")
            ->distinct()
            ->pluck('source_key');

        $sourceLabels = [
            'manual' => 'Manual',
            'pull-request' => 'Pull requests',
            'webhook' => 'Webhooks',
            'api' => 'API',
            'mcp' => 'MCP',
            'rollback' => 'Rollbacks',
        ];

        $sourceFilterOptions = collect($sourceLabels)
            ->filter(fn (string $label, string $source) => $sourceKeys->contains($source))
            ->map(fn (string $label, string $source) => [
                'value' => "source:{$source}",
                'label' => $label,
            ])
            ->values()
            ->all();

        $servers = ApplicationDeploymentQueue::query()
            ->where('application_id', $application->id)
            ->whereNotNull('server_id')
            ->select(['server_id', 'server_name'])
            ->distinct()
            ->orderBy('server_name')
            ->get()
            ->unique('server_id');

        $serverFilterOptions = $servers
            ->map(function (ApplicationDeploymentQueue $deployment): array {
                $serverId = (int) $deployment->server_id;

                return [
                    'value' => "server:{$serverId}",
                    'label' => $deployment->server_name ?: "Server #{$serverId}",
                ];
            })
            ->values()
            ->all();

        return [
            'statusFilterOptions' => $statusFilterOptions,
            'sourceFilterOptions' => $sourceFilterOptions,
            'serverFilterOptions' => $serverFilterOptions,
        ];
    }
}
